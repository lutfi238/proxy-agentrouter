# Provider Model Catalog Update Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Synchronize the local proxy, public defaults, tests, and documentation with AgentRouter's five currently available models.

**Architecture:** Keep the existing environment-driven catalog and static fallback design. Update every authoritative catalog/default source while leaving request translation unchanged, then rebuild and restart the existing Windows binary for live verification.

**Tech Stack:** Go 1.22 standard library, PowerShell 7, Windows executable, HTTP/JSON/SSE.

## Global Constraints

- Advertise models in this order: `claude-opus-4-6`, `claude-opus-4-7`, `claude-opus-4-8`, `glm-5.2`, `gpt-5.5`.
- Set the recommended client default to `glm-5.2`.
- Keep `gpt-5.5` advertised but document its unreliable Anthropic Messages compatibility.
- Do not change request translation or SSE behavior.
- Do not add dependencies or refactor the single-file proxy architecture.
- Do not expose credentials from `.env`.

---

### Task 1: Synchronize Model Catalog and Documentation

**Files:**
- Modify: `main_test.go`
- Modify: `main.go:141-161`
- Modify: `.env.example`
- Modify: `.env`
- Modify: `README.md`

**Interfaces:**
- Consumes: `config.Models []string`, `OPENAI_MODEL`, and `AGENTROUTER_MODELS`.
- Produces: A consistent five-model catalog returned by `GET /models` and `GET /v1/models`.

- [ ] **Step 1: Add a failing default-catalog test**

Add a test that isolates relevant environment variables and verifies `loadConfig().Models` and the fallback listening address:

```go
func TestLoadConfigUsesCurrentProviderModels(t *testing.T) {
	for _, key := range []string{"AGENTROUTER_MODELS", "LISTEN_ADDR", "PORT"} {
		t.Setenv(key, "")
	}

	cfg := loadConfig()
	want := []string{"claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "glm-5.2", "gpt-5.5"}
	if !reflect.DeepEqual(cfg.Models, want) {
		t.Fatalf("models = %#v, want %#v", cfg.Models, want)
	}
}
```

Add `reflect` to the test imports.

- [ ] **Step 2: Run the focused test and verify red state**

Run: `go test ./... -run TestLoadConfigUsesCurrentProviderModels -count=1`

Expected: FAIL because `loadConfig()` still returns the old AgentRouter model list.

- [ ] **Step 3: Update the code fallback catalog**

Replace the `Models` fallback in `loadConfig()` with:

```go
Models: envCSV("AGENTROUTER_MODELS", []string{
	"claude-opus-4-6",
	"claude-opus-4-7",
	"claude-opus-4-8",
	"glm-5.2",
	"gpt-5.5",
}),
```

- [ ] **Step 4: Update environment defaults**

Set these exact values in both `.env.example` and `.env`, preserving all unrelated settings and secrets:

```env
OPENAI_MODEL=glm-5.2
AGENTROUTER_MODELS=claude-opus-4-6,claude-opus-4-7,claude-opus-4-8,glm-5.2,gpt-5.5
```

- [ ] **Step 5: Update README examples and compatibility guidance**

Use `glm-5.2` for the primary environment, curl, VS Code, and Zed examples. Replace the documented `AGENTROUTER_MODELS` value with the exact five-model list. Preserve the model-prefix explanation using `agentrouter/glm-5.2` and add this note near configuration guidance:

```markdown
`gpt-5.5` is included because AgentRouter advertises it, but live testing through the Anthropic Messages compatibility path has produced truncated output and provider-side `content-blocked` responses for benign prompts. Prefer `glm-5.2` until upstream compatibility stabilizes.
```

- [ ] **Step 6: Format and run automated tests**

Run: `gofmt -w main.go main_test.go`

Run: `go test ./... -count=1`

Expected: PASS with `ok agentrouter-openai-proxy`.

### Task 2: Rebuild, Restart, and Verify Runtime

**Files:**
- Rebuild: `agentrouter-openai-proxy.exe` (ignored build artifact)

**Interfaces:**
- Consumes: The updated `.env` and Go source.
- Produces: A healthy proxy on `http://127.0.0.1:7676` advertising the updated catalog.

- [ ] **Step 1: Stop the current proxy and rebuild**

Stop only processes named `agentrouter-openai-proxy`, then run:

```powershell
go build -trimpath -ldflags="-s -w" -o agentrouter-openai-proxy.exe .
```

Expected: Exit code 0 and a fresh executable.

- [ ] **Step 2: Start the rebuilt proxy and poll readiness**

Start `agentrouter-openai-proxy.exe` with the repository as its working directory. Poll `http://127.0.0.1:7676/healthz` until it returns:

```json
{"ok":true}
```

- [ ] **Step 3: Verify the advertised model catalog**

Request `http://127.0.0.1:7676/v1/models` and assert the IDs equal, in order:

```text
claude-opus-4-6
claude-opus-4-7
claude-opus-4-8
glm-5.2
gpt-5.5
```

- [ ] **Step 4: Smoke-test every advertised model**

For each model, send a non-streaming `POST /v1/chat/completions` request with `max_tokens: 128` and the prompt `Reply with exactly MODEL_OK and nothing else.` Record status, elapsed time, answer, and upstream error. Retry once using streaming only when a 200 response has empty or truncated content, so translation behavior can be distinguished from provider availability.

- [ ] **Step 5: Confirm repository and runtime state**

Run: `git diff --check`

Run: `git status --short`

Confirm the proxy remains healthy and report all modified files, test/build evidence, PID, model catalog, and live model results. Do not commit unless explicitly requested.
