---
name: supremo-security
description: Change Supremo's security boundaries, covering internal/security (persistent workspace TrustManager and trusted_workspaces.json, the startup trust dialog, WithWorkspaceTrust/IsWorkspaceTrusted context), restricted mode (read-only tool context, project-instruction gating, session restoration gate), /trust, internal/logging (debug-only logger, Redact), and the cross-cutting secret-handling rules for credentials, endpoints, DTOs, events, and logs. Use for any trust or restricted-mode change, any new place that loads repository-controlled text into prompts, any new log line or error that may carry user or provider data, and security reviews of Supremo changes.
---

# Supremo security, trust, and redaction

Load `supremo-project` first. Security here is a set of fail-closed gates spread across packages. This skill lists them so a change in one package does not silently open another.

## Files

| Path | Role |
| --- | --- |
| `internal/security/trust.go` | `TrustManager` (`NewTrustManager(dir)`, `IsTrusted`, `Trust`), persisted as `trusted_workspaces.json` `{version, trusted[]}` |
| `internal/security/dialog.go` | `PromptWorkspaceTrust(workspace)`: a small Bubble Tea dialog shown at startup; `ErrCanceled` on Ctrl+C |
| `internal/security/context.go` | `WithWorkspaceTrust`, `IsWorkspaceTrusted` (context flag) |
| `internal/logging/` | `logger_debug.go` (`//go:build debug`), `logger_release.go` (no-ops), `redact.go` (`Redact`) |
| `internal/app/app.go` | Trust gate at startup; `App.TrustWorkspace` (used by `/trust` through `ui.Options.TrustWorkspace` from `cmd/supremo`) |
| `internal/agent/agent.go` `taskContext` | Restricted mode: untrusted workspace adds `tools.WithReadOnly` on every task |
| `internal/agent/context_builder.go` | Project instructions loaded only when trusted |
| `internal/backend/sessions.go` `publicEndpoint` | Strips userinfo, fragments, and secret-like query parameters from endpoints sent to clients |
| `internal/transport/http/server.go` | Loopback-only listener, Host check, bearer token on every route except health |
| `internal/tools/web/web_fetch.go` | SSRF protection (public-IP dialer, redirect validation, NAT64) |

## Trust model

1. On startup `app.NewWithRuntimeOverrides` opens the trust store. An unreadable store means restricted mode with a warning. An untrusted workspace shows the dialog. A failed prompt means restricted mode; Ctrl+C aborts startup.
2. The decision is put on the context (`security.WithWorkspaceTrust`) and passed as `trusted bool` to `NewRealContextBuilder`.
3. In restricted mode:
   - Every agent task runs with `tools.WithReadOnly`, whatever the session's saved approval mode. `Manager.Execute` denies anything that is not `ReadOnlySafe`. This check reads the trust store per task, so `/trust allow` takes effect on the next task.
   - `SUPREMO.md` and `AGENTS.md` are not loaded into the prompt. This happens once, at builder construction, so trusting mid-session takes effect after a restart.
   - `agent.loadSession` consults trust (`workspaceTrusted`) when restoring saved session state.
4. All trust lookups fail closed: an error means untrusted.

Trust state directory (verified): `security.DefaultTrustDir()` is `$SUPREMO_DATA_DIR` or `~/.supremo`. This differs from `state.DataDir()` (`<UserConfigDir>/supremo`), which holds credentials and config. Set `SUPREMO_DATA_DIR` to a temp directory in tests to keep them hermetic.

## Secret-handling rules

- Credentials (API keys, bearer tokens) must never appear in API DTOs, durable events, logs, errors, command history, transcripts, or rendered TUI output.
- Provider keys live only in `credentials.json` (mode `0600`, atomic write) and in `RuntimeConfig`. The UI credential surface (`internal/ui/credential.go`) masks input and sends keys only through `ConfigureProvider`.
- Endpoints shown to users go through `publicEndpoint`.
- Logging exists only in debug builds and always passes through `Redact`. Its patterns cover `Bearer <token>`, `sk-…`, and `api_key|password|secret|token|authorization = value`. Redaction is a backstop: do not log secrets and rely on it.
- Never add `fmt.Print*` or `log.*` debugging to production code paths. Use `internal/logging`, which compiles out of release builds.

## Prompt-injection surfaces

Repository-controlled text (instruction files, file contents, web pages, command output) is untrusted input to the model.

- A new source of repository instructions must respect the trust gate.
- Tool output reaches the model only as `tool/result` observations, never as system or control text.
- `web_fetch` output is extracted article text; keep it inside the tool result.

## Change checklist

1. Does the change add a path from untrusted text into the system/control prompt? Gate it on trust.
2. Does it add a side effect? It needs `ToolMetadata` (`Access`, `SideEffect`, `RequiresApproval`) and must be denied under `WithReadOnly`.
3. Does it add a field to a DTO, event, error, or log that could carry a key or tokened URL? Remove or sanitize it.
4. Does it add a network listener? It must be loopback-only and token-authenticated like `transport/http`.
5. Does every failure mode default to restricted or denied?

## Tests

```sh
go test ./internal/security ./internal/logging
go test -tags debug ./internal/logging
go test ./internal/agent -run Trust
go test ./internal/transport/http ./internal/tools/web
```
