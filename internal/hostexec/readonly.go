package hostexec

import (
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

// ValidateReadOnlyCommand reports whether a command line only inspects files.
// What it accepts runs without asking the user, so it parses the line with a
// shell AST and accepts only programs, subcommands, and flags it knows;
// anything else is rejected. It is not a sandbox. NamedPaths tells which files
// an accepted command names.
func ValidateReadOnlyCommand(command string, args []string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return fmt.Errorf("command cannot be empty")
	}
	if runtime.GOOS == "windows" {
		// cmd.exe reads a line differently from the shell parser used here.
		if _, shellArgs, err := DecomposeCommand(command, args); err != nil || len(shellArgs) > 0 && shellArgs[0] == "/C" {
			return fmt.Errorf("only a single command without pipes or redirects is allowed on Windows")
		}
	}
	return validateScript(commandScript(command, args), 0)
}

// commandScript is the shell text that a command and its args stand for.
func commandScript(command string, args []string) string {
	if len(args) == 0 && strings.ContainsAny(command, " \t\n;|&<>()$`") {
		return command
	}
	return QuoteArgs(command, args)
}

const maxShellNesting = 3

// inspectionBinaries only read their inputs, whatever their flags are.
var inspectionBinaries = map[string]bool{
	"grep": true, "egrep": true, "fgrep": true,
	"ls": true, "stat": true, "pwd": true, "cat": true, "head": true, "tail": true, "wc": true,
	"diff": true, "cmp": true, "cut": true, "tr": true, "column": true,
	"which": true, "whereis": true, "type": true, "basename": true, "dirname": true,
	"realpath": true, "readlink": true, "du": true, "nl": true,
	"echo": true, "printf": true, "true": true, "false": true, "test": true, "[": true, "cd": true,
}

var interactiveBinaries = map[string]bool{
	"less": true, "more": true, "vim": true, "vi": true, "nano": true, "emacs": true,
	"top": true, "htop": true, "man": true,
}

// flagRule lists what a program may be given: these long flags, and any short
// flag except the refused letters. Short flags can be joined (-Hx), so a
// refused letter is refused anywhere in the group.
type flagRule struct {
	long    string
	refused string
}

var flagRules = map[string]flagRule{
	// Refused: -L follows links out of the workspace.
	"rg": {refused: "L", long: "files files-with-matches files-without-match count count-matches line-number no-line-number ignore-case smart-case case-sensitive " +
		"fixed-strings word-regexp line-regexp regexp glob iglob type type-not type-list hidden no-ignore no-ignore-vcs max-count max-depth max-filesize " +
		"after-context before-context context only-matching multiline multiline-dotall pcre2 json sort sortr color heading no-heading with-filename no-filename " +
		"invert-match column trim replace stats text null passthru vimgrep unrestricted no-messages max-columns quiet version help"},
	// Refused: -x and -X run a program, -l runs ls, -L follows links.
	"fd": {refused: "xXlL", long: "type extension hidden no-ignore no-ignore-vcs glob fixed-strings full-path max-depth min-depth exact-depth exclude absolute-path " +
		"ignore-case case-sensitive size changed-within changed-before color max-results strip-cwd-prefix print0 version help"},
	// Refused: -o writes a file, -T chooses where temporary files go.
	"sort": {refused: "oT", long: "reverse unique numeric-sort general-numeric-sort human-numeric-sort month-sort version-sort dictionary-order ignore-case " +
		"ignore-leading-blanks key field-separator stable check zero-terminated version help"},
	// Refused: -f reads a program from a file, -L loads modules.
	"jq": {refused: "fL", long: "null-input raw-input raw-output join-output compact-output slurp sort-keys exit-status tab indent arg argjson args jsonargs color-output monochrome-output version help"},
}

