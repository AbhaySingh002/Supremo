---
name: supremo-tools
description: Change Supremo's tool system, covering internal/tools (Tool interface, ToolMetadata/ToolDescriptor, Registry and catalog routing, Manager.Execute policy pipeline, approval modes strict/batman/superman, dry-run, read-only/research-only gates, ToolResult normalization and error classes, todo_write), internal/tools/filesystem (path locks, read hashes, CAS mutations, atomic writes), internal/tools/terminal (execute_command, ValidateReadOnlyCommand), internal/tools/web (web_search, web_fetch with SSRF guards), internal/tools/subagent and interaction tools, internal/hostexec (shell parsing and quoting), internal/runtime (BeforeTool/AfterTool/UserInput hooks, retry policy), and internal/capabilities (plan guard and exit_plan_mode, observation reuse, repeat-call guard). Use when adding or changing a tool, tool policy, approvals, Plan Mode command rules, or tool hooks.
---

# Supremo tools, policy, and hooks

Load `supremo-project` first, plus `supremo-composition` when you register something. The agent schedules tools (`supremo-agent-core`). This package decides whether a call may run and executes it.

## Files

| Path | Role |
| --- | --- |
| `internal/tools/tools.go` | `Tool` interface (`Name`, `Description`, `Schema`, `Capabilities`, `Execute`), `CapabilitySet` flags (`ReadWorkspace`, `WriteWorkspace`, `ExecuteProcess`, `UseNetwork`, `ChangeGitState`) |
| `internal/tools/registry.go` | `ToolMetadata` to validated `ToolDescriptor`, `Registry.Register/Get/Descriptor/Catalog`, `ToolCatalog.Route(profile)`, `PlanningSafe`, `ReadOnlySafe`, `RenderToolSchemaWithPolicy` |
| `internal/tools/manager.go` | `Manager.Execute` pipeline, `Validate` (JSON-schema subset), approvals (`waitForApproval`, `ResolveApproval`), `Recent` activity |
| `internal/tools/execution.go` | Context flags: `WithWorkspace`, `WithDryRun`, `WithReadOnly`, `WithResearchOnly`, `WithDelegated`, `WithActiveTools`, `WithApprovalMode`; `RequiresApprovalFor`; `dependencyManifest` |
| `internal/tools/types.go`, `error.go`, `helpers.go` | `ToolResult`, `ToolStatus`, `ToolError`, error classes (`PROTOCOL_ERROR`, `TOOL_ARGUMENT_ERROR`, `TOOL_EXECUTION_ERROR`, `PROVIDER_ERROR`, `PERMISSION_ERROR`), `NormalizeToolResult`, `BuildToolResult` |
| `internal/tools/change_diff.go` | Captures before/after diffs for UI activity |
| `internal/tools/filesystem/` | `read_file`, `write_file`, `replace_in_file`, `rename_file`, `delete_file`; `safety.go` holds the CAS engine |
| `internal/tools/terminal/` | `execute_command` (30s default timeout, workspace cwd, sanitized env), `validate.go` (`ValidateReadOnlyCommand`, AST checks), `diagnostics.go` |
| `internal/tools/web/` | `web_search` (DuckDuckGo HTML), `web_fetch` (Readability to Markdown, public-IP dialer, redirect checks, NAT64 handling) |
| `internal/tools/subagent/tools.go` | `subagent`, `list_agents`, `send_message`, `wait_agent`, `interrupt_agent` (thin wrappers over `agent.SubagentManager`) |
| `internal/tools/interaction/` | `ask_user_question` (through `questions.Service`) |
| `internal/hostexec/` | `DecomposeCommand`, `SplitWords`, `QuoteArgs`, `BaseCommandName`, `WordString` (`mvdan.cc/sh/v3/syntax`), `Run` with `MaxOutputBytes = 1 MiB`, per-OS process handling |
| `internal/runtime/hooks.go` | `HookSet`, `BeforeToolObserver` (non-nil `Result` skips dispatch, `Reused` marks a cache hit), `AfterToolObserver`, `UserInputObserver` |
| `internal/capabilities/plan/` | `Guard` (Plan Mode BeforeTool policy, vets `execute_command` with `terminal.ValidateReadOnlyCommand`), `ExitPlanMode` tool, `PolicyPrompt` |
| `internal/capabilities/observation/` | Reuses fresh read observations, records new ones |
| `internal/capabilities/repeat/` | Detects repeated identical calls (`ToolCallFingerprint`) and feeds back warnings at thresholds |

