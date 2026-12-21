package hostexec

import (
	"fmt"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// ValidateReadOnlyCommand reports whether a command line only inspects the
// workspace. It parses the command with a shell AST and accepts only
// allowlisted binaries, subcommands, and flags; anything it cannot prove
// read-only is rejected. It is a usability layer for Plan Mode and read-only
// scopes, not a sandbox.
func ValidateReadOnlyCommand(command string, args []string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return fmt.Errorf("command cannot be empty")
	}
	if len(args) == 0 && strings.ContainsAny(command, " \t\n;|&<>()$`") {
		return validateScript(command, 0)
	}
	return validateScript(QuoteArgs(command, args), 0)
}

const maxShellNesting = 3

// inspectionBinaries only read their inputs and have no flag that writes
// files or runs other programs.
var inspectionBinaries = map[string]bool{
	"grep": true, "egrep": true, "fgrep": true,
	"ls": true, "stat": true, "pwd": true, "cat": true, "head": true, "tail": true, "wc": true,
	"diff": true, "cmp": true, "uniq": true, "cut": true, "tr": true, "column": true, "jq": true,
	"which": true, "whereis": true, "type": true, "basename": true, "dirname": true,
	"realpath": true, "readlink": true, "du": true, "nl": true,
	"echo": true, "printf": true, "true": true, "false": true, "test": true, "[": true, "cd": true,
}

var interactiveBinaries = map[string]bool{
	"less": true, "more": true, "vim": true, "vi": true, "nano": true, "emacs": true,
	"top": true, "htop": true, "man": true,
}

// readOnlyGitSubcommands may still carry flags that are checked separately.
var readOnlyGitSubcommands = map[string]bool{
	"status": true, "diff": true, "log": true, "show": true, "ls-files": true, "ls-tree": true,
	"blame": true, "grep": true, "rev-parse": true, "describe": true, "shortlog": true,
	"cat-file": true, "branch": true, "tag": true, "remote": true, "reflog": true, "stash": true,
	"config": true, "merge-base": true, "for-each-ref": true, "show-ref": true, "name-rev": true,
	"count-objects": true, "rev-list": true, "whatchanged": true, "version": true, "help": true,
}

// readOnlyGoSubcommands excludes vet, test, and build: they compile code
// (cgo can run a C compiler), which is more than inspection.
var readOnlyGoSubcommands = map[string]bool{
	"list": true, "doc": true, "version": true, "env": true, "help": true, "mod": true,
}

var sedPrintScript = regexp.MustCompile(`^\s*(\d+|\$)?\s*(,\s*(\d+|\$)\s*)?p\s*$`)

func validateScript(script string, depth int) error {
	if depth > maxShellNesting {
		return fmt.Errorf("shell nesting deeper than %d levels is not allowed", maxShellNesting)
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return fmt.Errorf("invalid shell syntax: %w", err)
	}
	var walkErr error
	syntax.Walk(file, func(node syntax.Node) bool {
		if walkErr != nil {
			return false
		}
		switch n := node.(type) {
		case *syntax.CmdSubst:
			walkErr = fmt.Errorf("command substitution ($(...) or `...`) is not allowed")
		case *syntax.ProcSubst:
			if n.Op == syntax.CmdOut {
				walkErr = fmt.Errorf("output process substitution >(...) is not allowed")
			}
		case *syntax.FuncDecl:
			walkErr = fmt.Errorf("function definitions are not allowed")
		case *syntax.DeclClause:
			walkErr = fmt.Errorf("%s is not allowed", n.Variant.Value)
		case *syntax.Redirect:
			walkErr = checkRedirect(n)
		case *syntax.CallExpr:
			walkErr = checkCall(n, depth)
		}
		return walkErr == nil
	})
	return walkErr
}