func checkFlags(bin string, args []string, rule flagRule) error {
	for _, arg := range args {
		if arg == "--" {
			return nil
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, isLong := strings.CutPrefix(arg, "--")
		if isLong {
			name, _, _ = strings.Cut(name, "=")
			if !slices.Contains(strings.Fields(rule.long), name) {
				return fmt.Errorf("%s --%s is not on the read-only allowlist", bin, name)
			}
		} else if strings.ContainsAny(arg, rule.refused) {
			return fmt.Errorf("%s %s can write files, run programs, or leave the workspace", bin, arg)
		}
	}
	return nil
}

// jq can print the environment and load files from inside its program.
var jqReaches = regexp.MustCompile(`\b(env|ENV|import|include)\b`)

// readOnlyGitSubcommands may still carry flags that are checked separately.
var readOnlyGitSubcommands = map[string]bool{
	"status": true, "diff": true, "log": true, "show": true, "ls-files": true, "ls-tree": true,
	"blame": true, "grep": true, "rev-parse": true, "describe": true, "shortlog": true,
	"cat-file": true, "branch": true, "tag": true, "remote": true, "reflog": true, "stash": true,
	"config": true, "merge-base": true, "for-each-ref": true, "show-ref": true, "name-rev": true,
	"count-objects": true, "rev-list": true, "whatchanged": true, "version": true,
}

// readOnlyGoFlags maps the allowed go subcommands to their allowed flags. vet,
// test, and build are missing: they compile code (cgo can run a C compiler),
// which is more than inspection.
var readOnlyGoFlags = map[string]string{
	"list": "m f json deps test e find versions retracted", "doc": "all src u c cmd short", "version": "m v",
	"env": "json changed", "help": "", "mod": "m vendor",
}

var sedPrintScript = regexp.MustCompile(`^\s*(\d+|\$)?\s*(,\s*(\d+|\$)\s*)?p\s*$`)

// scriptCall is one simple command as the shell would run it, without file
// name patterns being filled in.
type scriptCall struct {
	words   []string
	pattern bool     // an argument starts with *, ?, or [, so a file name could pose as a flag
	input   []string // the command that pipes into this one
}

// readScript returns a script's commands and the files it reads with <. It
// rejects everything whose meaning is not fixed by the text alone.
func readScript(script string) (calls []scriptCall, inputs []string, err error) {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return nil, nil, fmt.Errorf("invalid shell syntax: %w", err)
	}
	reject := func(format string, args ...any) {
		if err == nil {
			err = fmt.Errorf(format, args...)
		}
	}
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.CmdSubst:
			reject("command substitution ($(...) or `...`) is not allowed")
		case *syntax.ProcSubst:
			reject("process substitution is not allowed")
		case *syntax.ParamExp, *syntax.ArithmExp:
			reject("shell expansions such as $NAME are not allowed; only literal arguments are")
		case *syntax.FuncDecl:
			reject("function definitions are not allowed")
		case *syntax.DeclClause:
			reject("%s is not allowed", n.Variant.Value)
		}
		return err == nil
	})
	if err != nil {
		return nil, nil, err
	}
	words := func(list ...*syntax.Word) []string {
		fields, expandErr := expand.Fields(&expand.Config{}, list...)
		if expandErr != nil {
			reject("cannot read the command: %w", expandErr)
		}
		return fields
	}
	piped := map[*syntax.CallExpr][]string{}
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.BinaryCmd:
			if left, right := lastCall(n.X), lastCall(n.Y); n.Op == syntax.Pipe && left != nil && right != nil {
				piped[right] = words(left.Args...)
			}
		case *syntax.Redirect:
			target := words(n.Word)
			if n.Op != syntax.Hdoc && n.Op != syntax.DashHdoc && n.Op != syntax.WordHdoc {
				if len(target) != 1 {
					reject("redirection needs one literal target")
				} else if redirectErr := checkRedirect(n.Op, target[0]); redirectErr != nil {
					reject("%w", redirectErr)
				} else if n.Op == syntax.RdrIn {
					inputs = append(inputs, target[0])
				}
			}
		case *syntax.CallExpr:
			if len(n.Assigns) > 0 {
				reject("environment or variable assignments are not allowed")
			}
			if len(n.Args) == 0 {
				break
			}
			call := scriptCall{words: words(n.Args...), input: piped[n]}
			for _, arg := range n.Args {
				if lit, ok := arg.Parts[0].(*syntax.Lit); ok && strings.ContainsAny(lit.Value[:1], "*?[") {
					call.pattern = true
				}
			}
			if len(call.words) > 0 {
				calls = append(calls, call)
			}
		}
		return err == nil
	})
	return calls, inputs, err
}

