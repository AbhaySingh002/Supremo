// Package commands owns the stable slash-command vocabulary. It deliberately
// parses only: frontends decide whether an intent is local or sent to the
// transport-neutral backend API.
package commands

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/AbhaySingh002/supremo/internal/hostexec"
)

type Kind string

const (
	Help                Kind = "help"
	Clear               Kind = "clear"
	Reset               Kind = "reset"
	InitializeWorkspace Kind = "initialize_workspace"
	Krypton             Kind = "krypton"
	Session             Kind = "session"
	NewSession          Kind = "new_session"
	DeleteSession       Kind = "delete_session"
	RenameSession       Kind = "rename_session"
	Plan                Kind = "plan"
	Tasks               Kind = "tasks"
	UX                  Kind = "ux"
	SideQuestion        Kind = "side_question"

	Approve      Kind = "approve"
	Deny         Kind = "deny"
	DryRun       Kind = "dry_run"
	ApprovalMode Kind = "approval_mode"
	Copy         Kind = "copy"
	Export       Kind = "export"
	Diff         Kind = "diff"
	Changes      Kind = "changes"
	Find         Kind = "find"
	Quiet        Kind = "quiet"
	Cancel       Kind = "cancel"
	Tools        Kind = "tools"
	Activity     Kind = "activity"
	Doctor       Kind = "doctor"
	Exit         Kind = "exit"
	Auth         Kind = "auth"
	Provider     Kind = "provider"
	Endpoint     Kind = "endpoint"
	Models       Kind = "models"
	Usage        Kind = "usage"
	Model        Kind = "model"
	Config       Kind = "config"
	Context      Kind = "context"
	Trust        Kind = "trust"
	Browser      Kind = "browser"
)

// Intent is a validated command request. Value carries a canonical alias
// value such as an approval mode; Args retains user-authored arguments.
type Intent struct {
	Kind    Kind
	Command string
	Value   string
	Args    []string
}

type Command struct {
	Name        string
	Description string
	kind        Kind
	value       string
	validate    func([]string) error
}

type Registry struct{ commands map[string]Command }

func NewRegistry() *Registry {
	r := &Registry{commands: make(map[string]Command)}
	for _, command := range standardCommands() {
		r.commands[command.Name] = command
	}
	return r
}

