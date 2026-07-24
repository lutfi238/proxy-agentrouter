package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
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

func TestLoadConfigUsesCurrentProviderModels(t *testing.T) {
	for _, key := range []string{"AGENTROUTER_MODELS", "LISTEN_ADDR", "PORT"} {
		t.Setenv(key, "")
	}

	cfg := loadConfig()
	want := []string{"claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "glm-5.2", "gpt-5.5", "kimi-k3"}
	if !reflect.DeepEqual(cfg.Models, want) {
		t.Fatalf("models = %#v, want %#v", cfg.Models, want)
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

func TestDiscoveryEndpointAliases(t *testing.T) {
	srv := newTestServer("http://upstream.example")
	for _, path := range []string{"/", "/v1"} {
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
			if got["ok"] != true || got["object"] != "agentrouter_openai_proxy" || got["api_version"] != "v1" {
				t.Fatalf("discovery metadata = %#v", got)
			}
			endpoints := got["endpoints"].(map[string]any)
			if endpoints["models"] != "/v1/models" || endpoints["chat_completions"] != "/v1/chat/completions" || endpoints["responses"] != "/v1/responses" {
				t.Fatalf("endpoints = %#v", endpoints)
			}
		})
	}
}

func TestDiscoveryEndpointRejectsInvalidMethod(t *testing.T) {
	srv := newTestServer("http://upstream.example")
	for _, path := range []string{"/", "/v1"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, path, nil)
			rec := httptest.NewRecorder()

			srv.routes().ServeHTTP(rec, req)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			errorBody := got["error"].(map[string]any)
			if errorBody["type"] != "invalid_request_error" || intValue(errorBody["code"]) != http.StatusMethodNotAllowed {
				t.Fatalf("error = %#v", errorBody)
			}
		})
	}
}

func TestUnknownEndpointStillReturnsNotFound(t *testing.T) {
	srv := newTestServer("http://upstream.example")
	req := httptest.NewRequest(http.MethodGet, "/unknown", nil)
	rec := httptest.NewRecorder()

	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	errorBody := got["error"].(map[string]any)
	if errorBody["type"] != "invalid_request_error" || intValue(errorBody["code"]) != http.StatusNotFound {
		t.Fatalf("error = %#v", errorBody)
	}
}

func TestAnthropicMessagesStreamingAliases(t *testing.T) {
	for _, path := range []string{"/messages", "/v1/messages"} {
		t.Run(path, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/messages" || r.URL.Query().Get("beta") != "true" {
					t.Fatalf("upstream URL = %s", r.URL.String())
				}
				if got := r.Header.Get("x-api-key"); got != "client-token" {
					t.Fatalf("x-api-key = %q", got)
				}
				var body map[string]any
				decoder := json.NewDecoder(r.Body)
				decoder.UseNumber()
				if err := decoder.Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body["model"] != "glm-5.2" || body["stream"] != true || intValue(body["max_tokens"]) != 4096 {
					t.Fatalf("normalized body = %#v", body)
				}
				if body["metadata"].(map[string]any)["user_id"] != "test-user" {
					t.Fatalf("metadata = %#v", body["metadata"])
				}
				systemJSON, _ := json.Marshal(body["system"])
				if !strings.Contains(strings.ToLower(string(systemJSON)), "x-anthropic-billing-header:") {
					t.Fatalf("missing billing marker: %#v", body["system"])
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\"}\n\n")
				fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			}))
			defer upstream.Close()

			srv := newTestServer(upstream.URL)
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{
  "model":"agentrouter/glm-5.2",
  "messages":[{"role":"user","content":"Hello"}],
  "stream":true,
  "metadata":{"user_id":"test-user"}
}`))
			req.Header.Set("x-api-key", "client-token")
			rec := httptest.NewRecorder()

			srv.routes().ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(rec.Body.String(), "event: message_stop") {
				t.Fatalf("stream response = %s", rec.Body.String())
			}
		})
	}
}

func TestAnthropicMessagesPlaceholderUsesBearerThenFallback(t *testing.T) {
	requests := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		want := "bearer-token"
		if requests == 2 {
			want = "server-token"
		}
		if got := r.Header.Get("x-api-key"); got != want {
			t.Fatalf("request %d x-api-key = %q, want %q", requests, got, want)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	srv.cfg.FallbackAPIKey = "server-token"
	for _, bearer := range []string{"bearer-token", ""} {
		req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.2","messages":[{"role":"user","content":"Hi"}],"stream":true}`))
		req.Header.Set("x-api-key", "local-placeholder-key")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		srv.routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
		}
	}
}

