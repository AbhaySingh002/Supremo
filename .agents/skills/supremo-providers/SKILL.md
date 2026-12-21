---
name: supremo-providers
description: Change Supremo's LLM provider layer in internal/providers, covering the Provider/StreamProvider contracts, Completion and StreamEvent normalization, the Registry and ProviderRegistration (gemini, openai, anthropic, openrouter, groq, nvidia, mistral, openai-compatible), Manager (active runtime config, Configure, DeleteProvider, ModelCatalog, RefreshMetadata, ContextLimit, RuntimeOverrides), FileCredentialStore, ProviderFailure classification (IsTransient, IsContextOverflow, IsAuthenticationError), and HTTP adapters. Use when adding a provider or model, fixing streaming/tool-call parsing, retries, usage accounting, model catalogs, or credential handling.
---

# Supremo providers

Load `supremo-project` first. Providers translate wire protocols into provider-neutral completions and stream events. They do not own loop policy, build durable messages, or run tools.

## Files

| Path | Role |
| --- | --- |
| `provider.go` | `Provider` (`Chat`), `Completion` (`Truncated()`), `Usage`, `FinishReason`, `ProviderFailure` plus `FailureCode`, `IsTransient`, `IsAuthenticationError` |
| `stream.go` | `StreamProvider` (`Stream(ctx, prompt, receive)`), `StreamEvent` types (`text_delta`, `reasoning_delta`, `tool_call_delta`, `usage`, `finish`, `error`), `AssistantAssembler`, `EmitCompletion` |
| `registry.go` | `Registry`, `ProviderRegistration` (type, display name, defaults, `RequiresEndpoint`, `AllowsNamedRoutes`, `Factory`), `RegisterBuiltins` |
| `manager.go` | `Manager`: `Initialize`, `Chat`, `Stream`, `Configure`, `UpdateProvider`/`Model`/`Endpoint`/`APIKey`, `DeleteProvider`, `ModelCatalog`, `RefreshMetadata`, `ContextLimit`, `GetRuntimeConfig`, `ApplyRuntimeOverrides` |
| `runtime.go` | `RuntimeConfig` (thread-safe active provider, model, endpoint, key, client) |
| `config.go`, `credentials.go` | `Config` (`LoadConfig`, `SaveConfig`), `FileCredentialStore` (`credentials.json`, mode `0600`, `storage.WriteFileAtomic`) |
| `metadata.go` | `Metadata`, `ModelInfo`, `MetadataProvider`, `CatalogProvider` |
| `http.go` | Shared HTTP helpers, `httpStatusError`, `IsContextOverflow` |
| `openai.go`, `anthropic.go`, `gemini.go`, `mistral.go`, `openrouter.go` | Adapters. `OpenAIProvider` also backs groq, nvidia, and openai-compatible |
| `internal/runtime/retry.go` | `RetryPolicy`, `DefaultRetryPolicy`, `RetryDecision`, used by `agent.completeWithRetry` |

## Contract every adapter must satisfy

`provider_contract_test.go` is the specification. Read it before you write an adapter:

- Text-only completion, tool-only assistant response, and multiple tool calls that keep their order and IDs.
- Tool results serialize back with their original call IDs.
- An empty response becomes `ProviderFailure{Code: FailureEmptyResponse}`.
- Streaming emits reasoning and text deltas in order.
- `max_tokens` truncation discards an incomplete tool call (`Completion.Truncated()`).
- Cancellation returns promptly with the context error.
- Prompt caching (Anthropic): explicit `cache_control` breakpoints on the system block, the last tool, and the last conversation block; `Prompt.Reminder` goes after the breakpoint (`appendAnthropicReminder`) and other providers attach it to the final message (`appendReminder`). `Usage.InputTokens` is the full prompt size including cached tokens; cache reads and writes are reported separately. Consecutive tool results share one user message and carry `is_error`.
- Shared HTTP streams are wrapped in `idleTimeoutBody` (`streamIdleTimeout`), so a silent stream fails as a transient `FailureTimeout` and is retried.

Map HTTP and SDK errors to `ProviderFailure` codes: `AUTH`, `INVALID_CREDENTIAL`, `RATE_LIMIT`, `QUOTA`, `CONTEXT_WINDOW_EXCEEDED`, `EMPTY_RESPONSE`, `SERVER`, `TIMEOUT`, `TRANSPORT`, `ABORTED`, `INVALID_REQUEST`, `UNSUPPORTED_CONTENT`. The agent uses `IsTransient` to retry and `IsContextOverflow` to run durable context reduction before retrying. A cancelled context is never transient.

## Recipe: add a provider

1. If the API is OpenAI-compatible, prefer a `ProviderRegistration` whose factory wraps `NewOpenAICompatibleProvider` (as groq and nvidia do) over a new adapter.
2. Otherwise, add `<name>.go` implementing `Provider`, plus `StreamProvider` when the API streams. Normalize into `Completion` and `StreamEvent` only.
3. Add one entry in `RegisterBuiltins` (`registry.go`) with defaults. The UI, CLI, and catalog read from the registry, so do not add parallel lists elsewhere.
4. Implement `MetadataProvider` if the API exposes model limits, so `ContextLimit` and the catalog are accurate.
5. Add the adapter to the contract tests and add HTTP fixture tests (`provider_http_test.go` style, `httptest.Server`). Never call real endpoints in tests.

## Credentials and configuration

- `DataDir()` (`$SUPREMO_DATA_DIR` or `<UserConfigDir>/supremo`) holds `credentials.json` and the provider config. `internal/app` falls back to legacy `~/.supremo` when only that directory has credentials.
- `RuntimeOverrides` (CLI flags) apply to the running process only and never write configuration or credentials.
- API keys never leave this package except into request headers. Do not put keys in errors, `Metadata`, `CatalogProvider`, logs, or `fmt` output. `internal/logging` redacts `sk-`, Bearer, and `api_key=` patterns as a second line of defense, not the first.
- `Manager.update` validates a change before activating and persisting it. The backend checks configuration before switching provider or model. Keep that verify-then-activate order.

## Pitfalls

- Never assemble durable assistant messages here. The agent's stream recorder owns `assistant/chunk` and `assistant/message`.
- Keep tool-call argument JSON as the model produced it. Normalization belongs to `tools.NormalizeToolResult` and the parser.
- `SourceEventSeqs` on `Completion` belongs to the agent; adapters must not set it.

## Tests

```sh
go test -race ./internal/providers
go test ./internal/app -run Provider
make precommit     # required for provider changes
```
