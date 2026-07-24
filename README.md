# AgentRouter OpenAI Proxy

Ultra-lightweight OpenAI-compatible reverse proxy for AgentRouter.

The server exposes the endpoints most OpenAI-compatible clients expect:

- `GET /`
- `GET /v1`
- `POST /chat/completions`
- `POST /v1/chat/completions`
- `POST /responses`
- `POST /v1/responses`
- `POST /messages`
- `POST /v1/messages`
- `GET /models`
- `GET /v1/models`
- `GET /healthz`

`GET /` and `GET /v1` return discovery metadata so clients that test the configured base URL directly receive a successful JSON response.

It accepts standard OpenAI Chat Completions requests, maps them to AgentRouter's Anthropic Messages-style request shape, forwards the API key as `x-api-key`, and converts AgentRouter responses back into OpenAI chat completion JSON or OpenAI streaming SSE chunks.

It also includes an OpenAI Responses API shim for clients that can use `/v1/responses`; the shim converts Responses input into the same AgentRouter-backed chat flow and emits Responses-style SSE events.

Anthropic-compatible clients can call `/messages` or `/v1/messages` directly. The proxy preserves native Anthropic request and response shapes while applying the AgentRouter authentication and Claude Code-compatible wire details.

AgentRouter rejected generic OpenAI-compatible upstream calls during live testing, so the default mode intentionally uses the Claude Code-shaped Anthropic Messages route that AgentRouter accepts.

## Why this exists

Some clients can only customize an OpenAI base URL. Point those clients at this proxy and keep using `Authorization: Bearer <AgentRouter token>` as the API key.

```text
OpenAI client -> this proxy (/v1/chat/completions) -> AgentRouter (/v1/messages?beta=true)
```

## Requirements

- Go 1.22+
- AgentRouter token from <https://agentrouter.org/console/token>

No database, cache, queue, framework, or external Go dependencies are required.

## Configuration

Copy the example environment file and adjust values as needed:

```powershell
Copy-Item .env.example .env
```

Most deployments only need these values:

```env
LISTEN_ADDR=:7676
OPENAI_BASE_URL=http://localhost:7676/v1
OPENAI_API_KEY=local-placeholder-key
OPENAI_MODEL=glm-5.2
AGENTROUTER_BASE_URL=https://agentrouter.org
AGENTROUTER_UPSTREAM_MODE=anthropic
AGENTROUTER_MESSAGES_PATH=/v1/messages?beta=true
```

API key behavior:

- Preferred: clients send `Authorization: Bearer <AgentRouter token>` and the proxy forwards it to AgentRouter auth headers.
- Optional: set `AGENTROUTER_API_KEY=<your-agentrouter-token>` to use one server-side fallback token when clients do not send a bearer token.

Claude Code-compatible defaults:

```env
ANTHROPIC_VERSION=2023-06-01
ANTHROPIC_BETA=claude-code-20250219,interleaved-thinking-2025-05-14,context-management-2025-06-27,prompt-caching-scope-2026-01-05,advisor-tool-2026-03-01,effort-2025-11-24
AGENTROUTER_USER_AGENT=claude-cli/2.1.145 (external, sdk-cli)
AGENTROUTER_STAINLESS_RUNTIME=node
AGENTROUTER_STAINLESS_RUNTIME_VERSION=v24.3.0
AGENTROUTER_STAINLESS_PACKAGE_VERSION=0.93.0
AGENTROUTER_INJECT_BILLING_HEADER=true
AGENTROUTER_BILLING_HEADER=x-anthropic-billing-header: cc_version=2.1.145.560; cc_entrypoint=sdk-cli; cch=00000;
AGENTROUTER_MODEL_PREFIX=agentrouter/
AGENTROUTER_DEFAULT_MAX_TOKENS=65536
AGENTROUTER_MODELS=claude-opus-4-6,claude-opus-4-7,claude-opus-4-8,glm-5.2,gpt-5.5,kimi-k3
```