func TestAnthropicMessagesErrorsUseAnthropicEnvelope(t *testing.T) {
	srv := newTestServer("http://upstream.example")
	tests := []struct {
		name   string
		method string
		body   string
		key    string
		status int
	}{
		{name: "method", method: http.MethodGet, status: http.StatusMethodNotAllowed},
		{name: "auth", method: http.MethodPost, body: `{"model":"glm-5.2","messages":[{}]}`, status: http.StatusUnauthorized},
		{name: "json", method: http.MethodPost, body: `{`, key: "client-token", status: http.StatusBadRequest},
		{name: "model", method: http.MethodPost, body: `{"messages":[{}]}`, key: "client-token", status: http.StatusBadRequest},
		{name: "messages", method: http.MethodPost, body: `{"model":"glm-5.2","messages":[]}`, key: "client-token", status: http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/v1/messages", strings.NewReader(tc.body))
			if tc.key != "" {
				req.Header.Set("x-api-key", tc.key)
			}
			rec := httptest.NewRecorder()
			srv.routes().ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got["type"] != "error" || got["error"].(map[string]any)["type"] == "" {
				t.Fatalf("error envelope = %#v", got)
			}
		})
	}
}

func TestAnthropicMessagesProxiesUpstreamJSONError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.2","messages":[{}],"stream":true}`))
	req.Header.Set("x-api-key", "client-token")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests || strings.Contains(rec.Body.String(), `\"type\"`) {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestAggregateAnthropicSSETextAndUsage(t *testing.T) {
	stream := strings.Join([]string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_test\",\"model\":\"glm-5.2\",\"usage\":{\"input_tokens\":7,\"output_tokens\":0}}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"Hello\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\" world\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"brief\"}}\n\n",
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\",\"stop_sequence\":null},\"usage\":{\"output_tokens\":4}}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
	}, "")

	got, err := aggregateAnthropicSSE(strings.NewReader(stream), "requested-model")
	if err != nil {
		t.Fatal(err)
	}
	if got["id"] != "msg_test" || got["model"] != "glm-5.2" || got["stop_reason"] != "end_turn" {
		t.Fatalf("metadata = %#v", got)
	}
	content := got["content"].([]map[string]any)
	if content[0]["type"] != "text" || content[0]["text"] != "Hello world" || content[1]["type"] != "thinking" {
		t.Fatalf("content = %#v", content)
	}
	usage := got["usage"].(map[string]any)
	if intValue(usage["input_tokens"]) != 7 || intValue(usage["output_tokens"]) != 4 {
		t.Fatalf("usage = %#v", usage)
	}
}

func TestAggregateAnthropicSSEToolUseAndMalformedInput(t *testing.T) {
	stream := strings.Join([]string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_tools\",\"model\":\"glm-5.2\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"read_file\",\"input\":{}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"\\\"README.md\\\"}\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_2\",\"name\":\"broken\",\"input\":{}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{bad\"}}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		"data: [DONE]\n\n",
	}, "")

	got, err := aggregateAnthropicSSE(strings.NewReader(stream), "glm-5.2")
	if err != nil {
		t.Fatal(err)
	}
	content := got["content"].([]map[string]any)
	if content[0]["input"].(map[string]any)["path"] != "README.md" {
		t.Fatalf("valid tool = %#v", content[0])
	}
	if content[1]["input"].(map[string]any)["_raw"] != "{bad" {
		t.Fatalf("malformed tool = %#v", content[1])
	}
}