## Manager.Execute order (do not reorder)

```text
registry.Get -> not in ActiveTools? denied result
-> research-only (Plan Mode) and not PlanningSafe (execute_command excepted)? permission error
-> Validate(schema) -> invalid? TOOL_ARGUMENT_ERROR result (model can retry)
-> read-only context and not ReadOnlySafe? permission error
-> dry-run and RequiresApproval? DryRun result, no side effect
-> RequiresApprovalFor(mode, desc, input)? waitForApproval (approve / edit and revalidate / deny)
-> captureFileChange -> executeTool -> NormalizeToolResult -> lifecycle enrichment (artifact, world revision)
-> operational error: return normalized failure result (success:false), unless ctx is cancelled
```

Recoverable failures become `success: false` observations with diagnostics and hints, so the model can correct itself in the same turn. Return a Go `error` only for permission denials, cancellation, and lifecycle problems.

## Approval modes (session-scoped)

| Mode | Rule |
| --- | --- |
| `strict` (default, and any unknown value) | Every `RequiresApproval` tool waits |
| `batman` | `RequiresApproval` tools wait, except tools marked `BatmanManifest` (file writes), which wait only when the path is a dependency manifest (`go.mod`, `package.json`, lockfiles, `pyproject.toml`, `Cargo.toml`, ...) |
| `superman` | Nothing waits |

In Plan Mode research, `execute_command` skips approval because the plan guard has already proven the command read-only.

## Filesystem CAS (keep intact)

- Every mutation goes through `ValidateAndExecuteMutation` or `ValidateAndExecuteRename`: per-path lock (`withTargetLock`, with ordered dual locks for rename), then `inspectDisk` comparing the on-disk hash with the session's trusted observation, then the mutation, then `storage.WriteFileAtomic` (or `O_EXCL` create), then `RecordTrustedObservation`.
- Edits and overwrites require a prior trusted read in the same session (`FileNotObservedError`). A changed disk hash yields `FileStaleVersionError`, and an existing file on create yields `FileCreationConflictError`. `SafetyErrorResult` turns these into recoverable results.
- On any failure the observation is not updated. This is what keeps concurrent sessions and subagents from overwriting each other.

## Recipe: add a tool

1. Implement `tools.Tool` in the right subpackage. `Schema()` returns a JSON schema; keep `required` accurate because `Manager.Validate` enforces it. `Capabilities()` must declare every effect.
2. Resolve paths with `filesystem.ResolveTarget` or `tools.ValidateAndResolvePath` (both workspace-scoped). Honor `ctx` cancellation.
3. Return `tools.BuildToolResult` or `BuildSerializedToolResult`. Use `success:false` plus a `ToolError` class for recoverable problems.
4. Register it in `internal/app/tools.go` with explicit `ToolMetadata`: `Family`, `CapabilityTags`, `Access`, `SideEffect`, `RequiresApproval`, `SupportedModes`, `Inspection`, `PlanResearchSafe`, and `ParallelSafe`. `ParallelSafe` stays false unless the body is proven reentrant with no shared mutable state.
5. Do not mention the tool in prompt templates. Its description and policy reach the model through the registry.
6. Add focused tests next to the tool, and extend `descriptor_policy_test.go` when you add metadata semantics.

## Plan Mode command rules

`terminal.ValidateReadOnlyCommand` parses the command with `mvdan.cc/sh/v3/syntax`. The rules are data in that file: `allowedBinaries` (search, inspection, filters, toolchains, shells), `blockedPagers`, `mutatingGitSubcommands`, and `mutatingGoSubcommands`, plus AST checks (`checkRedirect`, `checkCallExpr`) that reject unsafe redirections, any command substitution, and binaries invoked through `xargs` that are not on the allow list. Edit those maps rather than adding special cases elsewhere. When you add or loosen a rule, add a case to `validate_test.go` for the allowed form and for a mutation disguised as it.

## Web safety

`web_fetch` validates the scheme and host, dials only public IPs (`publicDialContext`, `isPublicIP`, NAT64 prefixes), and re-checks every redirect. Never bypass the custom `http.Client` or add an unguarded fetch path.

## Tests

```sh
go test -race ./internal/tools/... ./internal/hostexec ./internal/runtime ./internal/capabilities/...
go test -race ./internal/agent -run 'Tool|Scheduler|FS|PlanMode'
```
