package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestChatCompletionsNonStreaming(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.URL.Query().Get("beta") != "true" {
			t.Fatalf("unexpected upstream URL: %s", r.URL.String())
		}
		if got := r.Header.Get("x-api-key"); got != "client-token" {
			t.Fatalf("x-api-key = %q", got)
		}
		if got := r.Header.Get("anthropic-version"); got != "2023-06-01" {
			t.Fatalf("anthropic-version = %q", got)
		}

		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if got := body["model"]; got != "deepseek-v4-pro" {
			t.Fatalf("translated model = %v", got)
		}
		if got := intValue(body["max_tokens"]); got != 123 {
			t.Fatalf("max_tokens = %v", got)
		}
		if _, ok := body["system"].([]any); !ok {
			t.Fatalf("system marker not sent: %#v", body["system"])
		}
		if got := body["stream"]; got != true {
			t.Fatalf("stream = %v", got)
		}
		if got := r.Header.Get("User-Agent"); !strings.Contains(got, "claude-cli/") {
			t.Fatalf("User-Agent = %q", got)
		}
		if got := r.Header.Get("X-Stainless-Runtime"); got == "" {
			t.Fatalf("missing X-Stainless-Runtime")
		}

		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\n")
		fmt.Fprint(w, "data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_test\",\"model\":\"deepseek-v4-pro\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello from AgentRouter\"}}\n\n")
		fmt.Fprint(w, "event: message_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"input_tokens\":7,\"output_tokens\":5}}\n\n")
		fmt.Fprint(w, "event: message_stop\n")
		fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
  "model": "agentrouter/deepseek-v4-pro",
  "messages": [
    {"role":"system","content":"You are concise."},
    {"role":"user","content":"Say hello"}
  ],
  "max_tokens": 123
}`))
	req.Header.Set("Authorization", "Bearer client-token")
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}

	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	choices := got["choices"].([]any)
	message := choices[0].(map[string]any)["message"].(map[string]any)
	if message["content"] != "Hello from AgentRouter" {
		t.Fatalf("content = %#v", message["content"])
	}
	usage := got["usage"].(map[string]any)
	if intValue(usage["total_tokens"]) != 12 {
		t.Fatalf("usage = %#v", usage)
	}
}

func TestLocalClientAPIKeyUsesFallback(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("x-api-key"); got != "server-token" {
			t.Fatalf("x-api-key = %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"OK\"}}\n\n")
		fmt.Fprint(w, "event: message_stop\n")
		fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	srv.cfg.FallbackAPIKey = "server-token"
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
  "model": "deepseek-v4-pro",
  "messages": [{"role":"user","content":"Say hello"}]
}`))
	req.Header.Set("Authorization", "Bearer sk-local")
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestChatCompletionsStreaming(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\n")
		fmt.Fprint(w, "data: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_stream\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\" stream\"}}\n\n")
		fmt.Fprint(w, "event: message_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
		fmt.Fprint(w, "event: message_stop\n")
		fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
  "model": "deepseek-v4-pro",
  "messages": [{"role":"user","content":"Say hello"}],
  "stream": true
}`))
	req.Header.Set("Authorization", "Bearer client-token")
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, body)
	}
	if !strings.Contains(body, `"object":"chat.completion.chunk"`) {
		t.Fatalf("missing OpenAI chunk: %s", body)
	}
	if !strings.Contains(body, `"content":"Hello"`) || !strings.Contains(body, `"content":" stream"`) {
		t.Fatalf("missing streamed content: %s", body)
	}
	if !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("missing DONE marker: %s", body)
	}
}

func TestOAICompatibleCopilotChatStreamingWithToolsAndUsage(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if got := body["stream"]; got != true {
			t.Fatalf("stream = %v", got)
		}
		tools, ok := body["tools"].([]any)
		if !ok || len(tools) != 1 {
			t.Fatalf("tools = %#v", body["tools"])
		}
		tool := tools[0].(map[string]any)
		if tool["name"] != "read_file" {
			t.Fatalf("tool name = %#v", tool["name"])
		}
		if _, ok := tool["input_schema"].(map[string]any); !ok {
			t.Fatalf("input_schema = %#v", tool["input_schema"])
		}

		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"OK\"}}\n\n")
		fmt.Fprint(w, "event: message_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"input_tokens\":3,\"output_tokens\":2}}\n\n")
		fmt.Fprint(w, "event: message_stop\n")
		fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
  "model": "deepseek-v4-pro",
  "messages": [{"role":"user","content":"Use a tool if needed"}],
  "stream": true,
  "stream_options": {"include_usage": true},
  "tools": [{"type":"function","function":{"name":"read_file","description":"Read a file","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}]
}`))
	req.Header.Set("Authorization", "Bearer client-token")
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, body)
	}
	if !strings.Contains(body, `"content":"OK"`) {
		t.Fatalf("missing content chunk: %s", body)
	}
	if !strings.Contains(body, `"usage":{"completion_tokens":2,"prompt_tokens":3,"total_tokens":5}`) {
		t.Fatalf("missing usage chunk: %s", body)
	}
	if !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("missing DONE marker: %s", body)
	}
}