func TestAnthropicMessagesNonStreaming(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_nonstream\",\"model\":\"glm-5.2\"}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"text\":\"Hello Anthropic\"}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.2","messages":[{"role":"user","content":"Hi"}]}`))
	req.Header.Set("x-api-key", "client-token")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	content := got["content"].([]any)
	if content[0].(map[string]any)["text"] != "Hello Anthropic" {
		t.Fatalf("content = %#v", content)
	}
}

func TestAnthropicMessagesPreservesNativeSystemBlocks(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		system := body["system"].([]any)
		if len(system) != 2 {
			t.Fatalf("system = %#v", system)
		}
		original := system[1].(map[string]any)
		if original["text"] != "Keep this" || original["cache_control"].(map[string]any)["type"] != "ephemeral" {
			t.Fatalf("original system block = %#v", original)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	body := `{"model":"glm-5.2","messages":[{}],"stream":true,"system":[{"type":"text","text":"Keep this","cache_control":{"type":"ephemeral"}}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	req.Header.Set("x-api-key", "client-token")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}

func TestAnthropicMessagesRejectsNonStringModelAndTrailingJSON(t *testing.T) {
	srv := newTestServer("http://upstream.example")
	for _, body := range []string{
		`{"model":123,"messages":[{}]}`,
		`{"model":"agentrouter/","messages":[{}]}`,
		`{"model":"glm-5.2","messages":[{}]} {}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
		req.Header.Set("x-api-key", "client-token")
		rec := httptest.NewRecorder()
		srv.routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q status = %d response = %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestAggregateAnthropicSSERejectsErrorAndTruncatedStream(t *testing.T) {
	streams := []string{
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"busy\"}}\n\n",
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_partial\"}}\n\n",
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":null}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}} {}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		"",
	}
	for _, stream := range streams {
		if got, err := aggregateAnthropicSSE(strings.NewReader(stream), "glm-5.2"); err == nil {
			t.Fatalf("stream %q returned %#v without error", stream, got)
		}
	}
}

func TestAggregateAnthropicSSEAcceptsAgentRouterEOFWithContent(t *testing.T) {
	stream := strings.Join([]string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_eof\",\"model\":\"glm-5.2\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"EOF_OK\"}}\n\n",
	}, "")
	got, err := aggregateAnthropicSSE(strings.NewReader(stream), "glm-5.2")
	if err != nil {
		t.Fatal(err)
	}
	if got["content"].([]map[string]any)[0]["text"] != "EOF_OK" || got["stop_reason"] != "end_turn" {
		t.Fatalf("response = %#v", got)
	}
}

func TestAnthropicMessagesStreamingSynthesizesMissingTerminalEvents(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_eof\"}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"text_delta\",\"text\":\"STREAM_EOF_OK\"}}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.2","messages":[{}],"stream":true}`))
	req.Header.Set("x-api-key", "client-token")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)

	stream := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(stream, "STREAM_EOF_OK") {
		t.Fatalf("status = %d stream = %s", rec.Code, stream)
	}
	if !strings.Contains(stream, "event: content_block_stop") || !strings.Contains(stream, `"index":2`) || !strings.Contains(stream, `"type":"message_delta"`) || !strings.Contains(stream, `"type":"message_stop"`) {
		t.Fatalf("missing synthesized terminal events: %s", stream)
	}
}

