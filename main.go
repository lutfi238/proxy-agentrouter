package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type config struct {
	ListenAddr          string
	AgentRouterBaseURL  string
	UpstreamMode        string
	OpenAIChatPath      string
	AgentRouterPath     string
	FallbackAPIKey      string
	AnthropicVersion    string
	AnthropicBeta       string
	UserAgent           string
	StainlessRuntime    string
	StainlessRuntimeVer string
	StainlessPackageVer string
	InjectBillingHeader bool
	BillingHeaderText   string
	ModelPrefix         string
	DefaultMaxTokens    int
	Timeout             time.Duration
	MaxBodyBytes        int64
	Models              []string
}

type server struct {
	cfg    config
	client *http.Client
}

type openAIChatRequest struct {
	Model               string          `json:"model"`
	Messages            []openAIMessage `json:"messages"`
	Temperature         *float64        `json:"temperature,omitempty"`
	TopP                *float64        `json:"top_p,omitempty"`
	MaxTokens           *int            `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int            `json:"max_completion_tokens,omitempty"`
	Stream              bool            `json:"stream,omitempty"`
	Stop                any             `json:"stop,omitempty"`
	Tools               []openAITool    `json:"tools,omitempty"`
	ToolChoice          any             `json:"tool_choice,omitempty"`
}

type openAIMessage struct {
	Role       string `json:"role"`
	Content    any    `json:"content,omitempty"`
	Name       string `json:"name,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	ToolCalls  []any  `json:"tool_calls,omitempty"`
}

type openAITool struct {
	Type     string         `json:"type,omitempty"`
	Function openAIFunction `json:"function,omitempty"`
}

type openAIFunction struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