func checkRedirect(r *syntax.Redirect) error {
	op := r.Op.String()
	if !strings.Contains(op, ">") {
		return nil
	}
	target, ok := WordString(r.Word)
	if !ok {
		return fmt.Errorf("redirection to a dynamic target is not allowed")
	}
	// Duplicating a descriptor (2>&1, >&2) or closing one writes no file.
	if (r.Op == syntax.DplOut) && (target == "-" || isDigits(target)) {
		return nil
	}
	if target == "/dev/null" {
		return nil
	}
	return fmt.Errorf("file redirection %q is not allowed: only /dev/null and descriptor duplication are permitted", op)
}

func checkCall(call *syntax.CallExpr, depth int) error {
	if len(call.Assigns) > 0 {
		return fmt.Errorf("environment or variable assignments are not allowed")
	}
	if len(call.Args) == 0 {
		return nil
	}
	words := make([]string, 0, len(call.Args))
	for i, word := range call.Args {
		value, ok := WordString(word)
		if !ok {
			if i == 0 {
				return fmt.Errorf("dynamic command names are not allowed")
			}
			return fmt.Errorf("argument %d uses a shell expansion; only literal arguments are allowed", i)
		}
		words = append(words, value)
	}
	return checkArgv(words, depth)
}

// checkArgv validates one simple command given as literal words.
func checkArgv(words []string, depth int) error {
	bin := BaseCommandName(words[0])
	args := words[1:]
	switch {
	case interactiveBinaries[bin]:
		return fmt.Errorf("interactive command %q would hang without a terminal", bin)
	case inspectionBinaries[bin]:
		return nil
	}
	switch bin {
	case "bash", "sh", "zsh":
		if len(args) == 2 && args[0] == "-c" {
			return validateScript(args[1], depth+1)
		}
		return fmt.Errorf("%s is only allowed as %s -c 'script'", bin, bin)
	case "find":
		return rejectFlags(bin, args, "-exec", "-execdir", "-ok", "-okdir", "-delete",
			"-fprint", "-fprint0", "-fprintf", "-fls")
	case "rg":
		return rejectFlags(bin, args, "--pre")
	case "ag", "ack":
		return rejectFlags(bin, args, "--pager")
	case "fd", "fdfind":
		return rejectFlags(bin, args, "-x", "--exec", "-X", "--exec-batch")
	case "sort":
		for _, arg := range args {
			if arg == "-o" || strings.HasPrefix(arg, "--output") || (strings.HasPrefix(arg, "-o") && !strings.HasPrefix(arg, "--")) {
				return fmt.Errorf("sort %s writes a file", arg)
			}
		}
		return nil
	case "sed":
		return checkSed(args)
	case "xargs":
		return checkXargs(args, depth)
	case "git":
		return checkGit(args)
	case "go":
		return checkGo(args)
	}
	return fmt.Errorf("command %q is not on the read-only allowlist", bin)
}

func rejectFlags(bin string, args []string, flags ...string) error {
	for _, arg := range args {
		for _, flag := range flags {
			if arg == flag || strings.HasPrefix(arg, flag+"=") {
				return fmt.Errorf("%s %s can modify files or run other programs", bin, arg)
			}
		}
	}
	return nil
}

// checkSed allows only `sed -n 'Np'` / `sed -n 'N,Mp'` style printing; sed
// scripts can otherwise write (w) or execute (e) and edit in place (-i).
func checkSed(args []string) error {
	sawScript := false
	for _, arg := range args {
		switch {
		case arg == "-n" || arg == "--quiet" || arg == "--silent":
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("sed flag %s is not allowed; use sed -n 'START,ENDp' FILE", arg)
		case !sawScript:
			if !sedPrintScript.MatchString(arg) {
				return fmt.Errorf("sed script %q is not allowed; only line-range printing like '1,20p' is permitted", arg)
			}
			sawScript = true
		}
	}
	return nil
}

// xargs flags that consume the next argument.
var xargsValueFlags = map[string]bool{
	"-I": true, "-n": true, "-P": true, "-L": true, "-s": true, "-d": true, "-E": true, "-a": true,
}