func TestAnthropicEOFNormalizationPreservesUpstreamStopReason(t *testing.T) {
	stream := strings.Join([]string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_length\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"limited\"}}\n\n",
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"max_tokens\"},\"usage\":{\"output_tokens\":8}}\n\n",
	}, "")
	got, err := aggregateAnthropicSSE(strings.NewReader(stream), "glm-5.2")
	if err != nil {
		t.Fatal(err)
	}
	if got["stop_reason"] != "max_tokens" || intValue(got["usage"].(map[string]any)["output_tokens"]) != 8 {
		t.Fatalf("response = %#v", got)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, stream)
	}))
	defer upstream.Close()
	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.2","messages":[{}],"stream":true}`))
	req.Header.Set("x-api-key", "client-token")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if strings.Count(rec.Body.String(), `"type":"message_delta"`) != 1 || !strings.Contains(rec.Body.String(), `"stop_reason":"max_tokens"`) || !strings.Contains(rec.Body.String(), `"type":"message_stop"`) {
		t.Fatalf("stream = %s", rec.Body.String())
	}
}

func TestAnthropicEOFNormalizationHandlesOnlyCompleteToolUse(t *testing.T) {
	valid := strings.Join([]string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"read\",\"input\":{}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"path\\\":\\\"README.md\\\"}\"}}\n\n",
	}, "")
	got, err := aggregateAnthropicSSE(strings.NewReader(valid), "glm-5.2")
	if err != nil {
		t.Fatal(err)
	}
	if got["stop_reason"] != "tool_use" {
		t.Fatalf("response = %#v", got)
	}

	invalid := strings.Replace(valid, `{\"path\":\"README.md\"}`, `{bad`, 1)
	if got, err := aggregateAnthropicSSE(strings.NewReader(invalid), "glm-5.2"); err == nil {
		t.Fatalf("invalid tool EOF returned %#v", got)
	}
}

func TestAggregateAnthropicSSERejectsMalformedContentAtEOF(t *testing.T) {
	streams := []string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":null}\n\n",
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":\"bad\",\"content_block\":null}\n\n",
	}
	for _, stream := range streams {
		if got, err := aggregateAnthropicSSE(strings.NewReader(stream), "glm-5.2"); err == nil {
			t.Fatalf("malformed stream returned %#v", got)
		}
	}
}

func TestAnthropicStreamingEOFHandlesClosedToolUse(t *testing.T) {
	for _, tc := range []struct {
		name             string
		partialJSON      string
		wantMessageDelta bool
		wantToolUse      bool
	}{
		{name: "valid", partialJSON: `{"path":"README.md"}`, wantMessageDelta: true, wantToolUse: true},
		{name: "invalid", partialJSON: `{bad`, wantMessageDelta: false, wantToolUse: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\n")
				fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"read\",\"input\":{}}}\n\n")
				fmt.Fprintf(w, "event: content_block_delta\ndata: %s\n\n", mustJSON(map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "input_json_delta", "partial_json": tc.partialJSON}}))
				fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
			}))
			defer upstream.Close()

			srv := newTestServer(upstream.URL)
			req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.2","messages":[{}],"stream":true}`))
			req.Header.Set("x-api-key", "client-token")
			rec := httptest.NewRecorder()
			srv.routes().ServeHTTP(rec, req)
			stream := rec.Body.String()
			if strings.Contains(stream, `"type":"message_delta"`) != tc.wantMessageDelta || strings.Contains(stream, `"stop_reason":"tool_use"`) != tc.wantToolUse {
				t.Fatalf("stream = %s", stream)
			}
		})
	}
}

func TestAnthropicStreamingEOFDoesNotCompleteMalformedTerminalEvents(t *testing.T) {
	streams := []string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"text\":\"x\"}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":null}\n\n",
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"text\":\"x\"}}\n\nevent: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":9}\n\n",
	}
	for _, stream := range streams {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, stream)
		}))
		srv := newTestServer(upstream.URL)
		req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.2","messages":[{}],"stream":true}`))
		req.Header.Set("x-api-key", "client-token")
		rec := httptest.NewRecorder()
		srv.routes().ServeHTTP(rec, req)
		upstream.Close()
		if strings.Contains(rec.Body.String(), `"type":"message_stop"`) {
			t.Fatalf("malformed stream was completed: %s", rec.Body.String())
		}
	}
}