type responsesRequest struct {
	Model               string   `json:"model"`
	Input               any      `json:"input"`
	Instructions        string   `json:"instructions,omitempty"`
	Temperature         *float64 `json:"temperature,omitempty"`
	TopP                *float64 `json:"top_p,omitempty"`
	MaxOutputTokens     *int     `json:"max_output_tokens,omitempty"`
	MaxTokens           *int     `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int     `json:"max_completion_tokens,omitempty"`
	Stream              bool     `json:"stream,omitempty"`
	Stop                any      `json:"stop,omitempty"`
	Tools               []any    `json:"tools,omitempty"`
	ToolChoice          any      `json:"tool_choice,omitempty"`
	PreviousResponseID  string   `json:"previous_response_id,omitempty"`
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []map[string]any `json:"content"`
}

func main() {
	if err := loadDotEnv(".env"); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("warning: failed to load .env: %v", err)
	}

	cfg := loadConfig()
	srv := newServer(cfg)

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.Timeout,
		WriteTimeout:      cfg.Timeout,
		IdleTimeout:       90 * time.Second,
	}

	log.Printf("agentrouter-openai-proxy listening on %s", cfg.ListenAddr)
	log.Fatal(httpServer.ListenAndServe())
}

func loadConfig() config {
	listenAddr := env("LISTEN_ADDR", "")
	if listenAddr == "" {
		port := env("PORT", "8080")
		if strings.HasPrefix(port, ":") {
			listenAddr = port
		} else {
			listenAddr = ":" + port
		}
	}

	timeout, err := time.ParseDuration(env("AGENTROUTER_TIMEOUT", "5m"))
	if err != nil || timeout <= 0 {
		timeout = 5 * time.Minute
	}

	return config{
		ListenAddr:          listenAddr,
		AgentRouterBaseURL:  env("AGENTROUTER_BASE_URL", "https://agentrouter.org"),
		UpstreamMode:        normalizeUpstreamMode(env("AGENTROUTER_UPSTREAM_MODE", "anthropic")),
		OpenAIChatPath:      env("AGENTROUTER_CHAT_COMPLETIONS_PATH", "/v1/chat/completions"),
		AgentRouterPath:     env("AGENTROUTER_MESSAGES_PATH", "/v1/messages?beta=true"),
		FallbackAPIKey:      env("AGENTROUTER_API_KEY", ""),
		AnthropicVersion:    env("ANTHROPIC_VERSION", "2023-06-01"),
		AnthropicBeta:       env("ANTHROPIC_BETA", "claude-code-20250219,interleaved-thinking-2025-05-14,context-management-2025-06-27,prompt-caching-scope-2026-01-05,advisor-tool-2026-03-01,effort-2025-11-24"),
		UserAgent:           env("AGENTROUTER_USER_AGENT", "claude-cli/2.1.145 (external, sdk-cli)"),
		StainlessRuntime:    env("AGENTROUTER_STAINLESS_RUNTIME", "node"),
		StainlessRuntimeVer: env("AGENTROUTER_STAINLESS_RUNTIME_VERSION", "v24.3.0"),
		StainlessPackageVer: env("AGENTROUTER_STAINLESS_PACKAGE_VERSION", "0.93.0"),
		InjectBillingHeader: envBool("AGENTROUTER_INJECT_BILLING_HEADER", true),
		BillingHeaderText:   env("AGENTROUTER_BILLING_HEADER", "x-anthropic-billing-header: cc_version=2.1.145.560; cc_entrypoint=sdk-cli; cch=00000;"),
		ModelPrefix:         env("AGENTROUTER_MODEL_PREFIX", "agentrouter/"),
		DefaultMaxTokens:    envInt("AGENTROUTER_DEFAULT_MAX_TOKENS", 32768),
		Timeout:             timeout,
		MaxBodyBytes:        int64(envInt("MAX_BODY_BYTES", 16*1024*1024)),
		Models: envCSV("AGENTROUTER_MODELS", []string{
			"claude-opus-4-6",
			"claude-opus-4-7",
			"claude-opus-4-8",
			"glm-5.2",
			"gpt-5.5",
			"kimi-k3",
		}),
	}
}

func newServer(cfg config) *server {
	return &server{
		cfg: cfg,
		client: &http.Client{
			Timeout: cfg.Timeout,
		},
	}
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/models", s.handleModels)
	mux.HandleFunc("/v1/models", s.handleModels)
	mux.HandleFunc("/chat/completions", s.handleChatCompletions)
	mux.HandleFunc("/v1/chat/completions", s.handleChatCompletions)
	mux.HandleFunc("/responses", s.handleResponses)
	mux.HandleFunc("/v1/responses", s.handleResponses)
	mux.HandleFunc("/messages", s.handleAnthropicMessages)
	mux.HandleFunc("/v1/messages", s.handleAnthropicMessages)
	mux.HandleFunc("/v1", s.handleDiscovery)
	mux.HandleFunc("/", s.handleDiscovery)
	return mux
}

func (s *server) handleDiscovery(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/v1" {
		s.handleNotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"object":      "agentrouter_openai_proxy",
		"api_version": "v1",
		"endpoints": map[string]any{
			"models":           "/v1/models",
			"chat_completions": "/v1/chat/completions",
			"responses":        "/v1/responses",
		},
	})
}

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *server) handleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error")
		return
	}

	now := time.Now().Unix()
	data := make([]map[string]any, 0, len(s.cfg.Models))
	for _, model := range s.cfg.Models {
		data = append(data, map[string]any{
			"id":       model,
			"object":   "model",
			"created":  now,
			"owned_by": "agentrouter",
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   data,
	})
}

func (s *server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	writeOpenAIError(w, http.StatusNotFound, "endpoint not found", "invalid_request_error")
}

func (s *server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAnthropicError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error")
		return
	}

	apiKey := anthropicAPIKey(r, s.cfg.FallbackAPIKey)
	if apiKey == "" {
		writeAnthropicError(w, http.StatusUnauthorized, "missing x-api-key, Authorization bearer token, or AGENTROUTER_API_KEY", "authentication_error")
		return
	}

	rawRequest, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes))
	if err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "failed to read request body: "+err.Error(), "invalid_request_error")
		return
	}
	var body map[string]any
	decoder := json.NewDecoder(bytes.NewReader(rawRequest))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error(), "invalid_request_error")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeAnthropicError(w, http.StatusBadRequest, "invalid JSON body: trailing data", "invalid_request_error")
		return
	}
	clientStream, _ := body["stream"].(bool)
	if err := s.normalizeAnthropicRequest(body); err != nil {
		writeAnthropicError(w, http.StatusBadRequest, err.Error(), "invalid_request_error")
		return
	}
	payload, err := json.Marshal(body)
	if err != nil {
		writeAnthropicError(w, http.StatusInternalServerError, "failed to encode upstream request", "api_error")
		return
	}
	upstreamURL, err := upstreamMessagesURL(s.cfg)
	if err != nil {
		writeAnthropicError(w, http.StatusInternalServerError, "invalid AgentRouter upstream URL: "+err.Error(), "api_error")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()
	upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(payload))
	if err != nil {
		writeAnthropicError(w, http.StatusInternalServerError, "failed to create upstream request", "api_error")
		return
	}
	s.setUpstreamHeaders(upstreamReq, apiKey, true)
	upstreamResp, err := s.client.Do(upstreamReq)
	if err != nil {
		writeAnthropicError(w, http.StatusBadGateway, "AgentRouter request failed: "+err.Error(), "api_error")
		return
	}
	defer upstreamResp.Body.Close()
	if upstreamResp.StatusCode < 200 || upstreamResp.StatusCode >= 300 {
		writeAnthropicUpstreamError(w, upstreamResp)
		return
	}
	if clientStream {
		streamAnthropicNative(w, upstreamResp.Body)
		return
	}
	result, err := aggregateAnthropicSSE(upstreamResp.Body, stringValue(body["model"]))
	if err != nil {
		writeAnthropicError(w, http.StatusBadGateway, "failed to aggregate AgentRouter response: "+err.Error(), "api_error")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func streamAnthropicNative(w http.ResponseWriter, body io.Reader) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	seenMessageStart := false
	seenMessageStop := false
	seenMessageDelta := false
	seenContent := false
	malformed := false
	openBlocks := make(map[int]string)
	allBlocks := make(map[int]string)
	toolJSON := make(map[int]string)
	toolInputValid := make(map[int]bool)
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		fmt.Fprintln(w, line)
		if flusher != nil && line == "" {
			flusher.Flush()
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			var payload map[string]any
			if json.Unmarshal([]byte(strings.TrimSpace(value)), &payload) != nil {
				malformed = true
				continue
			}
			switch stringValue(payload["type"]) {
			case "message_start":
				_, seenMessageStart = payload["message"].(map[string]any)
				malformed = malformed || !seenMessageStart
			case "content_block_start":
				index, indexOK := anthropicBlockIndex(payload["index"])
				block, blockOK := payload["content_block"].(map[string]any)
				blockType := stringValue(block["type"])
				if !indexOK || !blockOK || blockType == "" {
					malformed = true
					continue
				}
				seenContent = true
				openBlocks[index] = blockType
				allBlocks[index] = blockType
				if blockType == "tool_use" {
					_, toolInputValid[index] = block["input"].(map[string]any)
				}
			case "content_block_delta":
				index, indexOK := anthropicBlockIndex(payload["index"])
				delta, deltaOK := payload["delta"].(map[string]any)
				if !indexOK || !deltaOK || openBlocks[index] == "" {
					malformed = true
					continue
				}
				seenContent = true
				if partial, ok := delta["partial_json"].(string); ok {
					toolJSON[index] += partial
				}
			case "content_block_stop":
				index, ok := anthropicBlockIndex(payload["index"])
				if !ok || openBlocks[index] == "" {
					malformed = true
					continue
				}
				delete(openBlocks, index)
			case "message_delta":
				delta, ok := payload["delta"].(map[string]any)
				stopReason, reasonOK := delta["stop_reason"].(string)
				if !ok || !reasonOK || strings.TrimSpace(stopReason) == "" {
					malformed = true
					continue
				}
				seenMessageDelta = true
			case "message_stop", "error":
				seenMessageStop = true
			}
		}
	}
	if scanner.Err() != nil || seenMessageStop || malformed || !seenMessageStart || !seenContent {
		return
	}
	stopReason := "end_turn"
	for index, blockType := range allBlocks {
		if blockType != "tool_use" {
			continue
		}
		if raw := toolJSON[index]; raw != "" {
			var input map[string]any
			if !decodeSingleJSONObject(raw, &input) {
				return
			}
		} else if !toolInputValid[index] {
			return
		}
		stopReason = "tool_use"
	}
	indices := make([]int, 0, len(openBlocks))
	for index := range openBlocks {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	for _, index := range indices {
		writeAnthropicSSEEvent(w, flusher, "content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": index,
		})
	}
	if !seenMessageDelta {
		writeAnthropicSSEEvent(w, flusher, "message_delta", map[string]any{
			"type":  "message_delta",
			"delta": map[string]any{"stop_reason": stopReason, "stop_sequence": nil},
			"usage": map[string]any{"output_tokens": 0},
		})
	}
	writeAnthropicSSEEvent(w, flusher, "message_stop", map[string]any{"type": "message_stop"})
}

func anthropicBlockIndex(value any) (int, bool) {
	var index int
	switch v := value.(type) {
	case json.Number:
		n, err := v.Int64()
		if err != nil || n < 0 {
			return 0, false
		}
		index = int(n)
	case float64:
		if v < 0 || v != float64(int(v)) {
			return 0, false
		}
		index = int(v)
	case int:
		if v < 0 {
			return 0, false
		}
		index = v
	default:
		return 0, false
	}
	return index, true
}

func decodeSingleJSONObject(raw string, target *map[string]any) bool {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil || *target == nil {
		return false
	}
	var trailing any
	return errors.Is(decoder.Decode(&trailing), io.EOF)
}

func writeAnthropicSSEEvent(w io.Writer, flusher http.Flusher, event string, payload map[string]any) {
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, mustJSON(payload))
	if flusher != nil {
		flusher.Flush()
	}
}

func anthropicAPIKey(r *http.Request, fallback string) string {
	for _, key := range []string{r.Header.Get("x-api-key"), bearerToken(r.Header.Get("Authorization")), fallback} {
		if !isLocalClientAPIKey(key) {
			return strings.TrimSpace(key)
		}
	}
	return ""
}

func (s *server) normalizeAnthropicRequest(body map[string]any) error {
	modelValue, ok := body["model"].(string)
	if !ok {
		return errors.New("model must be a non-empty string")
	}
	model := strings.TrimSpace(modelValue)
	if model == "" {
		return errors.New("model is required")
	}
	messages, ok := body["messages"].([]any)
	if !ok || len(messages) == 0 {
		return errors.New("messages must contain at least one item")
	}
	if s.cfg.ModelPrefix != "" && strings.HasPrefix(model, s.cfg.ModelPrefix) {
		model = strings.TrimPrefix(model, s.cfg.ModelPrefix)
	}
	if strings.TrimSpace(model) == "" {
		return errors.New("model is required after prefix stripping")
	}
	body["model"] = model
	body["stream"] = true
	if intValue(body["max_tokens"]) <= 0 {
		body["max_tokens"] = s.cfg.DefaultMaxTokens
	}
	if s.cfg.InjectBillingHeader && strings.TrimSpace(s.cfg.BillingHeaderText) != "" {
		if !anthropicSystemHasBillingHeader(body["system"]) {
			systemBlocks := nativeAnthropicSystemBlocks(body["system"])
			systemBlocks = append([]map[string]any{textBlock(s.cfg.BillingHeaderText)}, systemBlocks...)
			body["system"] = systemBlocks
		}
	}
	return nil
}

func anthropicSystemHasBillingHeader(system any) bool {
	raw, _ := json.Marshal(system)
	return strings.Contains(strings.ToLower(string(raw)), "x-anthropic-billing-header:")
}

func nativeAnthropicSystemBlocks(system any) []map[string]any {
	switch value := system.(type) {
	case nil:
		return nil
	case string:
		return []map[string]any{textBlock(value)}
	case map[string]any:
		return []map[string]any{value}
	case []any:
		blocks := make([]map[string]any, 0, len(value))
		for _, item := range value {
			if block, ok := item.(map[string]any); ok {
				blocks = append(blocks, block)
				continue
			}
			blocks = append(blocks, textBlock(fmt.Sprint(item)))
		}
		return blocks
	default:
		return []map[string]any{textBlock(fmt.Sprint(value))}
	}
}

func writeAnthropicError(w http.ResponseWriter, status int, message string, errorType string) {
	writeJSON(w, status, map[string]any{
		"type": "error",
		"error": map[string]any{
			"type":    errorType,
			"message": message,
		},
	})
}

func writeAnthropicUpstreamError(w http.ResponseWriter, resp *http.Response) {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	var payload any
	if len(raw) > 0 && json.Unmarshal(raw, &payload) == nil {
		writeJSON(w, resp.StatusCode, payload)
		return
	}
	message := strings.TrimSpace(string(raw))
	if message == "" {
		message = resp.Status
	}
	writeAnthropicError(w, resp.StatusCode, message, "api_error")
}

func (s *server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error")
		return
	}

	apiKey := bearerToken(r.Header.Get("Authorization"))
	if apiKey == "" || isLocalClientAPIKey(apiKey) {
		apiKey = s.cfg.FallbackAPIKey
	}
	if apiKey == "" {
		writeOpenAIError(w, http.StatusUnauthorized, "missing Authorization bearer token or AGENTROUTER_API_KEY", "authentication_error")
		return
	}

	rawRequest, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes))
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "failed to read request body: "+err.Error(), "invalid_request_error")
		return
	}

	var openAIReq openAIChatRequest
	decoder := json.NewDecoder(bytes.NewReader(rawRequest))
	decoder.UseNumber()
	if err := decoder.Decode(&openAIReq); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error(), "invalid_request_error")
		return
	}
	if s.cfg.UpstreamMode == "openai" {
		s.handleOpenAIUpstream(w, r, rawRequest, openAIReq, apiKey)
		return
	}

	anthropicReq, err := s.translateRequest(openAIReq)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error")
		return
	}

	payload, err := json.Marshal(anthropicReq)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "failed to encode upstream request", "server_error")
		return
	}

	upstreamURL, err := upstreamMessagesURL(s.cfg)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "invalid AgentRouter upstream URL: "+err.Error(), "server_error")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()

	upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(payload))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "failed to create upstream request", "server_error")
		return
	}
	s.setUpstreamHeaders(upstreamReq, apiKey, openAIReq.Stream)

	upstreamResp, err := s.client.Do(upstreamReq)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "AgentRouter request failed: "+err.Error(), "upstream_error")
		return
	}
	defer upstreamResp.Body.Close()

	if upstreamResp.StatusCode < 200 || upstreamResp.StatusCode >= 300 {
		s.writeUpstreamError(w, upstreamResp)
		return
	}

	if openAIReq.Stream {
		s.streamAnthropicToOpenAI(w, upstreamResp.Body, openAIReq.Model)
		return
	}

	transformed, err := transformAnthropicSSEToOpenAIResponse(upstreamResp.Body, openAIReq.Model)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "failed to translate AgentRouter response: "+err.Error(), "upstream_error")
		return
	}

	writeJSON(w, http.StatusOK, transformed)
}

func (s *server) handleResponses(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error")
		return
	}

	apiKey := bearerToken(r.Header.Get("Authorization"))
	if apiKey == "" || isLocalClientAPIKey(apiKey) {
		apiKey = s.cfg.FallbackAPIKey
	}
	if apiKey == "" {
		writeOpenAIError(w, http.StatusUnauthorized, "missing Authorization bearer token or AGENTROUTER_API_KEY", "authentication_error")
		return
	}

	rawRequest, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes))
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "failed to read request body: "+err.Error(), "invalid_request_error")
		return
	}

	chatReq, err := responsesToChatRequest(rawRequest)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error")
		return
	}

	if s.cfg.UpstreamMode == "openai" {
		chatPayload, err := json.Marshal(chatReq)
		if err != nil {
			writeOpenAIError(w, http.StatusInternalServerError, "failed to encode upstream request", "server_error")
			return
		}
		s.handleOpenAIUpstream(w, r, chatPayload, chatReq, apiKey)
		return
	}

	anthropicReq, err := s.translateRequest(chatReq)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error")
		return
	}

	payload, err := json.Marshal(anthropicReq)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "failed to encode upstream request", "server_error")
		return
	}

	upstreamURL, err := upstreamMessagesURL(s.cfg)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "invalid AgentRouter upstream URL: "+err.Error(), "server_error")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()

	upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(payload))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "failed to create upstream request", "server_error")
		return
	}
	s.setUpstreamHeaders(upstreamReq, apiKey, true)

	upstreamResp, err := s.client.Do(upstreamReq)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "AgentRouter request failed: "+err.Error(), "upstream_error")
		return
	}
	defer upstreamResp.Body.Close()

	if upstreamResp.StatusCode < 200 || upstreamResp.StatusCode >= 300 {
		s.writeUpstreamError(w, upstreamResp)
		return
	}

	if chatReq.Stream {
		s.streamAnthropicToResponses(w, upstreamResp.Body, chatReq.Model)
		return
	}

	chatResponse, err := transformAnthropicSSEToOpenAIResponse(upstreamResp.Body, chatReq.Model)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "failed to translate AgentRouter response: "+err.Error(), "upstream_error")
		return
	}
	writeJSON(w, http.StatusOK, chatResponseToResponses(chatResponse, chatReq.Model))
}

func (s *server) handleOpenAIUpstream(w http.ResponseWriter, r *http.Request, rawRequest []byte, openAIReq openAIChatRequest, apiKey string) {
	if strings.TrimSpace(openAIReq.Model) == "" {
		writeOpenAIError(w, http.StatusBadRequest, "model is required", "invalid_request_error")
		return
	}
	if len(openAIReq.Messages) == 0 {
		writeOpenAIError(w, http.StatusBadRequest, "messages must contain at least one item", "invalid_request_error")
		return
	}

	payload, err := normalizeOpenAIUpstreamPayload(rawRequest, s.cfg)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error")
		return
	}
	upstreamURL, err := upstreamOpenAIChatURL(s.cfg)
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "invalid AgentRouter upstream URL: "+err.Error(), "server_error")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()

	upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(payload))
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "failed to create upstream request", "server_error")
		return
	}
	s.setOpenAIUpstreamHeaders(upstreamReq, apiKey, openAIReq.Stream)

	upstreamResp, err := s.client.Do(upstreamReq)
	if err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "AgentRouter request failed: "+err.Error(), "upstream_error")
		return
	}
	defer upstreamResp.Body.Close()

	if upstreamResp.StatusCode < 200 || upstreamResp.StatusCode >= 300 {
		s.writeUpstreamError(w, upstreamResp)
		return
	}

	if openAIReq.Stream {
		proxyRawStream(w, upstreamResp.Body, upstreamResp.Header.Get("Content-Type"))
		return
	}
	proxyRawJSON(w, upstreamResp.Body, upstreamResp.Header.Get("Content-Type"))
}

func (s *server) translateRequest(req openAIChatRequest) (map[string]any, error) {
	if strings.TrimSpace(req.Model) == "" {
		return nil, errors.New("model is required")
	}
	if len(req.Messages) == 0 {
		return nil, errors.New("messages must contain at least one item")
	}

	model := req.Model
	if s.cfg.ModelPrefix != "" && strings.HasPrefix(model, s.cfg.ModelPrefix) {
		model = strings.TrimPrefix(model, s.cfg.ModelPrefix)
	}

	maxTokens := s.cfg.DefaultMaxTokens
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		maxTokens = *req.MaxTokens
	}
	if req.MaxCompletionTokens != nil && *req.MaxCompletionTokens > 0 {
		maxTokens = *req.MaxCompletionTokens
	}

	systemBlocks := make([]map[string]any, 0)
	anthropicMessages := make([]anthropicMessage, 0, len(req.Messages))
	for _, message := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(message.Role))
		blocks := contentToAnthropicBlocks(message.Content)

		switch role {
		case "system", "developer":
			if len(blocks) == 0 {
				blocks = []map[string]any{textBlock("")}
			}
			systemBlocks = append(systemBlocks, blocks...)
		case "assistant":
			blocks = append(blocks, openAIToolCallsToAnthropicBlocks(message.ToolCalls)...)
			if len(blocks) == 0 {
				blocks = []map[string]any{textBlock("")}
			}
			anthropicMessages = appendOrMergeMessage(anthropicMessages, "assistant", blocks)
		case "tool", "function":
			if message.ToolCallID != "" {
				anthropicMessages = appendOrMergeMessage(anthropicMessages, "user", []map[string]any{toolResultBlock(message.ToolCallID, blocksToText(blocks))})
				continue
			}
			label := role
			if message.Name != "" {
				label += " " + message.Name
			}
			anthropicMessages = appendOrMergeMessage(anthropicMessages, "user", []map[string]any{textBlock(label + " result:\n" + blocksToText(blocks))})
		default:
			if len(blocks) == 0 {
				blocks = []map[string]any{textBlock("")}
			}
			anthropicMessages = appendOrMergeMessage(anthropicMessages, "user", blocks)
		}
	}

	if len(anthropicMessages) == 0 {
		return nil, errors.New("at least one non-system user or assistant message is required")
	}
	if s.cfg.InjectBillingHeader && strings.TrimSpace(s.cfg.BillingHeaderText) != "" && !hasBillingHeader(systemBlocks) {
		systemBlocks = append([]map[string]any{textBlock(s.cfg.BillingHeaderText)}, systemBlocks...)
	}

	log.Printf("chat request model=%s stream=%v tools=%d default_max_tokens=%d requested_max_tokens=%s requested_max_completion_tokens=%s upstream_max_tokens=%d", model, req.Stream, len(req.Tools), s.cfg.DefaultMaxTokens, optionalIntString(req.MaxTokens), optionalIntString(req.MaxCompletionTokens), maxTokens)

	body := map[string]any{
		"model":      model,
		"messages":   anthropicMessages,
		"max_tokens": maxTokens,
		"stream":     true,
	}
	if len(systemBlocks) > 0 {
		body["system"] = systemBlocks
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		body["top_p"] = *req.TopP
	}
	if stopSequences := normalizeStop(req.Stop); len(stopSequences) > 0 {
		body["stop_sequences"] = stopSequences
	}
	if tools := openAIToolsToAnthropicTools(req.Tools); len(tools) > 0 {
		body["tools"] = tools
		if toolChoice := openAIToolChoiceToAnthropic(req.ToolChoice); toolChoice != nil {
			body["tool_choice"] = toolChoice
		}
	}

	return body, nil
}

func (s *server) setUpstreamHeaders(req *http.Request, apiKey string, stream bool) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", s.cfg.AnthropicVersion)
	req.Header.Set("anthropic-beta", s.cfg.AnthropicBeta)
	req.Header.Set("anthropic-dangerous-direct-browser-access", "true")
	req.Header.Set("x-app", "cli")
	req.Header.Set("User-Agent", s.cfg.UserAgent)
	req.Header.Set("X-Claude-Code-Session-Id", randomUUIDLike())
	req.Header.Set("X-Stainless-Arch", "x64")
	req.Header.Set("X-Stainless-Lang", "js")
	req.Header.Set("X-Stainless-OS", "Windows")
	req.Header.Set("X-Stainless-Package-Version", s.cfg.StainlessPackageVer)
	req.Header.Set("X-Stainless-Retry-Count", "0")
	req.Header.Set("X-Stainless-Runtime", s.cfg.StainlessRuntime)
	req.Header.Set("X-Stainless-Runtime-Version", s.cfg.StainlessRuntimeVer)
	req.Header.Set("X-Stainless-Timeout", strconv.Itoa(int(s.cfg.Timeout.Seconds())))
}

func (s *server) setOpenAIUpstreamHeaders(req *http.Request, apiKey string, stream bool) {
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("User-Agent", "agentrouter-openai-proxy/0.1")
}

func (s *server) writeUpstreamError(w http.ResponseWriter, resp *http.Response) {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	message := strings.TrimSpace(string(raw))
	if message == "" {
		message = resp.Status
	}
	writeOpenAIError(w, resp.StatusCode, message, "upstream_error")
}

func (s *server) streamAnthropicToOpenAI(w http.ResponseWriter, body io.Reader, model string) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	id := "chatcmpl-" + randomHex(12)
	created := time.Now().Unix()
	pendingFinishReason := "stop"
	finished := false
	var usage map[string]any
	seenToolUse := false

	writeOpenAIStreamChunk(w, flusher, id, created, model, map[string]any{"role": "assistant"}, nil)

	processFrame := func(event string, dataLines []string) {
		if finished || len(dataLines) == 0 {
			return
		}
		data := strings.Join(dataLines, "\n")
		if strings.TrimSpace(data) == "[DONE]" {
			if usage != nil {
				writeOpenAIUsageStreamChunk(w, flusher, id, created, model, usage)
			}
			writeOpenAIStreamChunk(w, flusher, id, created, model, map[string]any{}, pendingFinishReason)
			writeSSEData(w, flusher, "[DONE]")
			finished = true
			return
		}

		var payload map[string]any
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			return
		}

		if _, ok := payload["choices"]; ok {
			writeSSEData(w, flusher, mustJSON(payload))
			return
		}

		eventType := stringValue(payload["type"])
		if eventType == "" {
			eventType = event
		}

		switch eventType {
		case "content_block_start":
			if contentBlock, ok := payload["content_block"].(map[string]any); ok && stringValue(contentBlock["type"]) == "text" {
				if text := stringValue(contentBlock["text"]); text != "" {
					writeOpenAIStreamChunk(w, flusher, id, created, model, map[string]any{"content": text}, nil)
				}
			} else if contentBlock, ok := payload["content_block"].(map[string]any); ok && stringValue(contentBlock["type"]) == "tool_use" {
				seenToolUse = true
				pendingFinishReason = "tool_calls"
				index := intValue(payload["index"])
				toolCall := map[string]any{
					"index": index,
					"id":    stringValue(contentBlock["id"]),
					"type":  "function",
					"function": map[string]any{
						"name":      stringValue(contentBlock["name"]),
						"arguments": "",
					},
				}
				if input, ok := contentBlock["input"].(map[string]any); ok && len(input) > 0 {
					toolCall["function"].(map[string]any)["arguments"] = mustJSON(input)
				}
				writeOpenAIStreamChunk(w, flusher, id, created, model, map[string]any{"tool_calls": []map[string]any{toolCall}}, nil)
			}
		case "content_block_delta":
			if delta, ok := payload["delta"].(map[string]any); ok {
				if text := stringValue(delta["text"]); text != "" {
					writeOpenAIStreamChunk(w, flusher, id, created, model, map[string]any{"content": text}, nil)
				} else if partialJSON := stringValue(delta["partial_json"]); partialJSON != "" {
					seenToolUse = true
					pendingFinishReason = "tool_calls"
					index := intValue(payload["index"])
					writeOpenAIStreamChunk(w, flusher, id, created, model, map[string]any{"tool_calls": []map[string]any{{
						"index": index,
						"function": map[string]any{
							"arguments": partialJSON,
						},
					}}}, nil)
				}
			}
		case "message_delta":
			if delta, ok := payload["delta"].(map[string]any); ok {
				if stopReason := mapStopReason(stringValue(delta["stop_reason"])); stopReason != "" {
					pendingFinishReason = stopReason
				}
			}
			if pendingFinishReason == "stop" && seenToolUse {
				pendingFinishReason = "tool_calls"
			}
			if mappedUsage, ok := openAIUsage(payload["usage"]); ok {
				usage = mappedUsage
			}
		case "message_stop":
			if usage != nil {
				writeOpenAIUsageStreamChunk(w, flusher, id, created, model, usage)
			}
			writeOpenAIStreamChunk(w, flusher, id, created, model, map[string]any{}, pendingFinishReason)
			writeSSEData(w, flusher, "[DONE]")
			finished = true
		case "error":
			writeSSEData(w, flusher, mustJSON(map[string]any{"error": payload}))
			writeSSEData(w, flusher, "[DONE]")
			finished = true
		}
	}

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var event string
	var dataLines []string
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			processFrame(event, dataLines)
			event = ""
			dataLines = nil
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if value, ok := strings.CutPrefix(line, "event:"); ok {
			event = strings.TrimSpace(value)
			continue
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			value = strings.TrimPrefix(value, " ")
			dataLines = append(dataLines, value)
		}
	}
	if len(dataLines) > 0 {
		processFrame(event, dataLines)
	}
	if scanner.Err() != nil && !finished {
		writeSSEData(w, flusher, mustJSON(map[string]any{
			"error": map[string]any{
				"message": "failed to read AgentRouter stream: " + scanner.Err().Error(),
				"type":    "upstream_error",
			},
		}))
		writeSSEData(w, flusher, "[DONE]")
		return
	}
	if !finished {
		if usage != nil {
			writeOpenAIUsageStreamChunk(w, flusher, id, created, model, usage)
		}
		writeOpenAIStreamChunk(w, flusher, id, created, model, map[string]any{}, pendingFinishReason)
		writeSSEData(w, flusher, "[DONE]")
	}
}

func transformAnthropicResponse(raw []byte, requestedModel string) (map[string]any, error) {
	var upstream map[string]any
	if err := json.Unmarshal(raw, &upstream); err != nil {
		return nil, err
	}

	if _, ok := upstream["choices"]; ok {
		return upstream, nil
	}

	created := time.Now().Unix()
	id := stringValue(upstream["id"])
	if id == "" {
		id = randomHex(12)
	}
	if !strings.HasPrefix(id, "chatcmpl-") {
		id = "chatcmpl-" + id
	}

	model := requestedModel
	if upstreamModel := stringValue(upstream["model"]); upstreamModel != "" {
		model = upstreamModel
	}

	finishReason := mapStopReason(stringValue(upstream["stop_reason"]))
	if finishReason == "" {
		finishReason = "stop"
	}

	result := map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   model,
		"choices": []map[string]any{
			{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": anthropicContentText(upstream["content"]),
				},
				"finish_reason": finishReason,
			},
		},
	}

	if usage, ok := openAIUsage(upstream["usage"]); ok {
		result["usage"] = usage
	}

	return result, nil
}

func transformAnthropicSSEToOpenAIResponse(body io.Reader, requestedModel string) (map[string]any, error) {
	result := map[string]any{
		"id":      "chatcmpl-" + randomHex(12),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   requestedModel,
	}
	contentParts := make([]string, 0)
	toolCallsByIndex := make(map[int]map[string]any)
	finishReason := "stop"
	var usage map[string]any
	seenToolUse := false

	processFrame := func(dataLines []string) {
		if len(dataLines) == 0 {
			return
		}
		data := strings.Join(dataLines, "\n")
		if strings.TrimSpace(data) == "[DONE]" {
			return
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			return
		}
		if message, ok := payload["message"].(map[string]any); ok {
			if id := stringValue(message["id"]); id != "" {
				result["id"] = "chatcmpl-" + strings.TrimPrefix(id, "chatcmpl-")
			}
			if model := stringValue(message["model"]); model != "" {
				result["model"] = model
			}
		}
		switch stringValue(payload["type"]) {
		case "content_block_start":
			if block, ok := payload["content_block"].(map[string]any); ok && stringValue(block["type"]) == "text" {
				if text := stringValue(block["text"]); text != "" {
					contentParts = append(contentParts, text)
				}
			} else if block, ok := payload["content_block"].(map[string]any); ok && stringValue(block["type"]) == "tool_use" {
				seenToolUse = true
				finishReason = "tool_calls"
				index := intValue(payload["index"])
				toolCall := map[string]any{
					"id":   stringValue(block["id"]),
					"type": "function",
					"function": map[string]any{
						"name":      stringValue(block["name"]),
						"arguments": "",
					},
				}
				if input, ok := block["input"].(map[string]any); ok && len(input) > 0 {
					toolCall["function"].(map[string]any)["arguments"] = mustJSON(input)
				}
				toolCallsByIndex[index] = toolCall
			}
		case "content_block_delta":
			if delta, ok := payload["delta"].(map[string]any); ok {
				if text := stringValue(delta["text"]); text != "" {
					contentParts = append(contentParts, text)
				} else if partialJSON := stringValue(delta["partial_json"]); partialJSON != "" {
					seenToolUse = true
					finishReason = "tool_calls"
					index := intValue(payload["index"])
					toolCall := toolCallsByIndex[index]
					if toolCall == nil {
						toolCall = map[string]any{
							"id":   "call_" + randomHex(8),
							"type": "function",
							"function": map[string]any{
								"name":      "unknown_tool",
								"arguments": "",
							},
						}
						toolCallsByIndex[index] = toolCall
					}
					function := toolCall["function"].(map[string]any)
					function["arguments"] = stringValue(function["arguments"]) + partialJSON
				}
			}
		case "message_delta":
			if delta, ok := payload["delta"].(map[string]any); ok {
				if stopReason := mapStopReason(stringValue(delta["stop_reason"])); stopReason != "" {
					finishReason = stopReason
				}
			}
			if finishReason == "stop" && seenToolUse {
				finishReason = "tool_calls"
			}
			if mappedUsage, ok := openAIUsage(payload["usage"]); ok {
				usage = mappedUsage
			}
		}
	}

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var dataLines []string
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			processFrame(dataLines)
			dataLines = nil
			continue
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			dataLines = append(dataLines, strings.TrimPrefix(value, " "))
		}
	}
	if len(dataLines) > 0 {
		processFrame(dataLines)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	message := map[string]any{
		"role":    "assistant",
		"content": strings.Join(contentParts, ""),
	}
	if len(toolCallsByIndex) > 0 {
		message["tool_calls"] = orderedToolCalls(toolCallsByIndex)
	}
	result["choices"] = []map[string]any{
		{
			"index":         0,
			"message":       message,
			"finish_reason": finishReason,
		},
	}
	if usage != nil {
		result["usage"] = usage
	}
	return result, nil
}

func aggregateAnthropicSSE(body io.Reader, requestedModel string) (map[string]any, error) {
	type blockState struct {
		block   map[string]any
		toolRaw string
	}

	result := map[string]any{
		"id":            "msg_" + randomHex(12),
		"type":          "message",
		"role":          "assistant",
		"model":         requestedModel,
		"stop_reason":   nil,
		"stop_sequence": nil,
	}
	usage := map[string]any{"input_tokens": 0, "output_tokens": 0}
	blocks := make(map[int]*blockState)
	seenMessageStart := false
	seenMessageStop := false
	seenMessageDelta := false

	mergeUsage := func(value any) {
		upstreamUsage, ok := value.(map[string]any)
		if !ok {
			return
		}
		for key, item := range upstreamUsage {
			usage[key] = item
		}
	}
	processFrame := func(dataLines []string) error {
		if len(dataLines) == 0 {
			return nil
		}
		data := strings.Join(dataLines, "\n")
		if strings.TrimSpace(data) == "[DONE]" {
			return nil
		}
		var payload map[string]any
		decoder := json.NewDecoder(strings.NewReader(data))
		decoder.UseNumber()
		if err := decoder.Decode(&payload); err != nil {
			return fmt.Errorf("invalid SSE JSON: %w", err)
		}
		var trailing any
		if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
			return errors.New("invalid SSE JSON: trailing data")
		}
		switch stringValue(payload["type"]) {
		case "message_start":
			message, ok := payload["message"].(map[string]any)
			if !ok {
				return errors.New("invalid message_start: message must be an object")
			}
			seenMessageStart = true
			for key, value := range message {
				switch key {
				case "content", "role", "type", "usage":
					continue
				default:
					result[key] = value
				}
			}
			if id := stringValue(message["id"]); id != "" {
				result["id"] = id
			}
			if model := stringValue(message["model"]); model != "" {
				result["model"] = model
			}
			mergeUsage(message["usage"])
		case "content_block_start":
			index, indexOK := anthropicBlockIndex(payload["index"])
			block, blockOK := payload["content_block"].(map[string]any)
			if !indexOK || !blockOK || stringValue(block["type"]) == "" {
				return errors.New("invalid content_block_start")
			}
			copyBlock := make(map[string]any, len(block))
			for key, value := range block {
				copyBlock[key] = value
			}
			state := &blockState{block: copyBlock}
			if stringValue(copyBlock["type"]) == "tool_use" {
				if input, ok := copyBlock["input"].(map[string]any); ok && len(input) == 0 {
					copyBlock["input"] = map[string]any{}
				}
			}
			blocks[index] = state
		case "content_block_delta":
			index, indexOK := anthropicBlockIndex(payload["index"])
			if !indexOK {
				return errors.New("invalid content_block_delta index")
			}
			state := blocks[index]
			if state == nil {
				return errors.New("content_block_delta received before content_block_start")
			}
			delta, ok := payload["delta"].(map[string]any)
			if !ok {
				return errors.New("invalid content_block_delta")
			}
			if text, exists := delta["text"]; exists {
				state.block["type"] = "text"
				state.block["text"] = stringValue(state.block["text"]) + stringValue(text)
			}
			if partial, exists := delta["partial_json"]; exists {
				state.toolRaw += stringValue(partial)
			}
			if thinking, exists := delta["thinking"]; exists {
				state.block["thinking"] = stringValue(state.block["thinking"]) + stringValue(thinking)
			}
			if signature, exists := delta["signature"]; exists {
				state.block["signature"] = stringValue(state.block["signature"]) + stringValue(signature)
			}
		case "message_delta":
			seenMessageDelta = true
			if delta, ok := payload["delta"].(map[string]any); ok {
				if stopReason, exists := delta["stop_reason"]; exists {
					result["stop_reason"] = stopReason
				}
				if stopSequence, exists := delta["stop_sequence"]; exists {
					result["stop_sequence"] = stopSequence
				}
			}
			mergeUsage(payload["usage"])
		case "message_stop":
			seenMessageStop = true
		case "error":
			if upstreamError, ok := payload["error"].(map[string]any); ok {
				return fmt.Errorf("upstream %s: %s", stringValue(upstreamError["type"]), stringValue(upstreamError["message"]))
			}
			return errors.New("upstream Anthropic stream error")
		}
		return nil
	}

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var dataLines []string
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			if err := processFrame(dataLines); err != nil {
				return nil, err
			}
			dataLines = nil
			continue
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			dataLines = append(dataLines, strings.TrimPrefix(value, " "))
		}
	}
	if len(dataLines) > 0 {
		if err := processFrame(dataLines); err != nil {
			return nil, err
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !seenMessageStart {
		return nil, errors.New("upstream Anthropic stream ended without message_start")
	}
	eofWithoutStop := !seenMessageStop
	if !seenMessageStop {
		if len(blocks) == 0 {
			return nil, errors.New("upstream Anthropic stream ended before content or message_stop")
		}
	}

	indices := make([]int, 0, len(blocks))
	for index := range blocks {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	content := make([]map[string]any, 0, len(indices))
	seenToolUse := false
	for _, index := range indices {
		state := blocks[index]
		if stringValue(state.block["type"]) == "tool_use" {
			seenToolUse = true
			initial, initialOK := state.block["input"].(map[string]any)
			if !initialOK || initial == nil {
				initial = map[string]any{}
				if invalid, exists := state.block["input"]; exists && invalid != nil {
					initial["_raw"] = stringValue(invalid)
				}
			}
			if state.toolRaw != "" {
				var input map[string]any
				if !decodeSingleJSONObject(state.toolRaw, &input) {
					if eofWithoutStop {
						return nil, errors.New("upstream Anthropic tool input ended before valid JSON")
					}
					initial = map[string]any{"_raw": state.toolRaw}
				} else {
					for key, value := range input {
						initial[key] = value
					}
				}
			}
			state.block["input"] = initial
		}
		content = append(content, state.block)
	}
	if eofWithoutStop && !seenMessageDelta {
		if seenToolUse {
			result["stop_reason"] = "tool_use"
		} else {
			result["stop_reason"] = "end_turn"
		}
	}
	result["content"] = content
	result["usage"] = usage
	return result, nil
}

func (s *server) streamAnthropicToResponses(w http.ResponseWriter, body io.Reader, model string) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	responseID := "resp_" + randomHex(12)
	messageItemID := "msg_" + randomHex(12)
	outputTextIndex := 0
	pendingFinishReason := "stop"
	finished := false
	toolNameByIndex := make(map[int]string)
	toolCallIDByIndex := make(map[int]string)
	toolItemIDByIndex := make(map[int]string)
	toolArgsByIndex := make(map[int]string)

	writeResponsesSSE(w, flusher, map[string]any{
		"type": "response.created",
		"response": map[string]any{
			"id":     responseID,
			"object": "response",
			"model":  model,
		},
	})

	processFrame := func(event string, dataLines []string) {
		if finished || len(dataLines) == 0 {
			return
		}
		data := strings.Join(dataLines, "\n")
		if strings.TrimSpace(data) == "[DONE]" {
			writeResponsesCompleted(w, flusher, responseID, model, nil)
			finished = true
			return
		}

		var payload map[string]any
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			return
		}

		eventType := stringValue(payload["type"])
		if eventType == "" {
			eventType = event
		}

		switch eventType {
		case "content_block_start":
			block, _ := payload["content_block"].(map[string]any)
			switch stringValue(block["type"]) {
			case "text":
				if text := stringValue(block["text"]); text != "" {
					writeResponsesSSE(w, flusher, map[string]any{
						"type":          "response.output_text.delta",
						"item_id":       messageItemID,
						"response_id":   responseID,
						"output_index":  outputTextIndex,
						"content_index": 0,
						"delta":         text,
					})
				}
			case "tool_use":
				index := intValue(payload["index"])
				callID := stringValue(block["id"])
				if callID == "" {
					callID = "call_" + randomHex(8)
				}
				itemID := "fc_" + callID
				name := stringValue(block["name"])
				toolNameByIndex[index] = name
				toolCallIDByIndex[index] = callID
				toolItemIDByIndex[index] = itemID
				writeResponsesSSE(w, flusher, map[string]any{
					"type":         "response.output_item.added",
					"response_id":  responseID,
					"output_index": index,
					"item": map[string]any{
						"type":      "function_call",
						"id":        itemID,
						"call_id":   callID,
						"name":      name,
						"arguments": "",
						"status":    "in_progress",
					},
				})
				if input, ok := block["input"].(map[string]any); ok && len(input) > 0 {
					arguments := mustJSON(input)
					toolArgsByIndex[index] += arguments
					writeResponsesSSE(w, flusher, map[string]any{
						"type":         "response.function_call_arguments.delta",
						"item_id":      itemID,
						"response_id":  responseID,
						"output_index": index,
						"delta":        arguments,
					})
				}
			}
		case "content_block_delta":
			if delta, ok := payload["delta"].(map[string]any); ok {
				if text := stringValue(delta["text"]); text != "" {
					writeResponsesSSE(w, flusher, map[string]any{
						"type":          "response.output_text.delta",
						"item_id":       messageItemID,
						"response_id":   responseID,
						"output_index":  outputTextIndex,
						"content_index": 0,
						"delta":         text,
					})
				} else if partialJSON := stringValue(delta["partial_json"]); partialJSON != "" {
					index := intValue(payload["index"])
					itemID := toolItemIDByIndex[index]
					if itemID == "" {
						itemID = "fc_" + randomHex(8)
						toolItemIDByIndex[index] = itemID
					}
					toolArgsByIndex[index] += partialJSON
					writeResponsesSSE(w, flusher, map[string]any{
						"type":         "response.function_call_arguments.delta",
						"item_id":      itemID,
						"response_id":  responseID,
						"output_index": index,
						"delta":        partialJSON,
					})
				}
			}
		case "content_block_stop":
			index := intValue(payload["index"])
			if callID := toolCallIDByIndex[index]; callID != "" {
				itemID := toolItemIDByIndex[index]
				if itemID == "" {
					itemID = "fc_" + callID
				}
				arguments := toolArgsByIndex[index]
				if strings.TrimSpace(arguments) == "" {
					arguments = "{}"
				}
				writeResponsesSSE(w, flusher, map[string]any{
					"type":         "response.function_call_arguments.done",
					"item_id":      itemID,
					"response_id":  responseID,
					"output_index": index,
					"arguments":    arguments,
				})
			}
		case "message_delta":
			if delta, ok := payload["delta"].(map[string]any); ok {
				if stopReason := mapStopReason(stringValue(delta["stop_reason"])); stopReason != "" {
					pendingFinishReason = stopReason
				}
			}
			if usage, ok := openAIUsage(payload["usage"]); ok {
				writeResponsesCompleted(w, flusher, responseID, model, usage)
				finished = true
			}
		case "message_stop":
			if !finished {
				writeResponsesCompleted(w, flusher, responseID, model, nil)
				finished = true
			}
		case "error":
			writeResponsesSSE(w, flusher, map[string]any{"type": "error", "error": payload})
			writeSSEData(w, flusher, "[DONE]")
			finished = true
		}
		_ = pendingFinishReason
	}

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var event string
	var dataLines []string
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			processFrame(event, dataLines)
			event = ""
			dataLines = nil
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if value, ok := strings.CutPrefix(line, "event:"); ok {
			event = strings.TrimSpace(value)
			continue
		}
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			dataLines = append(dataLines, strings.TrimPrefix(value, " "))
		}
	}
	if len(dataLines) > 0 {
		processFrame(event, dataLines)
	}
	if scanner.Err() != nil && !finished {
		writeResponsesSSE(w, flusher, map[string]any{
			"type": "error",
			"error": map[string]any{
				"message": "failed to read AgentRouter stream: " + scanner.Err().Error(),
				"type":    "upstream_error",
			},
		})
		writeSSEData(w, flusher, "[DONE]")
		return
	}
	if !finished {
		writeResponsesCompleted(w, flusher, responseID, model, nil)
	}
}

func writeResponsesCompleted(w io.Writer, flusher http.Flusher, responseID string, model string, usage map[string]any) {
	response := map[string]any{
		"id":     responseID,
		"object": "response",
		"model":  model,
		"status": "completed",
	}
	if usage != nil {
		response["usage"] = map[string]any{
			"input_tokens":  intValue(usage["prompt_tokens"]),
			"output_tokens": intValue(usage["completion_tokens"]),
			"total_tokens":  intValue(usage["total_tokens"]),
		}
	}
	writeResponsesSSE(w, flusher, map[string]any{
		"type":        "response.completed",
		"response_id": responseID,
		"response":    response,
	})
	writeSSEData(w, flusher, "[DONE]")
}

func writeResponsesSSE(w io.Writer, flusher http.Flusher, payload map[string]any) {
	writeSSEData(w, flusher, mustJSON(payload))
}

func chatResponseToResponses(chatResponse map[string]any, requestedModel string) map[string]any {
	responseID := "resp_" + randomHex(12)
	model := requestedModel
	if upstreamModel := stringValue(chatResponse["model"]); upstreamModel != "" {
		model = upstreamModel
	}
	output := make([]map[string]any, 0, 1)
	if choices, ok := chatResponse["choices"].([]map[string]any); ok && len(choices) > 0 {
		if message, ok := choices[0]["message"].(map[string]any); ok {
			if content := stringValue(message["content"]); content != "" {
				output = append(output, map[string]any{
					"type":    "message",
					"id":      "msg_" + randomHex(12),
					"role":    "assistant",
					"status":  "completed",
					"content": []map[string]any{{"type": "output_text", "text": content}},
				})
			}
		}
	}
	result := map[string]any{
		"id":      responseID,
		"object":  "response",
		"created": time.Now().Unix(),
		"model":   model,
		"status":  "completed",
		"output":  output,
	}
	if usage, ok := chatResponse["usage"].(map[string]any); ok {
		result["usage"] = map[string]any{
			"input_tokens":  intValue(usage["prompt_tokens"]),
			"output_tokens": intValue(usage["completion_tokens"]),
			"total_tokens":  intValue(usage["total_tokens"]),
		}
	}
	return result
}

func responsesToChatRequest(rawRequest []byte) (openAIChatRequest, error) {
	var req responsesRequest
	decoder := json.NewDecoder(bytes.NewReader(rawRequest))
	decoder.UseNumber()
	if err := decoder.Decode(&req); err != nil {
		return openAIChatRequest{}, errors.New("invalid JSON body: " + err.Error())
	}
	if strings.TrimSpace(req.Model) == "" {
		return openAIChatRequest{}, errors.New("model is required")
	}
	messages := make([]openAIMessage, 0)
	if strings.TrimSpace(req.Instructions) != "" {
		messages = append(messages, openAIMessage{Role: "system", Content: req.Instructions})
	}
	messages = append(messages, responsesInputToMessages(req.Input)...)
	if len(messages) == 0 {
		return openAIChatRequest{}, errors.New("input must contain at least one item")
	}
	maxTokens := req.MaxOutputTokens
	if maxTokens == nil {
		maxTokens = req.MaxTokens
	}
	if maxTokens == nil {
		maxTokens = req.MaxCompletionTokens
	}
	return openAIChatRequest{
		Model:       req.Model,
		Messages:    messages,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		MaxTokens:   maxTokens,
		Stream:      req.Stream,
		Stop:        req.Stop,
		Tools:       responsesToolsToOpenAITools(req.Tools),
		ToolChoice:  req.ToolChoice,
	}, nil
}

func responsesInputToMessages(input any) []openAIMessage {
	messages := make([]openAIMessage, 0)
	switch value := input.(type) {
	case string:
		if strings.TrimSpace(value) != "" {
			messages = append(messages, openAIMessage{Role: "user", Content: value})
		}
	case []any:
		for _, item := range value {
			messages = append(messages, responsesInputItemToMessages(item)...)
		}
	case map[string]any:
		messages = append(messages, responsesInputItemToMessages(value)...)
	}
	return messages
}

func responsesInputItemToMessages(item any) []openAIMessage {
	m, ok := item.(map[string]any)
	if !ok {
		return []openAIMessage{{Role: "user", Content: fmt.Sprint(item)}}
	}
	switch stringValue(m["type"]) {
	case "message", "":
		role := stringValue(m["role"])
		if role == "" {
			role = "user"
		}
		return []openAIMessage{{Role: role, Content: responsesContentToOpenAIContent(m["content"])}}
	case "function_call":
		return []openAIMessage{{
			Role: "assistant",
			ToolCalls: []any{map[string]any{
				"id":   stringValue(m["call_id"]),
				"type": "function",
				"function": map[string]any{
					"name":      stringValue(m["name"]),
					"arguments": stringValue(m["arguments"]),
				},
			}},
		}}
	case "function_call_output":
		return []openAIMessage{{Role: "tool", ToolCallID: stringValue(m["call_id"]), Content: stringValue(m["output"])}}
	case "reasoning":
		return nil
	default:
		raw, _ := json.Marshal(m)
		return []openAIMessage{{Role: "user", Content: string(raw)}}
	}
}

func responsesContentToOpenAIContent(content any) any {
	parts, ok := content.([]any)
	if !ok {
		return content
	}
	openAIParts := make([]map[string]any, 0, len(parts))
	plainText := make([]string, 0)
	for _, part := range parts {
		m, ok := part.(map[string]any)
		if !ok {
			plainText = append(plainText, fmt.Sprint(part))
			continue
		}
		switch stringValue(m["type"]) {
		case "input_text", "output_text", "summary_text":
			text := stringValue(m["text"])
			plainText = append(plainText, text)
			openAIParts = append(openAIParts, map[string]any{"type": "text", "text": text})
		case "input_image":
			openAIParts = append(openAIParts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": stringValue(m["image_url"])}})
		}
	}
	if len(openAIParts) == 0 {
		return strings.Join(plainText, "")
	}
	if len(openAIParts) == len(plainText) {
		return strings.Join(plainText, "")
	}
	return openAIParts
}

func contentToAnthropicBlocks(content any) []map[string]any {
	switch value := content.(type) {
	case nil:
		return nil
	case string:
		return []map[string]any{textBlock(value)}
	case []any:
		blocks := make([]map[string]any, 0, len(value))
		for _, part := range value {
			blocks = append(blocks, contentPartToAnthropicBlocks(part)...)
		}
		return blocks
	case map[string]any:
		return contentPartToAnthropicBlocks(value)
	default:
		return []map[string]any{textBlock(fmt.Sprint(value))}
	}
}

func contentPartToAnthropicBlocks(part any) []map[string]any {
	m, ok := part.(map[string]any)
	if !ok {
		return []map[string]any{textBlock(fmt.Sprint(part))}
	}

	switch stringValue(m["type"]) {
	case "text", "input_text":
		return []map[string]any{textBlock(stringValue(m["text"]))}
	case "image_url":
		if imageURL, ok := m["image_url"].(map[string]any); ok {
			return imageURLToAnthropicBlocks(stringValue(imageURL["url"]))
		}
	case "input_image":
		if imageURL := stringValue(m["image_url"]); imageURL != "" {
			return imageURLToAnthropicBlocks(imageURL)
		}
	}

	raw, err := json.Marshal(m)
	if err != nil {
		return []map[string]any{textBlock(fmt.Sprint(m))}
	}
	return []map[string]any{textBlock(string(raw))}
}

func openAIToolsToAnthropicTools(tools []openAITool) []map[string]any {
	result := make([]map[string]any, 0, len(tools))
	for _, tool := range tools {
		if strings.ToLower(strings.TrimSpace(tool.Type)) != "function" && strings.TrimSpace(tool.Type) != "" {
			continue
		}
		name := strings.TrimSpace(tool.Function.Name)
		if name == "" {
			continue
		}
		inputSchema := tool.Function.Parameters
		if inputSchema == nil {
			inputSchema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		anthropicTool := map[string]any{
			"name":         name,
			"description":  tool.Function.Description,
			"input_schema": inputSchema,
		}
		result = append(result, anthropicTool)
	}
	return result
}

func responsesToolsToOpenAITools(tools []any) []openAITool {
	result := make([]openAITool, 0, len(tools))
	for _, item := range tools {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		toolType := stringValue(m["type"])
		if toolType != "function" && toolType != "" {
			continue
		}
		name := stringValue(m["name"])
		if name == "" {
			if function, ok := m["function"].(map[string]any); ok {
				name = stringValue(function["name"])
			}
		}
		if name == "" {
			continue
		}
		parameters := m["parameters"]
		if parameters == nil {
			parameters = m["input_schema"]
		}
		result = append(result, openAITool{
			Type: "function",
			Function: openAIFunction{
				Name:        name,
				Description: stringValue(m["description"]),
				Parameters:  parameters,
			},
		})
	}
	return result
}

func openAIToolCallsToAnthropicBlocks(toolCalls []any) []map[string]any {
	blocks := make([]map[string]any, 0, len(toolCalls))
	for _, item := range toolCalls {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		function, ok := m["function"].(map[string]any)
		if !ok {
			continue
		}
		name := stringValue(function["name"])
		if name == "" {
			continue
		}
		input := map[string]any{}
		arguments := stringValue(function["arguments"])
		if strings.TrimSpace(arguments) != "" {
			var parsed any
			decoder := json.NewDecoder(strings.NewReader(arguments))
			decoder.UseNumber()
			if err := decoder.Decode(&parsed); err == nil {
				if parsedMap, ok := parsed.(map[string]any); ok {
					input = parsedMap
				}
			}
		}
		toolID := stringValue(m["id"])
		if toolID == "" {
			toolID = "call_" + randomHex(8)
		}
		blocks = append(blocks, map[string]any{
			"type":  "tool_use",
			"id":    toolID,
			"name":  name,
			"input": input,
		})
	}
	return blocks
}

func openAIToolChoiceToAnthropic(choice any) any {
	switch value := choice.(type) {
	case nil:
		return nil
	case string:
		switch value {
		case "auto", "any", "none", "required":
			if value == "none" {
				return map[string]any{"type": "none"}
			}
			if value == "required" {
				return map[string]any{"type": "any"}
			}
			return map[string]any{"type": value}
		default:
			return nil
		}
	case map[string]any:
		if function, ok := value["function"].(map[string]any); ok {
			if name := stringValue(function["name"]); name != "" {
				return map[string]any{"type": "tool", "name": name}
			}
		}
		if name := stringValue(value["name"]); name != "" {
			return map[string]any{"type": "tool", "name": name}
		}
	}
	return nil
}

func toolResultBlock(toolUseID string, content string) map[string]any {
	return map[string]any{
		"type":        "tool_result",
		"tool_use_id": toolUseID,
		"content":     content,
	}
}

func orderedToolCalls(toolCallsByIndex map[int]map[string]any) []map[string]any {
	indices := make([]int, 0, len(toolCallsByIndex))
	for index := range toolCallsByIndex {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	result := make([]map[string]any, 0, len(indices))
	for _, index := range indices {
		result = append(result, toolCallsByIndex[index])
	}
	return result
}

func imageURLToAnthropicBlocks(imageURL string) []map[string]any {
	mediaType, data, ok := parseDataURL(imageURL)
	if !ok {
		return []map[string]any{textBlock("[image_url: " + imageURL + "]")}
	}

	return []map[string]any{
		{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": mediaType,
				"data":       data,
			},
		},
	}
}

func parseDataURL(value string) (string, string, bool) {
	if !strings.HasPrefix(value, "data:") {
		return "", "", false
	}
	meta, data, found := strings.Cut(strings.TrimPrefix(value, "data:"), ",")
	if !found || !strings.Contains(meta, ";base64") {
		return "", "", false
	}
	mediaType, _, err := mime.ParseMediaType(strings.Replace(meta, ";base64", "", 1))
	if err != nil || mediaType == "" {
		mediaType = "application/octet-stream"
	}
	return mediaType, data, true
}

func appendOrMergeMessage(messages []anthropicMessage, role string, blocks []map[string]any) []anthropicMessage {
	if len(messages) > 0 && messages[len(messages)-1].Role == role {
		messages[len(messages)-1].Content = append(messages[len(messages)-1].Content, blocks...)
		return messages
	}
	return append(messages, anthropicMessage{Role: role, Content: blocks})
}

func blocksToText(blocks []map[string]any) string {
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if text := stringValue(block["text"]); text != "" {
			parts = append(parts, text)
			continue
		}
		raw, _ := json.Marshal(block)
		parts = append(parts, string(raw))
	}
	return strings.Join(parts, "\n")
}

func hasBillingHeader(blocks []map[string]any) bool {
	return strings.Contains(strings.ToLower(blocksToText(blocks)), "x-anthropic-billing-header:")
}

func anthropicContentText(content any) string {
	switch value := content.(type) {
	case string:
		return value
	case []any:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			if block, ok := item.(map[string]any); ok {
				if text := stringValue(block["text"]); text != "" {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "")
	case []map[string]any:
		return blocksToText(value)
	default:
		return ""
	}
}

func textBlock(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func normalizeStop(stop any) []string {
	switch value := stop.(type) {
	case nil:
		return nil
	case string:
		if value == "" {
			return nil
		}
		return []string{value}
	case []any:
		items := make([]string, 0, len(value))
		for _, item := range value {
			if text := stringValue(item); text != "" {
				items = append(items, text)
			}
		}
		return items
	case []string:
		return value
	default:
		return nil
	}
}

func openAIUsage(value any) (map[string]any, bool) {
	usage, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	promptTokens := intValue(usage["input_tokens"])
	if promptTokens == 0 {
		promptTokens = intValue(usage["prompt_tokens"])
	}
	completionTokens := intValue(usage["output_tokens"])
	if completionTokens == 0 {
		completionTokens = intValue(usage["completion_tokens"])
	}
	return map[string]any{
		"prompt_tokens":     promptTokens,
		"completion_tokens": completionTokens,
		"total_tokens":      promptTokens + completionTokens,
	}, true
}

func mapStopReason(reason string) string {
	switch reason {
	case "", "null":
		return ""
	case "end_turn", "stop_sequence", "stop":
		return "stop"
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	default:
		return reason
	}
}

func writeOpenAIStreamChunk(w io.Writer, flusher http.Flusher, id string, created int64, model string, delta map[string]any, finishReason any) {
	chunk := map[string]any{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []map[string]any{
			{
				"index":         0,
				"delta":         delta,
				"finish_reason": finishReason,
			},
		},
	}
	writeSSEData(w, flusher, mustJSON(chunk))
}

func writeOpenAIUsageStreamChunk(w io.Writer, flusher http.Flusher, id string, created int64, model string, usage map[string]any) {
	chunk := map[string]any{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": created,
		"model":   model,
		"choices": []map[string]any{},
		"usage":   usage,
	}
	writeSSEData(w, flusher, mustJSON(chunk))
}

func writeSSEData(w io.Writer, flusher http.Flusher, data string) {
	fmt.Fprintf(w, "data: %s\n\n", data)
	if flusher != nil {
		flusher.Flush()
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeOpenAIError(w http.ResponseWriter, status int, message string, errorType string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    errorType,
			"code":    status,
		},
	})
}

func proxyRawJSON(w http.ResponseWriter, body io.Reader, contentType string) {
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/json"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, body)
}

func proxyRawStream(w http.ResponseWriter, body io.Reader, contentType string) {
	if strings.TrimSpace(contentType) == "" {
		contentType = "text/event-stream; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	buffer := make([]byte, 32*1024)
	for {
		n, err := body.Read(buffer)
		if n > 0 {
			_, _ = w.Write(buffer[:n])
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func normalizeOpenAIUpstreamPayload(rawRequest []byte, cfg config) ([]byte, error) {
	var body map[string]any
	decoder := json.NewDecoder(bytes.NewReader(rawRequest))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		return nil, errors.New("invalid JSON body: " + err.Error())
	}
	model := stringValue(body["model"])
	if cfg.ModelPrefix != "" && strings.HasPrefix(model, cfg.ModelPrefix) {
		body["model"] = strings.TrimPrefix(model, cfg.ModelPrefix)
	}
	return json.Marshal(body)
}

func upstreamOpenAIChatURL(cfg config) (string, error) {
	return upstreamURL(cfg, cfg.OpenAIChatPath, "/v1/chat/completions")
}

func upstreamMessagesURL(cfg config) (string, error) {
	return upstreamURL(cfg, cfg.AgentRouterPath, "/v1/messages?beta=true")
}

func upstreamURL(cfg config, configuredPath string, fallbackPath string) (string, error) {
	base, err := url.Parse(strings.TrimRight(cfg.AgentRouterBaseURL, "/"))
	if err != nil {
		return "", err
	}
	path := configuredPath
	if path == "" {
		path = fallbackPath
	}
	pathURL, err := url.Parse(path)
	if err != nil {
		return "", err
	}
	if pathURL.IsAbs() {
		return pathURL.String(), nil
	}

	upstreamPath := pathURL.Path
	if upstreamPath == "" {
		upstreamPath = fallbackPath
	}
	if strings.HasSuffix(base.Path, "/v1") && strings.HasPrefix(pathURL.Path, "/v1/") {
		upstreamPath = strings.TrimPrefix(upstreamPath, "/v1")
	}
	if !strings.HasPrefix(upstreamPath, "/") {
		upstreamPath = "/" + upstreamPath
	}
	base.Path = strings.TrimRight(base.Path, "/") + upstreamPath
	base.RawQuery = pathURL.RawQuery
	base.Fragment = ""
	return base.String(), nil
}

func normalizeUpstreamMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "anthropic", "messages", "claude":
		return "anthropic"
	default:
		return "openai"
	}
}

func bearerToken(header string) string {
	if header == "" {
		return ""
	}
	parts := strings.Fields(header)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return parts[1]
	}
	return ""
}

func isLocalClientAPIKey(apiKey string) bool {
	switch strings.ToLower(strings.TrimSpace(apiKey)) {
	case "", "sk-local", "local-placeholder-key", "dummy", "local", "placeholder":
		return true
	default:
		return false
	}
}

func optionalIntString(value *int) string {
	if value == nil {
		return ""
	}
	return strconv.Itoa(*value)
}
func stringValue(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

func intValue(value any) int {
	switch v := value.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	default:
		return 0
	}
}

func mustJSON(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func randomHex(bytesLen int) string {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b)
}

func randomUUIDLike() string {
	hexText := randomHex(16)
	if len(hexText) != 32 {
		return hexText
	}
	return hexText[0:8] + "-" + hexText[8:12] + "-" + hexText[12:16] + "-" + hexText[16:20] + "-" + hexText[20:32]
}

func loadDotEnv(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		value = strings.Trim(value, `"'`)
		_ = os.Setenv(key, value)
	}
	return nil
}

func env(key string, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func envBool(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func envCSV(key string, fallback []string) []string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	items := strings.Split(value, ",")
	result := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item != "" {
			result = append(result, item)
		}
	}
	if len(result) == 0 {
		return fallback
	}
	return result
}