func (r *Registry) List() []Command {
	items := make([]Command, 0, len(r.commands))
	for _, command := range r.commands {
		items = append(items, command)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items
}

func (r *Registry) Parse(input string) (Intent, bool, error) {
	if !strings.HasPrefix(strings.TrimSpace(input), "/") {
		return Intent{}, false, nil
	}
	parts := hostexec.SplitWords(input)
	if len(parts) == 0 {
		return Intent{}, false, nil
	}
	command, ok := r.commands[parts[0]]
	if !ok {
		return Intent{}, true, fmt.Errorf("unknown command %s", parts[0])
	}
	args := append([]string(nil), parts[1:]...)
	if command.validate != nil {
		if err := command.validate(args); err != nil {
			return Intent{}, true, fmt.Errorf("usage: %s", strings.TrimSpace(command.Name+" "+err.Error()))
		}
	}
	return Intent{Kind: command.kind, Command: command.Name, Value: command.value, Args: args}, true, nil
}

func standardCommands() []Command {
	return []Command{
		cmd("/help", "Show keyboard shortcuts", Help, none),
		cmd("/clear", "Clear current conversation", Clear, none),
		cmd("/reset", "Reset agent state", Reset, none),
		cmd("/init", "Create local workspace memory", InitializeWorkspace, none),
		cmd("/krypton", "Delete every chat and all Supremo data of this folder", Krypton, none),
		cmd("/session", "Open or manage chat sessions", Session, sessionArgs),
		cmd("/resume", "Pick up an earlier chat", Session, resumeArgs),
		cmd("/new", "Start a new blank chat session", NewSession, none),
		cmd("/delete-session", "Choose a chat to delete", DeleteSession, none),
		cmd("/rename-session", "Rename the current chat session", RenameSession, between(1, 99, "<name>")),
		cmd("/plan", "Toggle Plan Mode or start a planning turn", Plan, nil),
		cmd("/tasks", "Show the checklist, queue, subagents, and Plan Mode", Tasks, none),
		cmd("/ux", "Show or toggle agent UX features", UX, uxArgs),
		cmd("/btw", "Ask a quick question beside the chat, even during a run", SideQuestion, nil),

		cmd("/approve", "Approve the pending tool call", Approve, none),
		cmd("/deny", "Deny the pending tool call", Deny, nil),
		cmd("/dry-run", "Toggle dry run for mutating tools", DryRun, none),
		cmd("/mode", "View, cycle, or set approval mode", ApprovalMode, modeArgs),
		alias("/strict", "Ask before changes and commands run", ApprovalMode, "strict"),
		alias("/batman", "Approve routine work; ask for risky changes", ApprovalMode, "batman"),
		alias("/superman", "Approve every tool automatically", ApprovalMode, "superman"),
		cmd("/copy", "Copy the last assistant response", Copy, none),
		cmd("/export", "Export the chat to Markdown", Export, between(0, 1, "[file]")),
		cmd("/diff", "Inspect workspace uncommitted changes", Diff, none),
		cmd("/changes", "Show or hide this chat's edits beside the chat", Changes, none),
		cmd("/find", "Find a word in this chat", Find, nil),
		cmd("/quiet", "Show only questions, answers, and one line of work", Quiet, none),
		cmd("/cancel", "Cancel the active run or Plan Mode", Cancel, none),
		cmd("/tools", "List tools and approval policies", Tools, none),
		cmd("/activity", "Show recent tool activity", Activity, none),
		cmd("/doctor", "Check local setup without provider calls", Doctor, none),
		alias("/debug", "Check local setup and diagnostics", Doctor, ""),
		cmd("/exit", "Exit Supremo", Exit, none),
		cmd("/auth", "Enter the active provider API key securely", Auth, none),
		cmd("/provider", "Choose a provider or add a custom OpenAI-compatible endpoint", Provider, between(1, 2, "<name> [endpoint]")),
		cmd("/endpoint", "Set the active provider endpoint", Endpoint, between(1, 1, "<url>")),
		cmd("/models", "Alias for the unified model picker", Models, optionalRefresh),
		cmd("/usage", "Show runtime usage and account credits", Usage, optionalRefresh),
		cmd("/model", "Refresh and choose across configured providers", Model, between(0, 1, "[model-id]")),
		cmd("/config", "View or reload the configuration", Config, configArgs),
		cmd("/context", "Show how full the model's context is", Context, contextArgs),
		cmd("/trust", "View or grant workspace trust", Trust, trustArgs),
		cmd("/browser", "Turn web access on or off, or add the Obscura browser", Browser, browserArgs),
	}
}

func cmd(name, description string, kind Kind, validate func([]string) error) Command {
	return Command{Name: name, Description: description, kind: kind, validate: validate}
}

func alias(name, description string, kind Kind, value string) Command {
	return Command{Name: name, Description: description, kind: kind, value: value, validate: none}
}

func none(args []string) error { return between(0, 0, "")(args) }

// between accepts a number of arguments; usage describes them when it does not.
func between(minimum, maximum int, usage string) func([]string) error {
	return func(args []string) error {
		if len(args) < minimum || len(args) > maximum {
			return errors.New(usage)
		}
		return nil
	}
}

func sessionArgs(args []string) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "list" || args[0] == "current" || args[0] == "new") || len(args) == 2 && (args[0] == "new" || args[0] == "switch") {
		return nil
	}
	return errors.New("[list|current|new [id]|switch <id>]")
}

func resumeArgs(args []string) error {
	if len(args) <= 1 {
		return nil
	}
	return errors.New("[session-id]")
}

func uxArgs(args []string) error {
	if len(args) == 0 || len(args) == 1 && args[0] == "status" {
		return nil
	}
	if len(args) == 2 && (args[0] == "checklist" || args[0] == "retry") && (args[1] == "on" || args[1] == "off") {
		return nil
	}
	return errors.New("[status|checklist on|off|retry on|off]")
}

func modeArgs(args []string) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "strict" || args[0] == "changes" || args[0] == "batman" || args[0] == "risky" || args[0] == "superman" || args[0] == "auto") {
		return nil
	}
	return errors.New("[strict|batman|superman]")
}

func optionalRefresh(args []string) error {
	if len(args) == 0 || len(args) == 1 && args[0] == "refresh" {
		return nil
	}
	return errors.New("[refresh]")
}

func configArgs(args []string) error {
	if len(args) == 0 || len(args) == 1 && args[0] == "reload" {
		return nil
	}
	return errors.New("[reload]")
}

func contextArgs(args []string) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "status" || args[0] == "show") {
		return nil
	}
	return errors.New("[status|show]")
}

func trustArgs(args []string) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "allow" || args[0] == "yes" || args[0] == "grant" || args[0] == "status") {
		return nil
	}
	return errors.New("[allow|status]")
}

func browserArgs(args []string) error {
	if len(args) == 0 {
		return nil
	}
	if len(args) == 1 {
		switch args[0] {
		case "on", "off", "download", "upgrade", "remove":
			return nil
		}
	}
	return errors.New("[on|off|download|upgrade|remove]")
}