// lastCall is the simple command at the end of a pipeline.
func lastCall(stmt *syntax.Stmt) *syntax.CallExpr {
	switch cmd := stmt.Cmd.(type) {
	case *syntax.CallExpr:
		return cmd
	case *syntax.BinaryCmd:
		if cmd.Op == syntax.Pipe {
			return lastCall(cmd.Y)
		}
	}
	return nil
}

func validateScript(script string, depth int) error {
	if depth > maxShellNesting {
		return fmt.Errorf("shell nesting deeper than %d levels is not allowed", maxShellNesting)
	}
	calls, _, err := readScript(script)
	if err != nil {
		return err
	}
	folders := 0
	for _, call := range calls {
		if call.words[0] == "cd" {
			if folders++; folders > 3 { // NamedPaths follows every combination
				return fmt.Errorf("more than three cd commands are not allowed")
			}
		}
		if err := checkCall(call, depth); err != nil {
			return err
		}
	}
	return nil
}

func checkRedirect(op syntax.RedirOperator, target string) error {
	if op == syntax.RdrIn && !strings.HasPrefix(target, "/dev/") { // /dev/tcp opens a connection
		return nil
	}
	// Duplicating a descriptor (2>&1, >&2) or closing one writes no file.
	if (op == syntax.DplOut || op == syntax.DplIn) && (target == "-" || isDigits(target)) {
		return nil
	}
	if target == "/dev/null" {
		return nil
	}
	return fmt.Errorf("file redirection %q is not allowed: only /dev/null and descriptor duplication are permitted", op.String())
}