func TestZedChatStreamingToolUseFinishesAsToolCalls(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if got := body["tool_choice"].(map[string]any)["type"]; got != "any" {
			t.Fatalf("tool_choice = %#v", body["tool_choice"])
		}

		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_start\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"list_files\",\"input\":{}}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\".\\\"}\"}}\n\n")
		fmt.Fprint(w, "event: content_block_stop\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprint(w, "event: message_stop\n")
		fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{
  "model": "deepseek-v4-pro",
  "messages": [{"role":"user","content":"List files"}],
  "stream": true,
  "tool_choice": "required",
  "tools": [{"type":"function","function":{"name":"list_files","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}]
}`))
	req.Header.Set("Authorization", "Bearer client-token")
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, body)
	}
	if !strings.Contains(body, `"tool_calls"`) || !strings.Contains(body, `"name":"list_files"`) {
		t.Fatalf("missing tool call chunks: %s", body)
	}
	if !strings.Contains(body, `"finish_reason":"tool_calls"`) {
		t.Fatalf("missing tool_calls finish reason: %s", body)
	}
}

func TestResponsesStreamingShim(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if got := body["model"]; got != "deepseek-v4-pro" {
			t.Fatalf("model = %#v", got)
		}
		if got := intValue(body["max_tokens"]); got != 321 {
			t.Fatalf("max_tokens = %#v", got)
		}
		messages := body["messages"].([]any)
		if len(messages) != 1 || messages[0].(map[string]any)["role"] != "user" {
			t.Fatalf("messages = %#v", messages)
		}

		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"Hello Responses\"}}\n\n")
		fmt.Fprint(w, "event: message_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"input_tokens\":4,\"output_tokens\":6}}\n\n")
		fmt.Fprint(w, "event: message_stop\n")
		fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{
  "model":"deepseek-v4-pro",
  "input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Say hello"}]}],
  "max_output_tokens":321,
  "stream":true
}`))
	req.Header.Set("Authorization", "Bearer client-token")
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, body)
	}
	if !strings.Contains(body, `"type":"response.output_text.delta"`) || !strings.Contains(body, `"delta":"Hello Responses"`) {
		t.Fatalf("missing responses delta: %s", body)
	}
	if !strings.Contains(body, `"item_id":"msg_`) {
		t.Fatalf("missing required Responses item_id: %s", body)
	}
	if !strings.Contains(body, `"type":"response.completed"`) {
		t.Fatalf("missing completed event: %s", body)
	}
	if !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("missing DONE marker: %s", body)
	}
}

