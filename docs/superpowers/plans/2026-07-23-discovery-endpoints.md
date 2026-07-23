# Discovery Endpoints Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make `GET /` and `GET /v1` return HTTP 200 discovery metadata for OpenAI-compatible connection tests.

**Architecture:** Add a single handler following the existing `server.handleXxx` pattern and register `/v1` explicitly. Keep `/` as the `http.ServeMux` catch-all, but enforce exact-path matching before returning metadata so unknown paths remain 404.

**Tech Stack:** Go 1.22 standard library, `net/http`, `httptest`, PowerShell 7, Windows executable.

## Global Constraints

- `GET /` and `GET /v1` return the exact discovery metadata from the approved design.
- Non-GET methods on `/` and `/v1` return HTTP 405 using `writeOpenAIError`.
- Unknown paths continue returning HTTP 404.
- Discovery remains unauthenticated.
- Do not change authentication, request translation, SSE, or upstream behavior.
- Do not add dependencies or split the single-file architecture.

---

### Task 1: Add Discovery Route Behavior

**Files:**
- Modify: `main_test.go`
- Modify: `main.go:173-221`
- Modify: `README.md`
- Modify: `.env.example`

**Interfaces:**
- Consumes: Existing `server.routes()`, `writeJSON`, `writeOpenAIError`, and `handleNotFound` functions.
- Produces: `func (s *server) handleDiscovery(w http.ResponseWriter, r *http.Request)`.

- [ ] **Step 1: Write failing route tests**

Add table-driven tests covering `GET /` and `GET /v1`. Decode JSON and assert status 200, `ok == true`, `object == "agentrouter_openai_proxy"`, `api_version == "v1"`, and endpoint values. Add tests asserting `POST /` and `POST /v1` return 405, and `GET /unknown` returns 404.

- [ ] **Step 2: Verify red state**

Run: `go test ./... -run 'TestDiscoveryEndpointAliases|TestDiscoveryEndpointRejectsInvalidMethod|TestUnknownEndpointStillReturnsNotFound' -count=1`

Expected: Discovery alias tests fail with HTTP 404 before implementation.

- [ ] **Step 3: Implement the exact-path discovery handler**

Register `/v1` with `s.handleDiscovery` and replace the root registration with the same handler. Implement:

```go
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
```

- [ ] **Step 4: Update endpoint documentation**

Add `GET /` and `GET /v1` as discovery metadata endpoints to README's endpoint list and `.env.example` comments. Explain that these routes support clients that test the configured base URL directly.

- [ ] **Step 5: Format and verify automated behavior**

Run: `gofmt -w main.go main_test.go`

Run: `go test ./... -count=1`

Expected: PASS with `ok agentrouter-openai-proxy`.

### Task 2: Rebuild and Verify Runtime

**Files:**
- Rebuild: `agentrouter-openai-proxy.exe` (ignored build artifact)

**Interfaces:**
- Consumes: Updated source and local `.env`.
- Produces: A healthy local proxy supporting base URL discovery.

- [ ] **Step 1: Stop the current proxy and rebuild**

Stop only `agentrouter-openai-proxy` processes and run:

```powershell
go build -trimpath -ldflags="-s -w" -o agentrouter-openai-proxy.exe .
```

- [ ] **Step 2: Start and poll health**

Start the binary with the repository as working directory. Poll `http://127.0.0.1:7676/healthz` until `ok` is true.

- [ ] **Step 3: Verify discovery and regression routes**

Assert:

- `GET /` returns 200 and `object: agentrouter_openai_proxy`.
- `GET /v1` returns 200 and the exact endpoint metadata.
- `POST /v1` returns 405.
- `GET /unknown` returns 404.
- `GET /v1/models` returns the current five-model catalog.
- A short `POST /v1/chat/completions` request using `glm-5.2` returns HTTP 200 with non-empty content.

- [ ] **Step 4: Final checks**

Run `go test ./... -count=1`, `git diff --check`, and `git status --short`. Confirm health and report the running PID. Do not commit unless explicitly requested.
