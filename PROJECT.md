# How Supremo is wired

Supremo separates frontend concerns, durable orchestration, session-local execution, and workspace-wide services. This document maps those layers and shows which path runs for each user scenario.

## Runtime map

```text
interactive TUI -> api.Client -> backend.Service ---------┐
HTTP/SSE client -> transport/http.Client -> backend.Service ┤
backend.Service -> SubagentManager -------------------------┤
one-shot CLI -> app.AgentAPI -------------------------------┤
                                                            v
                                                     RuntimeManager
                                      session A Agent | session B Agent | child Agent
                                                            |
                             context.Compiler | providers.Manager | tools.Manager
                                                            |
                                          state.Store + sessionlog + artifacts
```

`internal/app.App` creates the workspace-wide services and connects them. The TUI receives the in-process backend as an `api.Client`. `supremo serve` exposes the same version 1 contract through loopback JSON remote procedure calls (RPC) and server-sent events (SSE). One-shot CLI runs retain `app.AgentAPI` for compatibility.

## Package ownership

| Package | Owns |
| --- | --- |
| `cmd/supremo` | CLI parsing, process lifecycle, TUI startup, one-shot mode, and loopback server startup |
| `internal/app` | Dependency construction and built-in capability registration |
| `internal/api` | Versioned client interface, requests, responses, errors, and event DTOs |
| `internal/backend` | Sessions, durable run queues, idempotency, snapshots, interactions, recovery, and event subscriptions |
| `internal/transport/http` | Authenticated loopback RPC and SSE adapters for `api.Client` |
| `internal/agent` | Turn and step loop, session surface, pressure recovery, scheduler, runtime isolation, and subagents |
| `internal/context` | Read-only request preparation, working-set selection, manifests, traces, and prompt compilation |
| `internal/sessionlog` | Typed event encoding, replay, lifecycle repair, and model-visible surface reconstruction |
| `internal/state` | Workspace store: in-memory state made durable by an append-only journal in the user data directory (sessions, event log, documents, artifacts), plus projections, checkpoints, and subscriptions |
| `internal/providers` | Provider registry, protocol adapters, streaming, retries, usage, and model catalogs |
| `internal/tools` | Tool registry, descriptors, policy, approvals and what they cover for a session (`reach.go`), execution, and activity |
| `internal/tools/filesystem` | Path locks, read hashes, CAS mutations, atomic writes, and the `grep` and `glob` search tools |
| `internal/tools/web` | DuckDuckGo search (`web_search`) and the fast page reader behind `web_fetch`, with SSRF and NAT64 protection |
| `internal/tools/browser` | The web tools by the user's choice: `web_fetch` in the browser or with the normal reader, `web_search`, and `browser_read` and `browser_act` for using the open page, matching an approved click against it |
| `internal/browser` | Optional Obscura browser and web access: the user's choice, per-system download and verification, upgrades, removal, and one browser process per chat |
| `internal/mcp` | Minimal Model Context Protocol client for a child process over stdio |
| `internal/security` | Persistent workspace trust store, restricted mode gating, and startup interactive trust dialog |
| `internal/hostexec` | Shell parsing, the allowlist-based read-only command validator, the files such a command names, safe git settings, shell quoting, and command word splitting |
| `internal/parser` | Turn progress, `<status>` tag extraction, and structured model response parsing |
| `internal/capabilities` | Plan guards, observation reuse, and repeat-call feedback |
| `internal/selfupdate` | `supremo update`: latest-release lookup and checksum lists (shared with `internal/browser`), verification, and in-place binary replacement |
| `internal/ui` | Bubble Tea frontend state, API intents, the scrolling conversation pane, rendering, and local terminal actions |
| `internal/ui/components`, `internal/ui/selectors` | Shared building blocks: menu rows, cards, text inputs, line fitting, and the one searchable picker behind chats, providers, and models |

## Scenario paths

