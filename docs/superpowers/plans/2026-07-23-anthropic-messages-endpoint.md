# Anthropic Messages Endpoint Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add native Anthropic Messages compatibility at `/messages` and `/v1/messages` while preserving all existing OpenAI routes.

**Architecture:** Parse Anthropic requests as generic JSON maps to preserve unknown fields, normalize only proxy-owned wire details, and call AgentRouter's existing Messages upstream with Claude Code-compatible headers. Stream native Anthropic SSE byte-for-byte for streaming clients and aggregate the same SSE into an Anthropic Message object for non-streaming clients.

**Tech Stack:** Go 1.22 standard library, `net/http`, `httptest`, JSON, SSE, PowerShell 7.

## Global Constraints

- Support `POST /messages` and `POST /v1/messages`.
- Resolve the first usable token from `x-api-key`, bearer token, then server fallback.
- Preserve unknown Anthropic request fields.
- Force upstream `stream: true` while honoring the incoming stream mode downstream.
- Use Anthropic error envelopes for this route.
- Preserve existing OpenAI, discovery, model, authentication, translation, and SSE behavior.
- Add no dependencies and keep implementation in `main.go`.
- Never expose or log the real API token.

---

### Task 1: Anthropic Request Handler and Streaming Passthrough

**Files:**
- Modify: `main_test.go`
- Modify: `main.go`

**Interfaces:**
- Produces: `handleAnthropicMessages`, `normalizeAnthropicRequest`, `anthropicAPIKey`, `writeAnthropicError`, and `writeAnthropicUpstreamError`.
- Consumes: `upstreamMessagesURL`, `setUpstreamHeaders`, `proxyRawStream`, `isLocalClientAPIKey`, `bearerToken`, `hasBillingHeader`, and config fields.

- [ ] **Step 1: Add failing handler tests**

Add `httptest` cases proving both route aliases forward to `/v1/messages?beta=true`; `x-api-key`, bearer, and placeholder fallback resolve correctly; model prefix is stripped; unknown fields survive; upstream stream is forced true; default max tokens and billing marker are applied; streaming SSE is returned unchanged; invalid method/auth/body/model/messages use Anthropic errors; and upstream JSON errors are proxied without string escaping.

- [ ] **Step 2: Run focused tests for red state**

Run: `go test ./... -run 'TestAnthropicMessages' -count=1`

Expected: FAIL because both routes currently return 404.

- [ ] **Step 3: Register routes and implement orchestration**

Register `/messages` and `/v1/messages`. Read body with `MaxBytesReader`, decode with `UseNumber`, resolve auth, normalize request, call the existing Messages upstream, and choose raw SSE passthrough or aggregation based on the original `stream` value.

- [ ] **Step 4: Implement normalization and Anthropic errors**

Validate model/messages, strip model prefix, default max tokens, force upstream streaming, normalize system content into blocks only when billing injection is needed, and preserve all unrelated fields. Add Anthropic-local and upstream error writers.

- [ ] **Step 5: Verify focused tests pass**

Run: `gofmt -w main.go main_test.go`

Run: `go test ./... -run 'TestAnthropicMessages' -count=1`

Expected: PASS.

### Task 2: Non-Streaming Anthropic SSE Aggregation

**Files:**
- Modify: `main_test.go`
- Modify: `main.go`

**Interfaces:**
- Produces: `aggregateAnthropicSSE(body io.Reader, requestedModel string) (map[string]any, error)`.
- Consumes: Anthropic SSE frames from AgentRouter and utility functions `stringValue`, `intValue`, `randomHex`.

- [ ] **Step 1: Add failing aggregation tests**

Cover text deltas across blocks, initial text in `content_block_start`, message ID/model/usage, stop reason/sequence, ordered tool-use blocks with partial JSON, malformed tool JSON represented as `{"_raw": "..."}`, unknown initial block retention, `[DONE]`, and scanner errors where feasible.

- [ ] **Step 2: Verify aggregator tests fail**

Run: `go test ./... -run 'TestAggregateAnthropicSSE|TestAnthropicMessagesNonStreaming' -count=1`

Expected: FAIL because aggregation is not implemented.

- [ ] **Step 3: Implement frame parser and ordered block aggregation**

Use `bufio.Scanner` with the existing 4 MiB frame limit. Parse blank-line-delimited SSE frames, update message metadata and usage, maintain content blocks by numeric index, concatenate text/partial JSON, decode tool input into an object, and emit a complete Anthropic Message map.

- [ ] **Step 4: Verify aggregation and full suite**

Run: `gofmt -w main.go main_test.go`

Run: `go test ./... -count=1`

Expected: PASS.

### Task 3: Documentation and Runtime Verification

**Files:**
- Modify: `README.md`
- Modify: `.env.example`
- Rebuild: `agentrouter-openai-proxy.exe`

**Interfaces:**
- Consumes: Implemented Anthropic routes.
- Produces: Documented and running native Anthropic-compatible proxy.

- [ ] **Step 1: Document endpoint and client configuration**

Add `/messages` and `/v1/messages` to endpoint lists. Document an Anthropic-compatible configuration using base URL `http://localhost:7676`, API key `local-placeholder-key`, and model `glm-5.2`; explain that clients append `/v1/messages` themselves.

- [ ] **Step 2: Run final source checks**

Run: `go test ./... -count=1`

Run: `git diff --check`

Expected: Both pass.

- [ ] **Step 3: Rebuild and restart local proxy**

Stop only `agentrouter-openai-proxy` processes, build with `go build -trimpath -ldflags="-s -w" -o agentrouter-openai-proxy.exe .`, start it from the repository, and poll `/healthz`.

- [ ] **Step 4: Live-test non-streaming and streaming Anthropic requests**

Send `glm-5.2` requests to `/v1/messages` using `x-api-key: local-placeholder-key`. Require HTTP 200, non-empty content for non-streaming, and native `message_start`, content delta, and `message_stop` SSE events for streaming.

- [ ] **Step 5: Regression-check OpenAI and discovery endpoints**

Require `GET /v1` 200, `/v1/models` the five-model catalog, and an OpenAI `glm-5.2` Chat Completions request HTTP 200. Report PID and exact verification evidence. Do not commit unless explicitly requested.