If a client sends `model: "agentrouter/glm-5.2"`, the default `AGENTROUTER_MODEL_PREFIX` strips `agentrouter/` before forwarding `glm-5.2` upstream.

`gpt-5.5` is included because AgentRouter advertises it, but live testing through the Anthropic Messages compatibility path has produced truncated output and provider-side `content-blocked` responses for benign prompts. Prefer `glm-5.2` until upstream compatibility stabilizes.

## Run locally

```powershell
go run .
```

Then call it like an OpenAI-compatible API:

```powershell
$env:AGENTROUTER_TOKEN = "your-agentrouter-token"

curl.exe http://localhost:7676/v1/chat/completions `
  -H "Authorization: Bearer $env:AGENTROUTER_TOKEN" `
  -H "Content-Type: application/json" `
  -d '{"model":"glm-5.2","messages":[{"role":"user","content":"Say hello"}],"max_tokens":128}'
```

Streaming:

```powershell
curl.exe -N http://localhost:7676/v1/chat/completions `
  -H "Authorization: Bearer $env:AGENTROUTER_TOKEN" `
  -H "Content-Type: application/json" `
  -d '{"model":"glm-5.2","messages":[{"role":"user","content":"Stream a short greeting"}],"stream":true}'
```

## Point clients at it

Use this proxy as the OpenAI base URL:

```text
OPENAI_BASE_URL=http://localhost:7676/v1
OPENAI_API_KEY=local-placeholder-key
OPENAI_MODEL=glm-5.2
```

`OPENAI_API_KEY` is only a client-side placeholder when `AGENTROUTER_API_KEY` is configured in `.env`; the proxy uses the AgentRouter key server-side.

For apps that ask for a full endpoint, use:

```text
http://localhost:7676/v1/chat/completions
```

## Anthropic-compatible clients

For clients whose provider type is `Anthropic Compatible`, use:

```text
Base URL: http://localhost:7676
API Key:  local-placeholder-key
Model:    glm-5.2
```

These clients append `/v1/messages` themselves. Do not include `/v1/messages` in the base URL unless the client explicitly asks for a full endpoint. The proxy accepts `x-api-key` or a bearer token and replaces local placeholder keys with the server-side AgentRouter token from `.env`.

## VS Code: OAI Compatible Copilot

This proxy supports [`JohnnyZ93/oai-compatible-copilot`](https://github.com/JohnnyZ93/oai-compatible-copilot). The extension's default `apiMode: "openai"` calls `/chat/completions`, streams chunks, sends `stream_options.include_usage`, and may send OpenAI-style `tools`; this proxy accepts those requests and translates them to AgentRouter.

Recommended VS Code settings:

```json
{
  "oaicopilot.baseUrl": "http://localhost:7676/v1",
  "oaicopilot.models": [
    {
      "id": "glm-5.2",
      "owned_by": "agentrouter",
      "displayName": "AgentRouter GLM 5.2",
      "apiMode": "openai",
      "family": "oai-compatible",
      "context_length": 128000,
      "max_tokens": 4096,
      "temperature": 0,
      "top_p": 1
    }
  ]
}
```

Then run the extension command `OAI Compatible Provider: Set API Key` and enter:

```text
local-placeholder-key
```

`local-placeholder-key` is a local placeholder. Keep the real AgentRouter token in this proxy's `.env` as `AGENTROUTER_API_KEY`.

If you want to try the extension's `openai-responses` mode, change only the model config field:

```json
"apiMode": "openai-responses"
```

For maximum compatibility with VS Code Copilot chat tools, `apiMode: "openai"` is the recommended setting.

## Zed: OpenAI Compatible Provider

Zed custom providers use the built-in `openai_compatible` provider. Its custom provider format is configured under `language_models.openai_compatible.<Provider Name>` and calls this proxy at:

- `POST /chat/completions`
- `POST /v1/chat/completions` when `capabilities.chat_completions` is `true`.
- `POST /responses`
- `POST /v1/responses` when `capabilities.chat_completions` is `false`.

Recommended Zed settings:

```json
{
  "language_models": {
    "openai_compatible": {
      "AgentRouter Proxy": {
        "api_url": "http://localhost:7676/v1",
        "available_models": [
          {
            "name": "glm-5.2",
            "display_name": "AgentRouter GLM 5.2",
            "max_tokens": 1000000,
            "max_output_tokens": 4096,
            "capabilities": {
              "tools": true,
              "images": false,
              "parallel_tool_calls": false,
              "prompt_cache_key": false,
              "chat_completions": true,
              "interleaved_reasoning": false
            }
          },
          {
            "name": "claude-opus-4-8",
            "display_name": "AgentRouter Claude Opus 4.8",
            "max_tokens": 1000000,
            "max_output_tokens": 4096,
            "capabilities": {
              "tools": true,
              "images": false,
              "parallel_tool_calls": false,
              "prompt_cache_key": false,
              "chat_completions": true,
              "interleaved_reasoning": false
            }
          }
        ]
      }
    }
  },
  "agent": {
    "default_model": {
      "provider": "AgentRouter Proxy",
      "model": "glm-5.2"
    }
  }
}
```

Then set the provider API key in Zed to:

```text
local-placeholder-key
```

Because `AGENTROUTER_API_KEY` is configured server-side, `local-placeholder-key` is only a local placeholder. Zed can also read an environment variable based on the provider name; for the example above that is `AGENTROUTER_PROXY_API_KEY=local-placeholder-key`.

Notes for Zed:

- Keep `prompt_cache_key` disabled. The proxy does not need it and some OpenAI-compatible gateways reject it.
- Keep `parallel_tool_calls` disabled. AgentRouter/Anthropic tool use is safer when serialized.
- Use `chat_completions: true` unless you specifically want to test Zed's Responses API path.
- If Zed appears to answer and then stop on a tool card, it usually means the stream did not terminate tool-use with OpenAI's `finish_reason: "tool_calls"`, or Responses events were missing required `item_id` fields. This proxy now handles both cases.

## Build

```powershell
go test ./...
go build -trimpath -ldflags="-s -w" -o agentrouter-openai-proxy.exe .
```

Linux/macOS binary example:

```bash
go test ./...
go build -trimpath -ldflags="-s -w" -o agentrouter-openai-proxy .
```

## Translation details

- OpenAI `model` maps to AgentRouter `model` with optional prefix stripping.
- OpenAI `messages` map to Anthropic `messages`; `system` and `developer` messages map to Anthropic `system` blocks.
- `max_tokens` or `max_completion_tokens` maps to `max_tokens`.
- `temperature`, `top_p`, and `stop` are forwarded as compatible fields.
- OpenAI `tools`, `tool_choice`, assistant `tool_calls`, and `tool` results are translated to Anthropic tool definitions, `tool_use`, and `tool_result` blocks.
- `Authorization: Bearer ...` maps to AgentRouter `x-api-key`; `AGENTROUTER_API_KEY` is used as a fallback.
- Anthropic upstream is always requested as streaming because this is the accepted AgentRouter route shape.
- Non-streaming OpenAI clients receive an aggregated OpenAI chat completion built from upstream SSE events.
- Anthropic SSE `content_block_delta` maps to OpenAI `chat.completion.chunk` deltas.
- Anthropic `tool_use` blocks map back to OpenAI `tool_calls` deltas when streaming.
- Anthropic `message_stop` emits OpenAI `data: [DONE]`.
- `/v1/responses` maps Responses `input` and `instructions` into chat messages and streams `response.output_text.delta` / `response.completed` events.

## Production notes

- Put the service behind TLS when exposing it beyond localhost.
- Prefer client-provided bearer tokens for per-user accounting.
- Use `AGENTROUTER_API_KEY` only when a shared server-side token is acceptable.
- Tune `AGENTROUTER_TIMEOUT` for long streaming sessions.
- Keep `AGENTROUTER_INJECT_BILLING_HEADER=true` if AgentRouter requires the Claude Code-compatible system marker.