func TestUpstreamMessagesURLDedupesVersionPath(t *testing.T) {
	got, err := upstreamMessagesURL(config{
		AgentRouterBaseURL: "https://agentrouter.org/v1",
		AgentRouterPath:    "/v1/messages?beta=true",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://agentrouter.org/v1/messages?beta=true" {
		t.Fatalf("upstream URL = %q", got)
	}
}

func TestBillingHeaderIsNotDuplicated(t *testing.T) {
	srv := newTestServer("https://agentrouter.org")
	body, err := srv.translateRequest(openAIChatRequest{
		Model: "deepseek-v4-pro",
		Messages: []openAIMessage{
			{Role: "system", Content: "x-anthropic-billing-header: already-present"},
			{Role: "user", Content: "Hello"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	systemBlocks := body["system"].([]map[string]any)
	if len(systemBlocks) != 1 {
		t.Fatalf("system blocks = %#v", systemBlocks)
	}
	if systemBlocks[0]["text"] != "x-anthropic-billing-header: already-present" {
		t.Fatalf("unexpected system marker = %#v", systemBlocks)
	}
}

func TestLoadDotEnvDoesNotOverrideExistingEnv(t *testing.T) {
	t.Setenv("AGENTROUTER_API_KEY", "already-set")

	file := t.TempDir() + "/.env"
	if err := os.WriteFile(file, []byte("AGENTROUTER_API_KEY=from-file\nAGENTROUTER_MODELS=glm-5.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadDotEnv(file); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("AGENTROUTER_API_KEY"); got != "already-set" {
		t.Fatalf("AGENTROUTER_API_KEY = %q", got)
	}
	if got := os.Getenv("AGENTROUTER_MODELS"); got != "glm-5.1" {
		t.Fatalf("AGENTROUTER_MODELS = %q", got)
	}
}

func newTestServer(baseURL string) *server {
	cfg := config{
		ListenAddr:          ":0",
		AgentRouterBaseURL:  baseURL,
		AgentRouterPath:     "/v1/messages?beta=true",
		FallbackAPIKey:      "",
		AnthropicVersion:    "2023-06-01",
		AnthropicBeta:       "claude-code-20250219,interleaved-thinking-2025-05-14,context-management-2025-06-27,prompt-caching-scope-2026-01-05,advisor-tool-2026-03-01,effort-2025-11-24",
		UserAgent:           "claude-cli/2.1.145 (external, sdk-cli)",
		StainlessRuntime:    "node",
		StainlessRuntimeVer: "v24.3.0",
		StainlessPackageVer: "0.93.0",
		InjectBillingHeader: true,
		BillingHeaderText:   "x-anthropic-billing-header: cc_version=2.1.145.560; cc_entrypoint=sdk-cli; cch=00000;",
		ModelPrefix:         "agentrouter/",
		DefaultMaxTokens:    4096,
		Timeout:             5 * time.Second,
		MaxBodyBytes:        1024 * 1024,
		Models:              []string{"deepseek-v4-pro"},
	}
	return newServer(cfg)
}

func TestChatCompletionsRootAlias(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"OK\"}}\n\n")
		fmt.Fprint(w, "event: message_stop\n")
		fmt.Fprint(w, "data: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/chat/completions", strings.NewReader(`{
  "model": "deepseek-v4-pro",
  "messages": [{"role":"user","content":"Say hello"}]
}`))
	req.Header.Set("Authorization", "Bearer client-token")
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	choices := got["choices"].([]any)
	message := choices[0].(map[string]any)["message"].(map[string]any)
	if message["content"] != "OK" {
		t.Fatalf("content = %#v", message["content"])
	}
}

func TestModelsEndpointAliases(t *testing.T) {
	srv := newTestServer("http://upstream.example")
	for _, path := range []string{"/models", "/v1/models"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()

			srv.routes().ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			data := got["data"].([]any)
			model := data[0].(map[string]any)
			if model["id"] != "deepseek-v4-pro" {
				t.Fatalf("model id = %#v", model["id"])
			}
		})
	}
}
