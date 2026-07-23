# Discovery Endpoints Design

## Goal

Support OpenAI-compatible clients whose connection test sends `GET` to the configured base URL instead of requesting `/models`.

## Routes

Add explicit handlers for:

- `GET /`
- `GET /v1`

Both routes return HTTP 200 and the same JSON metadata:

```json
{
  "ok": true,
  "object": "agentrouter_openai_proxy",
  "api_version": "v1",
  "endpoints": {
    "models": "/v1/models",
    "chat_completions": "/v1/chat/completions",
    "responses": "/v1/responses"
  }
}
```

Methods other than `GET` return the existing OpenAI-formatted HTTP 405 error. Unknown paths continue returning the existing OpenAI-formatted HTTP 404 error.

## Routing Detail

Go's `http.ServeMux` pattern `/` matches every otherwise unmatched path. The root handler must therefore verify that `r.URL.Path` is exactly `/`; otherwise it delegates to `handleNotFound`. Register `/v1` explicitly so it does not fall through to the root catch-all.

## Scope

- Add one discovery handler in `main.go`.
- Register `GET /v1` through the existing `http.ServeMux` routing style.
- Retain the root route as the catch-all while returning metadata only for exact `/`.
- Add tests for successful `GET /` and `GET /v1`, rejected non-GET methods, and an unknown path remaining 404.
- Document discovery routes in README and `.env.example` endpoint lists.
- Rebuild and restart the local Windows proxy.

## Error Handling

- `POST /` and `POST /v1` return HTTP 405 with error type `invalid_request_error`.
- `GET /unknown` returns HTTP 404 with error type `invalid_request_error`.
- Discovery does not require authentication because it exposes only static endpoint metadata, consistent with `/healthz` and `/models`.

## Verification

1. Demonstrate the new route test fails before implementation.
2. Run `gofmt` and `go test ./...` after implementation.
3. Rebuild `agentrouter-openai-proxy.exe`.
4. Restart the proxy and wait for `/healthz`.
5. Verify `GET /` and `GET /v1` return the specified HTTP 200 JSON.
6. Verify an unknown path remains 404.
7. Verify `/v1/models` and `/v1/chat/completions` continue working.

## Non-Goals

- Redirecting discovery requests.
- Returning the model list from root routes.
- Adding `/api` aliases.
- Changing authentication, translation, streaming, or upstream behavior.