func checkXargs(args []string, depth int) error {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if xargsValueFlags[arg] {
			i++
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if err := checkArgv(args[i:], depth); err != nil {
			return fmt.Errorf("xargs command: %w", err)
		}
		return nil
	}
	return nil
}

func checkGit(args []string) error {
	i := 0
	for ; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-C":
			i++
		case arg == "--no-pager" || arg == "-P" || arg == "--no-optional-locks":
		case arg == "-c" || strings.HasPrefix(arg, "--config-env") || strings.HasPrefix(arg, "--exec-path"):
			return fmt.Errorf("git %s can change configuration and run programs", arg)
		case strings.HasPrefix(arg, "-"):
			// Other global options (--git-dir=, --work-tree=, --bare) select a repository.
		default:
			return checkGitSubcommand(arg, args[i+1:])
		}
	}
	return nil
}

func checkGitSubcommand(sub string, args []string) error {
	if !readOnlyGitSubcommands[sub] {
		return fmt.Errorf("git %s is not allowed: only read-only git subcommands are permitted", sub)
	}
	if err := rejectFlags("git "+sub, args, "--output", "--ext-diff", "-O", "--open-files-in-pager"); err != nil {
		return err
	}
	positional := 0
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			positional++
		}
	}
	listing := hasAny(args, "-l", "--list")
	switch sub {
	case "branch", "tag":
		for _, arg := range args {
			switch arg {
			case "-d", "-D", "--delete", "-m", "-M", "--move", "-c", "-C", "--copy", "-f", "--force",
				"-u", "--set-upstream-to", "--unset-upstream", "--edit-description", "-a", "-s", "-e":
				if sub == "branch" && (arg == "-a" || arg == "-s" || arg == "-e") {
					continue
				}
				return fmt.Errorf("git %s %s modifies refs", sub, arg)
			}
		}
		if positional > 0 && !listing && !hasAny(args, "--contains", "--merged", "--no-merged", "--points-at") {
			return fmt.Errorf("git %s with a name creates a ref; use --list to filter", sub)
		}
	case "stash":
		if len(args) == 0 || (args[0] != "list" && args[0] != "show") {
			return fmt.Errorf("only git stash list and git stash show are allowed")
		}
	case "config":
		if !hasAny(args, "--get", "--get-all", "--get-regexp", "--list", "-l") {
			return fmt.Errorf("git config is only allowed with --get, --get-all, --get-regexp, or --list")
		}
	case "remote":
		if positional > 0 && args[firstPositional(args)] != "get-url" {
			return fmt.Errorf("only git remote, git remote -v, and git remote get-url are allowed")
		}
	case "reflog":
		if positional > 0 && args[firstPositional(args)] != "show" {
			return fmt.Errorf("only git reflog and git reflog show are allowed")
		}
	}
	return nil
}

func checkGo(args []string) error {
	i := 0
	for ; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		if args[i] == "-C" {
			i++
		}
	}
	if i >= len(args) {
		return nil
	}
	sub, rest := args[i], args[i+1:]
	if !readOnlyGoSubcommands[sub] {
		return fmt.Errorf("go %s is not allowed: it builds, runs, or rewrites code", sub)
	}
	for _, arg := range rest {
		for _, flag := range []string{"-toolexec", "-vettool", "-exec", "-overlay", "-modfile", "-w", "-u"} {
			if arg == flag || strings.HasPrefix(arg, flag+"=") {
				return fmt.Errorf("go %s %s can run programs or change settings", sub, arg)
			}
		}
	}
	if sub == "mod" && (len(rest) == 0 || (rest[0] != "graph" && rest[0] != "why")) {
		return fmt.Errorf("only go mod graph and go mod why are allowed")
	}
	return nil
}

func hasAny(args []string, flags ...string) bool {
	for _, arg := range args {
		for _, flag := range flags {
			if arg == flag {
				return true
			}
		}
	}
	return false
}

func firstPositional(args []string) int {
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			return i
		}
	}
	return -1
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
