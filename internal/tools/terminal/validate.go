package terminal

import (
	"fmt"
	"strings"

	"github.com/AbhaySingh002/supremo/internal/hostexec"
	"mvdan.cc/sh/v3/syntax"
)

var allowedBinaries = map[string]bool{
	// Search & discovery
	"grep": true, "egrep": true, "fgrep": true, "rgrep": true, "rg": true, "ag": true, "ack": true,
	"find": true, "fd": true, "which": true, "whereis": true, "type": true, "file": true,
	// Directory & file inspection
	"ls": true, "dir": true, "stat": true, "pwd": true,
	"cat": true, "head": true, "tail": true, "wc": true,
	"diff": true, "cmp": true,
	// Text transformation / filter pipelines (non-mutating when not redirected)
	"sort": true, "uniq": true, "cut": true, "awk": true, "sed": true, "tr": true, "column": true, "jq": true,
	"xargs": true,
	// Toolchains & runtime inspection
	"git": true, "go": true, "node": true, "npm": true, "pnpm": true, "yarn": true, "python": true, "python3": true,
	// Shells & builtins
	"bash": true, "sh": true, "zsh": true,
	"echo": true, "printf": true, "true": true, "false": true, "test": true, "[": true,
}

var blockedPagers = map[string]bool{
	"less": true, "more": true, "vim": true, "vi": true, "nano": true, "emacs": true,
	"top": true, "htop": true, "man": true,
}

var mutatingGitSubcommands = map[string]bool{
	"add": true, "commit": true, "push": true, "pull": true, "merge": true, "rebase": true,
	"checkout": true, "switch": true, "reset": true, "clean": true, "cherry-pick": true,
	"revert": true, "rm": true, "mv": true, "apply": true, "clone": true, "init": true, "restore": true,
}

var mutatingGoSubcommands = map[string]bool{
	"build": true, "install": true, "get": true, "clean": true, "generate": true,
}

// ValidateReadOnlyCommand verifies that a shell command does not mutate the workspace
// (does not create, edit, remove, or truncate files or folders) using a formal AST parser.
func ValidateReadOnlyCommand(command string, args []string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return fmt.Errorf("command cannot be empty")
	}

	base := hostexec.BaseCommandName(command)

	// Case 1: Shell wrapper (bash, sh, zsh) with -c script
	if (base == "bash" || base == "sh" || base == "zsh") && len(args) >= 2 && args[0] == "-c" {
		script := args[1]
		return validateScriptAST(script)
	}

	// Case 2: Interactive shell without script (would block non-interactively)
	if base == "bash" || base == "sh" || base == "zsh" {
		return fmt.Errorf("interactive shell %q without -c script is forbidden in Plan Mode", command)
	}

	// Case 3: Direct command or command with args
	fullCmd := hostexec.QuoteArgs(command, args)
	return validateScriptAST(fullCmd)
}

func validateScriptAST(script string) error {
	parser := syntax.NewParser(syntax.Variant(syntax.LangBash))
	file, err := parser.Parse(strings.NewReader(script), "")
	if err != nil {
		return fmt.Errorf("invalid shell syntax: %w", err)
	}

	var walkErr error
	syntax.Walk(file, func(node syntax.Node) bool {
		if walkErr != nil {
			return false
		}
		if node == nil {
			return true
		}

		switch n := node.(type) {
		case *syntax.CmdSubst:
			walkErr = fmt.Errorf("command substitution ($( ... ) or ` ... `) is forbidden in Plan Mode")
			return false

		case *syntax.Redirect:
			if err := checkRedirect(n); err != nil {
				walkErr = err
				return false
			}

		case *syntax.CallExpr:
			if err := checkCallExpr(n); err != nil {
				walkErr = err
				return false
			}
		}

		return true
	})

	return walkErr
}

