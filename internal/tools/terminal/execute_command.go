package terminal

import (
	"context"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AbhaySingh002/supremo/internal/hostexec"
	"github.com/AbhaySingh002/supremo/internal/tools"
)

// ExecuteCommand runs a shell command and returns its output.
// This tool exists because coding agents need to run build scripts, tests,
// package managers, and other terminal commands to validate changes and
// perform development tasks.
// Claude Code and Cursor use this when users ask to run commands or when
// the agent needs to execute build/test steps as part of the solution.
// It is intentionally not a sandbox; the manager requires explicit approval.

type ExecuteCommandInput struct {
	Command     string            `json:"command"`
	Args        []string          `json:"args"`
	Directory   string            `json:"directory"`
	Timeout     int               `json:"timeout"` // timeout in seconds
	Environment map[string]string `json:"environment,omitempty"`
}

type ExecuteCommandOutput struct {
	ExitCode        int    `json:"exit_code"`
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	StdoutTruncated bool   `json:"stdout_truncated,omitempty"`
	StderrTruncated bool   `json:"stderr_truncated,omitempty"`
}

type ExecuteCommand struct{}

const (
	// defaultCommandTimeout fits a typical test suite; 30 seconds cut many off.
	defaultCommandTimeout = 120 * time.Second
	maxCommandTimeout     = 600 * time.Second
)

func (t *ExecuteCommand) Name() string {
	return "execute_command"
}

func (t *ExecuteCommand) Capabilities() tools.CapabilitySet { return tools.CapabilityExecuteProcess }

func (t *ExecuteCommand) Description() string {
	return "Runs a shell command in the workspace and returns its exit code, stdout, and stderr. Use it for git, builds, tests, formatters, and package managers; search with grep and glob instead. " +
		"Pass a full command line as command (pipes, && and redirects work, e.g. `go test ./... 2>&1 | tail -40`), or a program in command plus args. " +
		"Read-only inspection commands run without approval; anything that changes files or runs code may ask the user first. " +
		"The default timeout is 120 seconds (maximum 600); raise timeout for long test suites or builds."
}

func (t *ExecuteCommand) Schema() any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command": map[string]any{
				"type":        "string",
				"description": "A full command line, e.g. `git status --short` or `go test ./internal/... 2>&1 | tail -40`, or a program name when args is set",
			},
			"args": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Optional arguments when command is a single program; omit when command is a full command line",
			},
			"directory": map[string]any{
				"type":        "string",
				"description": "Optional working directory. Omit to run from the workspace root; it must be inside the workspace.",
			},
			"timeout": map[string]any{
				"type":        "integer",
				"description": "Timeout in seconds (default 120, maximum 600)",
			},
			"environment": map[string]any{
				"type":                 "object",
				"additionalProperties": map[string]any{"type": "string"},
				"description":          "Environment variables to add or override for this command",
			},
		},
		"required": []string{"command"},
	}
}

func (t *ExecuteCommand) Execute(ctx context.Context, input any) (*tools.ToolResult, error) {
	// Parse input
	var parsed ExecuteCommandInput
	if err := tools.ParseInput(input, &parsed); err != nil {
		return nil, err
	}

	bin, args, err := hostexec.DecomposeCommand(parsed.Command, parsed.Args)
	if err != nil {
		return tools.BuildToolResult(false, err.Error(), nil), nil
	}

	timeout := defaultCommandTimeout
	if parsed.Timeout > 0 {
		timeout = min(time.Duration(parsed.Timeout)*time.Second, maxCommandTimeout)
	}

	// Create command with context for timeout
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, bin, args...)

	cmd.Dir = tools.Workspace(ctx)
	if cmd.Dir == "" {
		return tools.BuildToolResult(false, "Workspace is required", nil), nil
	}
	if parsed.Directory != "" {
		directory, err := tools.ValidateAndResolvePath(ctx, parsed.Directory)
		if err != nil {
			return tools.BuildToolResult(false, "Working directory must be inside the workspace", nil), nil
		}
		cmd.Dir = directory
	}
	if len(parsed.Environment) > 0 {
		for key, value := range parsed.Environment {
			if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, '\x00') {
				return tools.BuildToolResult(false, "Environment contains an invalid name or value", nil), nil
			}
		}
	}
	cmd.Env = sanitizeEnvironment(cmd.Environ(), parsed.Environment)
	if hostexec.ValidateReadOnlyCommand(parsed.Command, parsed.Args) == nil {
		cmd.Env = append(cmd.Env, hostexec.GitEnvironment()...) // nobody was asked about this command
	}

	// Execute command and capture output
	cmdOutput, err := ExecuteCommandWithOutput(cmdCtx, cmd)
	if err != nil {
		return tools.BuildToolResult(false, "Failed to execute command: "+err.Error(), nil), nil
	}

	exitCode := cmdOutput.ExitCode
	output := diagnoseCommand(bin, args, cmdOutput)
	success := exitCode == 0
	message := "Command executed"
	if cmdOutput.TimedOut {
		message = "Command timed out"
	} else if cmdOutput.Canceled {
		message = "Command canceled"
	} else if exitCode != 0 {
		message = "Command failed with exit code " + strconv.Itoa(exitCode)
	}

	return tools.BuildSerializedToolResult(success, message, output), nil
}

// sanitizeEnvironment strips inherited entries that can hijack non-interactive
// commands, forces pagers to cat, and appends the tool's custom variables.
func sanitizeEnvironment(env []string, custom map[string]string) []string {
	strip := map[string]bool{
		"BASH_ENV": true, "ENV": true, "PROMPT_COMMAND": true,
		"GIT_EXTERNAL_DIFF": true, "LD_PRELOAD": true, "DYLD_INSERT_LIBRARIES": true,
		"PAGER": true, "GIT_PAGER": true,
		"SUPREMO_API_KEY": true, // a build script has no business with it
	}
	var cleaned []string
	for _, entry := range env {
		name := strings.SplitN(entry, "=", 2)[0]
		if !strip[name] {
			cleaned = append(cleaned, entry)
		}
	}
	cleaned = append(cleaned, "PAGER=cat", "GIT_PAGER=cat")
	if len(custom) > 0 {
		keys := make([]string, 0, len(custom))
		for k := range custom {
			if !strip[k] {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			cleaned = append(cleaned, k+"="+custom[k])
		}
	}
	return cleaned
}
