# Tooling and the Tool Scheduler

Supremo has a static in-process tool registry. Each provider request gets a
stable, profile-eligible view of that registry. Visibility and permission are separate:
a visible schema may be called by the model, but the Tool Manager still enforces
the runtime policy before side effects occur.

## Tool routing and dynamic inventory

At startup, internal/app registers each built-in tool with a ToolMetadata
record. Metadata declares its family, capabilities, access level, side effect,
supported modes, approval requirement, inspection behavior, and ParallelSafe
status. The registry validates this into a ToolDescriptor and builds a
deterministic catalog.

Tools carry their own self-describing JSON schemas and operational guidelines.
Rather than hardcoding tool names into static prompt templates, the active tool
inventory and usage rules are derived dynamically from the registry for each request.

For a request, the context compiler exposes every descriptor allowed by the
active mode and existing plan/read-only restrictions. The context budget may
still omit schemas when necessary, and the selected candidates and rejections
remain recorded in the context manifest. Planning and audit receive only local,
read-only inspection tools; side-answer requests receive none.

`hostexec.ValidateReadOnlyCommand` parses a command line with `mvdan.cc/sh/v3/syntax`
and accepts only allowlisted binaries, subcommands, and flags (for example `rg`, `find`
without `-exec`, `git status/diff/log/show`, `cat`, `sed -n 'A,Bp'`). It rejects
interpreters, package managers, environment assignments, expansions, file redirection,
and nested shells that fail the same check. In Plan Mode, `tools.Manager` requires every
`execute_command` to pass it and fails closed; in every mode, a command that passes runs
without approval and in parallel. The validator is a usability layer, not a sandbox.

`grep` and `glob` search file contents and names directly: read-only, parallel-safe,
paginated, and respecting `.gitignore` through `git ls-files` in a repository.

External research tools include `web_search` (zero-API DuckDuckGo discovery) and
`web_fetch` (article extraction converted to Markdown via Mozilla Readability).
Both enforce strict SSRF guards, private IP blocking, and NAT64 IPv6 prefix translation.

The chosen ActiveTools list is both the provider schema list and the
prompt-scoped execution allowlist. A fabricated or no-longer-visible name is
denied before argument validation, approval, or execution.

## Execution policy

Before a tool body runs, the Manager checks the active allowlist, schema,
research/read-only restrictions, dry-run mode, and approval policy. Mutating
filesystem tools also enforce trusted read-before-mutate observations, path
locking, on-disk hash comparison, atomic writes, and optional checkpoints.
This is what protects shared workspace writes made by independent agents.

The three approval modes are session-scoped:

| Mode | Effect |
| --- | --- |
| strict | Every tool marked RequiresApproval waits for a decision. |
| batman | Most marked mutations wait; ordinary file changes run, while dependency-manifest changes still wait. |
| superman | Marked tools run without an approval pause. |

An approved call can use the original input, an edited and revalidated input,
or a durable denial. A session has its own pending approval, so an approval for
one session cannot release another session's mutation.

## Bounded parallel scheduling

The scheduler receives tool calls in model order and uses three stages:

~~~text
prepare in model order
  persist tool/call → run BeforeTool hooks → resolve cached or blocked calls

dispatch
  overlap only consecutive ParallelSafe bodies, at most four at once

commit in model order
  persist tool result → run AfterTool hooks → observe context → apply control
~~~

ParallelSafe defaults to false. Supremo marks only proven reentrant work safe,
such as file inspection, `glob`, `grep`, web fetch, and selected delegation
calls. Workspace mutations, commands, approvals, interaction, plan/todo
transitions, and unknown tools remain exclusive.

An exclusive call is a barrier: it waits for the earlier safe pool to drain and
finishes before later calls begin. A later fast read may finish physically
first, but its result, hooks, and context observation wait until earlier calls
commit. The next provider Step therefore always sees tool results in the
model's order.

On cancellation, the scheduler stops replenishing its pool, drains work that
already started, and writes causal cancelled results for unstarted calls. A
lifecycle persistence failure stops new dispatch. A recoverable tool failure
stops later groups without abandoning already-running safe calls.

## Error resilience and observation encapsulation

To prevent agent turn aborts on recoverable issues (such as transient network
timeouts, non-existent URLs, or DNS resolution blocks), raw execution errors are
encapsulated as recoverable tool observation results with structured JSON payloads
(`success: false`, error details, and recovery hints). This feeds the error back to
the language model within the normal transcript flow, enabling it to adjust its
arguments or choose an alternative strategy without failing the user's turn.

## Related

- [Agent Core](agent-core.md)
- [Session Context and Request Construction](session-context.md)
- [Multi-Agent Architecture](multi-agent.md)