| Scenario | Path and durable outcome |
| --- | --- |
| Start the TUI | `cmd/supremo` verifies workspace trust via `security.TrustManager`, prompts if untrusted, starts `backend.Service`, opens a session, and passes `api.Client` to `ui.New` |
| Untrusted workspace | In restricted mode, repository instruction loading (`SUPREMO.md`/`AGENTS.md`) is gated and tool permissions are restricted until trust is granted via `/trust allow` |
| Show the conversation | The TUI fills the alternate screen: a fixed top bar, a scrolling conversation, and a fixed composer. One clock, the spinner tick, drives every animation and stops when nothing moves. A run of reads, searches, and thoughts folds into one line (`steps.go`); in the quiet view all work does. `/btw` and the changes panel share the place beside the chat (`side.go`, `changes.go`). Answers and the user's words use full colour; actions, looking around, and thoughts use quieter shades, in that order (`toolShade`). Changed code goes through one renderer (`renderDiff`) in the chat and in `/diff`. Each settled entry is rendered once, and only as far back as the reader scrolls, so a frame costs the same in a long chat. One layout (`Model.screen`) positions drawing, the cursor, and mouse clicks |
| Switch chats | `--continue`, `--resume [id]`, `/resume`, `/new`, and deleting the open chat all go through one path that closes the old event stream and subscribes the new chat |
| Submit a prompt | The backend stores an idempotent queued run; the session worker records run start/end around `RuntimeManager.Run` |
| Write during a run | `run.steer` offers the message to the active run only; the turn's inbox takes it while the turn is sure to read it, and the driver adds it before the next step. The TUI keeps every message until the chat shows it as read, so none is lost or sent twice |
| Decide whether to go on | `internal/agent/limits.go` counts steps, cost, and steps that failed completely, and asks through the question service |
| Build a provider request | The agent asks `context.Compiler` to prepare a request, freezes and hashes the exact envelope, resolves pressure, commits the manifest, records the prompt artifact, then calls the provider |
| Reach a context limit | The agent prunes oversized tool output or compacts the oldest safe prefix, appends a surface replacement, and rebuilds from durable state |
| Plan Mode command | `internal/hostexec` parses shell commands via AST; safe inspection tools are permitted, while mutating commands, redirections, or pagers are blocked |
| Execute tool calls | Calls prepare in model order, only `ParallelSafe` bodies overlap, exclusive calls create barriers, and every result commits in model order |
| Mutate a file | Policy and approval checks run before filesystem path locking, hash comparison, checkpointing, and atomic replacement |
| Delegate work | `SubagentManager` creates a child session with immutable scope and a durable FIFO queue; the child receives its own runtime |
| Switch provider or model | The backend verifies configuration before activation; `/model` can refresh configured providers concurrently without exposing credentials |
| Reconnect a client | The client loads a snapshot, subscribes after its cursor, rejects duplicate events, and reloads when the backend returns `RESYNC_REQUIRED` |
| Open a folder twice | `state.OpenDurable` holds a lock on the workspace history; a second process gets `ErrInUse`, and `internal/app` gives it an in-memory store instead |
| Restart Supremo | The workspace journal is replayed, so sessions and their event logs survive; run, turn, step, tool, compaction, interaction, and subagent recovery then close incomplete boundaries without replaying ambiguous side effects |
| Shut down | The backend closes admission, subagents stop, session runtimes cancel and drain, then state closes |

## Core invariants

- The immutable event log is the source of truth; the model-visible session surface is a replayed projection
- Required lifecycle persistence happens before provider and tool side effects
- Every assistant tool call receives one model-visible result, including cancellation and recovery outcomes
- Determinism covers the provider-visible envelope, not trace metadata
- A session serializes its turns; separate sessions and child agents may run concurrently
- Tool parallelism is opt-in and bounded; durable observations remain model-ordered
- Shared-workspace writes rely on filesystem locks and CAS, not agent ownership claims
- Transcript entries are append-only in the TUI; a session reload updates metadata and never replaces streamed text
- Frontends send API intents and render state; they do not mutate core runtime state directly
- Credentials never appear in API responses, durable events, logs, or transcript history

## Detailed architecture

- [Agent core](docs/architecture/agent-core.md)
- [Runtime composition](docs/architecture/runtime-composition.md)
- [Session context and request construction](docs/architecture/session-context.md)
- [Tooling and the tool scheduler](docs/architecture/tooling-and-scheduler.md)
- [Multi-agent architecture](docs/architecture/multi-agent.md)