func checkRedirect(r *syntax.Redirect) error {
	op := r.Op.String()
	// Output and append redirections (> or >> or &> or >| or <>)
	if strings.Contains(op, ">") || strings.Contains(op, "<>") {
		target, ok := hostexec.WordString(r.Word)
		if !ok || target != "/dev/null" {
			return fmt.Errorf("file redirection %q is forbidden in Plan Mode: only /dev/null is permitted", op)
		}
	}
	return nil
}

func checkCallExpr(call *syntax.CallExpr) error {
	if len(call.Args) == 0 {
		return nil
	}

	binRaw, ok := hostexec.WordString(call.Args[0])
	if !ok || binRaw == "" {
		return fmt.Errorf("dynamic command invocation is forbidden in Plan Mode")
	}

	bin := hostexec.BaseCommandName(binRaw)

	if blockedPagers[bin] {
		return fmt.Errorf("interactive command %q is forbidden in Plan Mode as it would hang non-interactively", bin)
	}

	if !allowedBinaries[bin] {
		return fmt.Errorf("command %q is not permitted in Plan Mode: only read-only inspection commands are allowed", bin)
	}

	argWords := call.Args[1:]
	var args []string
	for _, a := range argWords {
		str, _ := hostexec.WordString(a)
		args = append(args, str)
	}

	switch bin {
	case "find", "fd":
		for _, arg := range args {
			switch arg {
			case "-exec", "-execdir", "-ok", "-okdir", "-delete":
				return fmt.Errorf("find with mutating flag %q is forbidden in Plan Mode", arg)
			}
		}

	case "git":
		// Find first non-flag argument (subcommand)
		var subcmd string
		for _, arg := range args {
			if !strings.HasPrefix(arg, "-") {
				subcmd = arg
				break
			}
		}
		if mutatingGitSubcommands[subcmd] {
			return fmt.Errorf("git %s is forbidden in Plan Mode: mutating git operations are not allowed during planning", subcmd)
		}
		if subcmd == "branch" {
			for _, arg := range args {
				if arg == "-d" || arg == "-D" || arg == "-m" || arg == "-M" {
					return fmt.Errorf("git branch modification (%s) is forbidden in Plan Mode", arg)
				}
			}
		}
		if subcmd == "tag" {
			for _, arg := range args {
				if arg == "-d" || arg == "--delete" {
					return fmt.Errorf("git tag deletion (%s) is forbidden in Plan Mode", arg)
				}
			}
		}
		if subcmd == "stash" {
			for _, arg := range args {
				if arg == "drop" || arg == "pop" || arg == "clear" {
					return fmt.Errorf("git stash %s is forbidden in Plan Mode", arg)
				}
			}
		}

	case "go":
		var subcmd string
		for _, arg := range args {
			if !strings.HasPrefix(arg, "-") {
				subcmd = arg
				break
			}
		}
		if mutatingGoSubcommands[subcmd] {
			return fmt.Errorf("go %s is forbidden in Plan Mode: mutating go commands are not allowed during planning", subcmd)
		}
		if subcmd == "mod" {
			for _, arg := range args {
				if arg == "tidy" || arg == "init" || arg == "edit" {
					return fmt.Errorf("go mod %s is forbidden in Plan Mode", arg)
				}
			}
		}

	case "sed":
		for _, arg := range args {
			if arg == "-i" || strings.HasPrefix(arg, "-i") || strings.HasPrefix(arg, "--in-place") {
				return fmt.Errorf("sed in-place editing (%s) is forbidden in Plan Mode", arg)
			}
		}

	case "xargs":
		// Check command invoked by xargs
		for _, arg := range args {
			if !strings.HasPrefix(arg, "-") && arg != "" {
				subBin := hostexec.BaseCommandName(arg)
				if !allowedBinaries[subBin] || blockedPagers[subBin] {
					return fmt.Errorf("xargs invoking %q is forbidden in Plan Mode", subBin)
				}
				break
			}
		}
	}

	return nil
}
