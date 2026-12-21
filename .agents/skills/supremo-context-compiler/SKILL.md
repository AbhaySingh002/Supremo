---
name: supremo-context-compiler
description: Change how Supremo builds a provider request, covering internal/context (Compiler.Prepare/Commit, working set, L0–L7 candidate layers, budgets, selectForDecision slot selection, manifests, calibration, tool schema selection), internal/prompts (stable control and profile templates in templates/*.md, Plan Mode policy), internal/protocol (conversational/execution/side_answer profiles), and internal/parser (response parsing, turn progress, streaming <thought>/<status>/<message> tags). Use when changing what the model sees, prompt templates, tool visibility per request, token budgets, or how assistant output is parsed.
---

# Supremo context compiler, prompts, and parsing

Load `supremo-project` first. The compiler decides what one provider request contains. The agent (`supremo-agent-core`) then freezes, measures, and sends that request.

## Files

| Path | Role |
| --- | --- |
| `internal/context/compiler.go` | `Compiler` (`New(store state.Repository)`), `Prepare`, `Commit`, `Compile`, `ObserveTool`, `RecordUsage`, `RecordObjective`, `LatestManifest`, `ActiveWorkingSet` |
| `internal/agent/context_builder.go` | `RealContextBuilder`: fills `contextcompiler.Request` from the session, registry, and provider limit; `contextToolMode` picks planning/execution/normal |
| `internal/prompts/` | `Compile(profile)` produces the stable control text plus template metadata; `system.md`, `tools.md`, `swe.md`, `side_answer.md` templates; `PlanModePolicy` |
| `internal/protocol/protocol.go` | `Profile`: `conversational` (default), `execution` (the SWE profile), `side_answer` |
| `internal/parser/` | `Response`, `ExtractAssistantTurnProgress`, `StreamTagParser`; `models/` holds shared `Prompt`, `Message`, `ToolCall`, `TurnProgress`, and checklist types |

## Memory layers

```text
state.Store event log (source of truth)
  -> replay -> Session Surface (visible user/assistant/tool_result seqs)
  -> derive -> conversation History
  +  Compiler output: control, pinned/state/evidence candidates, tool schemas
  -> freeze (agent) -> provider envelope {system, ordered messages, sorted tool defs}
```

Lifecycle, stream chunks, retries, approvals, plans, todos, manifests, and compaction metrics are durable but never enter History.

## Prepare (read-only)

1. Load the working set. Pin the `workspace:`, `task:`, and `objective:` items in memory only.
2. `candidates`: gather layer-tagged candidates (`L0` control, `L1` pinned, `L2` state, `L3` durable observations, `L5` exact source, `L6` observations, `L7` tools) and the tool route from `ToolCatalog.Route(profile)`.
3. `budget`: input budget = context limit (or `FallbackContextLimit`) minus output reserve minus safety reserve. Both reserves start at cold-start constants and grow to percentiles of the per-provider/model calibration samples.
4. Select. The `execution` profile uses `selectForDecision`, which fills slots (control, constraints, focus, verified_fact, exact_source, feedback, conversation, tools). Other profiles use `selectCandidates`, honoring `OverflowPressure`.
5. Fail if required control and state exceed the budget.
6. `render`, append History, set `ActiveTools` and `ToolDefinitions`, and build an uncommitted `Manifest` (`SchemaVersion = 2`) with selected items, rejections, and tool-selection metrics. `render` puts only control plus `stableSystemKinds` (project instructions, workspace, tool availability, accepted decisions) in `System` and everything per-step in `Prompt.Reminder`, so the system prompt stays byte-stable and prompt caches hit. `sectionHeader` marks project instructions and accepted decisions as instructions to follow and everything else as data. Keep anything that changes between steps out of `System`.

`Prepare` must never write. `Commit` saves the manifest, working set, and trace, and the agent calls it only after pressure checks pass, immediately before dispatch.

## Tool visibility

- `ActiveTools` is both the provider schema list and the execution allowlist (`tools.WithActiveTools`). A call to a name outside it is denied before validation.
- The mode comes from `contextToolMode`: planning and audit get only local read-only inspection tools plus `PlanResearchSafe` web tools; side answers get no tools.
- Tool descriptions and guidance come from the registry (`ToolDescriptor`, `RenderToolSchemaWithPolicy`, approval policy label). Do not hard-code tool names into templates.

## Restricted mode

`NewRealContextBuilder(..., trusted bool)` reads project instructions once, at construction, and only when `trusted` is true. It loads the first file found among `SUPREMO.md` and `AGENTS.md` (`loadProjectInstructions`). `CLAUDE.md` is not read, although `docs/architecture/session-context.md` lists it. Because the read happens once, granting trust mid-process does not load instructions until the builder is rebuilt (on restart). Keep this gate whenever you add another instruction source.

## Parser

- `parser.Response` carries tool calls, `TurnProgress`, and parsed text. Providers already normalize native tool calls; the parser does not invent them.
- `StreamTagParser` splits `<thought>`, `<status>`, and `<message>` tags out of streaming deltas for live UI only. Tag content must not leak into durable history beyond the assistant message text.
- `ExtractAssistantTurnProgress` is a fallback used when a completion has text but no structured progress.

## Change rules

- Template edits change the stable control hash recorded in prompt metadata. Expect prompt-metadata test diffs and update them intentionally.
- Keep the envelope deterministic: no timestamps, random IDs, or map-ordered output in system text or tool definitions.
- New candidate kinds need a layer, a score (`score`), a provenance entry, and a rejection reason when dropped, so manifests stay explainable.
- Token estimates use `(runes+3)/4` (`estimate`). Do not introduce a second estimator; the agent's `TokenMeter` measures the frozen envelope.

## Tests

```sh
go test ./internal/context ./internal/prompts ./internal/parser/... ./internal/protocol
go test ./internal/agent -run 'ContextBuilder|RequestEnvelope|Pressure'
```

`compiler_harness_test.go`, `compiler_long_horizon_test.go`, and `compiler_observation_test.go` cover selection under pressure, long sessions, and observation reuse.
