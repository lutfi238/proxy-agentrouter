# AgentRouter OpenAI Proxy — AI Agent Guide

Ultra-lightweight (zero dependencies) Go reverse proxy that exposes OpenAI-compatible endpoints and translates them to AgentRouter's Anthropic Messages-style API.

## Quick Commands

```bash
go run .          # Run the proxy
go test ./...     # Run all tests
go build          # Build the binary
```

## Architecture

Single-file HTTP proxy (`main.go`, ~1962 lines) — no external frameworks, pure Go stdlib `net/http`.

```
OpenAI client → this proxy (/v1/chat/completions) → AgentRouter (/v1/messages?beta=true)
```

### Routes

| Method | Path | Purpose |
|--------|------|---------|
| GET | `/healthz` | Health check |
| GET | `/v1/models` | List configured models |
| POST | `/v1/chat/completions` | OpenAI Chat Completions → Anthropic Messages |
| POST | `/v1/responses` | OpenAI Responses API (shim) |

### Upstream Modes

- **anthropic** (default) — Translates OpenAI → Anthropic Messages format. This is what AgentRouter accepts.
- **openai** — Passes OpenAI-format requests through unchanged (mostly non-functional against AgentRouter).

## Project Conventions

- **Single-file**: All code lives in `main.go`. Add new handlers and helpers there unless the file becomes unwieldy.
- **No dependencies**: Only Go stdlib. Do not add third-party packages unless absolutely necessary.
- **Config via env vars**: See `loadConfig()` and `README.md` for all available environment variables. Use `.env` for local overrides.
- **Error handling**: Return OpenAI-formatted error JSON (`writeOpenAIError`), not raw HTTP errors.
- **Streaming**: Uses SSE (`text/event-stream`). Support both streaming and non-streaming paths.
- **Model prefix stripping**: Clients send `agentrouter/deepseek-v4-pro`, the prefix `agentrouter/` is stripped before forwarding upstream.

### Key Patterns

- `config` struct in `main.go` holds all configuration.
- `server` struct wraps config + `*http.Client`.
- `handle*` methods follow `func (s *server) handleXxx(w, r)` pattern.
- Helper utilities at bottom of `main.go`: `env()`, `envInt()`, `stringValue()`, `intValue()`, `mustJSON()`, `randomHex()`, etc.
- SSE stream processing uses `bufio.Scanner` over the response body, parsing `event:` and `data:` lines.

### Testing

Tests in `main_test.go` use `httptest.NewServer` to mock upstream AgentRouter. Test helpers:

- `newTestServer(upstreamURL)` — creates server pointed at test upstream
- Set `srv.cfg.FallbackAPIKey = "..."` to test fallback key behavior

For full test coverage examples, see [main_test.go](./main_test.go).

## Documentation

For setup, configuration, and usage details, see [README.md](./README.md).