func TestAggregateAnthropicSSEPreservesThinkingAndExtendedUsage(t *testing.T) {
	stream := strings.Join([]string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":9,\"cache_read_input_tokens\":5}}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\",\"signature\":\"\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"reason\"}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"signature_delta\",\"signature\":\"signed\"}}\n\n",
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":3,\"service_tier\":\"standard\"}}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
	}, "")
	got, err := aggregateAnthropicSSE(strings.NewReader(stream), "glm-5.2")
	if err != nil {
		t.Fatal(err)
	}
	block := got["content"].([]map[string]any)[0]
	if block["thinking"] != "reason" || block["signature"] != "signed" {
		t.Fatalf("thinking block = %#v", block)
	}
	usage := got["usage"].(map[string]any)
	if intValue(usage["cache_read_input_tokens"]) != 5 || usage["service_tier"] != "standard" {
		t.Fatalf("usage = %#v", usage)
	}
}

func TestAggregateAnthropicSSEKeepsToolInputObject(t *testing.T) {
	stream := strings.Join([]string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"tool\",\"input\":{\"initial\":true}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"partial_json\":\"{\\\"later\\\":1}\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_2\",\"name\":\"tool\",\"input\":{}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"partial_json\":\"null\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_3\",\"name\":\"tool\",\"input\":{}}}\n\n",
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"partial_json\":\"{} {}\"}}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
	}, "")
	got, err := aggregateAnthropicSSE(strings.NewReader(stream), "glm-5.2")
	if err != nil {
		t.Fatal(err)
	}
	content := got["content"].([]map[string]any)
	merged := content[0]["input"].(map[string]any)
	if merged["initial"] != true || intValue(merged["later"]) != 1 {
		t.Fatalf("merged input = %#v", merged)
	}
	if content[1]["input"].(map[string]any)["_raw"] != "null" || content[2]["input"].(map[string]any)["_raw"] != "{} {}" {
		t.Fatalf("fallback inputs = %#v", content)
	}
}

func TestAggregateAnthropicSSENormalizesToolInputWithoutDeltas(t *testing.T) {
	stream := strings.Join([]string{
		"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_tools\",\"container\":{\"id\":\"container_1\"}}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"missing\"}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_2\",\"name\":\"null\",\"input\":null}}\n\n",
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_3\",\"name\":\"string\",\"input\":\"bad\"}}\n\n",
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
	}, "")
	got, err := aggregateAnthropicSSE(strings.NewReader(stream), "glm-5.2")
	if err != nil {
		t.Fatal(err)
	}
	if got["container"].(map[string]any)["id"] != "container_1" {
		t.Fatalf("message metadata = %#v", got)
	}
	content := got["content"].([]map[string]any)
	if len(content[0]["input"].(map[string]any)) != 0 || len(content[1]["input"].(map[string]any)) != 0 {
		t.Fatalf("empty inputs = %#v", content)
	}
	if content[2]["input"].(map[string]any)["_raw"] != "bad" {
		t.Fatalf("string input = %#v", content[2])
	}
}

func TestAnthropicMessagesAuthPrecedenceAndBillingDeduplication(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "x-api-token" {
			t.Fatalf("x-api-key = %q", r.Header.Get("x-api-key"))
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(body["system"])
		if strings.Count(strings.ToLower(string(raw)), "x-anthropic-billing-header:") != 1 {
			t.Fatalf("system = %s", raw)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer upstream.Close()

	srv := newTestServer(upstream.URL)
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"glm-5.2","messages":[{}],"stream":true,"system":"x-anthropic-billing-header: already present"}`))
	req.Header.Set("x-api-key", "x-api-token")
	req.Header.Set("Authorization", "Bearer bearer-token")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
}
