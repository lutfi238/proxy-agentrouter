# Provider Model Catalog Update

## Goal

Synchronize the proxy's advertised and documented model catalog with the models currently available in the AgentRouter dashboard.

## Model Catalog

The proxy will advertise these models in this order:

1. `claude-opus-4-6`
2. `claude-opus-4-7`
3. `claude-opus-4-8`
4. `glm-5.2`
5. `gpt-5.5`

The recommended client default will be `glm-5.2`, based on the live smoke test showing a fast, complete response through the existing Anthropic Messages translation path.

## Scope

Update the following sources of model information:

- Runtime `.env` values used by the local proxy.
- Public `.env.example` defaults.
- The fallback model catalog in `loadConfig()`.
- README configuration and client examples.
- Tests that validate the default model catalog.

Existing translation tests may continue using `deepseek-v4-pro` as an arbitrary model identifier where model availability is not under test. The proxy forwards model names rather than enforcing membership in its advertised catalog, so changing those fixtures would add noise without validating the catalog update.

## Compatibility Note

Document `gpt-5.5` as available but not yet reliable through the proxy's Anthropic Messages compatibility path. Live checks reached the provider, but returned truncated output for neutral prompts and a provider `content-blocked` response for another benign prompt. No translation workaround will be added without evidence identifying a proxy-side root cause.

## Runtime Procedure

After editing:

1. Run `gofmt` on changed Go files.
2. Run `go test ./...`.
3. Rebuild `agentrouter-openai-proxy.exe`.
4. Restart the local proxy.
5. Verify `/healthz` and `/v1/models`.
6. Smoke-test all five advertised models with a short prompt.

## Success Criteria

- `/v1/models` returns exactly the five current dashboard models in the specified order.
- New client configuration defaults to `glm-5.2`.
- Documentation no longer recommends removed models as currently available models.
- Existing automated tests pass.
- The rebuilt local server is healthy after restart.
- Live smoke-test results are reported accurately, including any upstream model failures.

## Non-Goals

- Automatic model discovery from AgentRouter.
- Changing request or SSE translation behavior.
- Hiding `gpt-5.5` from the catalog solely because its compatibility is currently unreliable.
- Refactoring the single-file proxy architecture.