func checkCall(call scriptCall, depth int) error {
	bin, args := call.words[0], call.words[1:]
	if strings.ContainsAny(bin, `/\`) {
		return fmt.Errorf("%s is named by its path; only programs found by name are allowed", bin)
	}
	if interactiveBinaries[bin] {
		return fmt.Errorf("interactive command %q would hang without a terminal", bin)
	}
	if inspectionBinaries[bin] {
		if strings.HasSuffix(bin, "grep") {
			for _, arg := range args { // grep -R follows links out of the workspace; -r does not
				if strings.HasPrefix(arg, "--deref") || strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.Contains(arg, "R") {
					return fmt.Errorf("grep %s follows links out of the workspace; use -r", arg)
				}
			}
		}
		return nil
	}
	if call.pattern {
		return fmt.Errorf("%s with a file name pattern is not allowed: a file could pose as a flag; quote the pattern or start it with ./", bin)
	}
	if rule, ok := flagRules[strings.Replace(bin, "fdfind", "fd", 1)]; ok {
		if bin == "jq" && jqReaches.MatchString(strings.Join(args, " ")) {
			return fmt.Errorf("jq programs that read the environment or other files are not allowed")
		}
		return checkFlags(bin, args, rule)
	}
	switch bin {
	case "bash", "sh", "zsh":
		if len(args) == 2 && args[0] == "-c" {
			return validateScript(args[1], depth+1)
		}
		return fmt.Errorf("%s is only allowed as %s -c 'script'", bin, bin)
	case "find":
		return rejectFlags(bin, args, "-exec", "-execdir", "-ok", "-okdir", "-delete",
			"-fprint", "-fprint0", "-fprintf", "-fls", "-L", "-follow", "-files0-from")
	case "uniq":
		files := 0
		for _, arg := range args {
			if arg == "--" || !strings.HasPrefix(arg, "-") {
				files++
			}
		}
		if files > 1 {
			return fmt.Errorf("uniq writes to its second file")
		}
		return nil
	case "sed":
		return checkSed(args)
	case "xargs":
		return checkXargs(args, call.input, depth)
	case "git":
		return checkGit(args)
	case "go":
		return checkGo(args)
	}
	return fmt.Errorf("command %q is not on the read-only allowlist", bin)
}

// rejectFlags also refuses shortened long flags, which git accepts.
func rejectFlags(bin string, args []string, flags ...string) error {
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		for _, flag := range flags {
			if name == flag || len(name) > 2 && strings.HasPrefix(name, "--") && strings.HasPrefix(flag, name) {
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

var xargsFlag = regexp.MustCompile(`^-(0|r|t|[nPL]\d+|I.+)$`)

// checkXargs allows a reading command whose arguments are file names from a
// listing. Anything else could turn text into arguments nobody has seen.
func checkXargs(args, input []string, depth int) error {
	lists := len(input) > 0 && (input[0] == "find" || input[0] == "fd" || len(input) > 1 && input[0] == "git" && input[1] == "ls-files")
	for _, arg := range input {
		lists = lists && !strings.Contains(arg, "printf") && !strings.HasPrefix(arg, "--f") // print any text
	}
	if !lists {
		return fmt.Errorf("xargs is only allowed right after find, fd, or git ls-files")
	}
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "-I" || arg == "-n" || arg == "-P" || arg == "-L":
			i++
		case xargsFlag.MatchString(arg):
		case !inspectionBinaries[arg]:
			return fmt.Errorf("xargs %s is not allowed", arg)
		default:
			return checkCall(scriptCall{words: args[i:]}, depth)
		}
	}
	return nil
}

func checkGit(args []string) error {
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "-C":
			i++
		case arg == "--no-pager" || arg == "-P" || arg == "--no-optional-locks":
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("git %s can change configuration or the repository in use", arg)
		default:
			return checkGitSubcommand(arg, args[i+1:])
		}
	}
	return nil
}

// Flags with which git branch and git tag only list.
const gitListFlags = "-a -r -v -vv -l -i --all --remotes --verbose --list --show-current --contains --no-contains --merged --no-merged --points-at --sort --format --column --no-column --color --no-color --ignore-case --abbrev --no-abbrev"

func checkGitSubcommand(sub string, args []string) error {
	if !readOnlyGitSubcommands[sub] {
		return fmt.Errorf("git %s is not allowed: only read-only git subcommands are permitted", sub)
	}
	if err := rejectFlags("git "+sub, args, "--output", "--output-directory", "--ext-diff", "-O", "--open-files-in-pager"); err != nil {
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
	case "grep":
		for _, arg := range args { // -O runs a program, also when joined (-nO)
			if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.Contains(arg, "O") {
				return fmt.Errorf("git grep %s can run a program", arg)
			}
		}
	case "branch", "tag":
		for _, arg := range args {
			name, _, _ := strings.Cut(arg, "=")
			if strings.HasPrefix(arg, "-") && !slices.Contains(strings.Fields(gitListFlags), name) {
				return fmt.Errorf("git %s %s can change refs or settings", sub, arg)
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
	flags, ok := readOnlyGoFlags[sub]
	if !ok {
		return fmt.Errorf("go %s is not allowed: it builds, runs, or rewrites code", sub)
	}
	for _, arg := range rest {
		if name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "="); strings.HasPrefix(arg, "-") && !slices.Contains(strings.Fields(flags), name) {
			return fmt.Errorf("go %s %s is not on the read-only allowlist", sub, arg)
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
