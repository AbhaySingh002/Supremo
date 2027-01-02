package hostexec

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// QuoteArgs formats a command and its arguments into a safely quoted shell command line.
func QuoteArgs(command string, args []string) string {
	if len(args) == 0 {
		return command
	}
	parts := make([]string, 0, 1+len(args))
	for _, raw := range append([]string{command}, args...) {
		if raw == "" {
			parts = append(parts, "''")
			continue
		}
		quoted, err := syntax.Quote(raw, syntax.LangBash)
		if err != nil {
			quoted = strconv.Quote(raw)
		}
		parts = append(parts, quoted)
	}
	return strings.Join(parts, " ")
}

// WordString extracts the plain string value from a syntax.Word if it consists
// of literals and quotes. Returns false if the word contains non-literal expansions
// (such as command substitutions or parameter expansions).
func WordString(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	var sb strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			sb.WriteString(p.Value)
		case *syntax.SglQuoted:
			sb.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, inner := range p.Parts {
				if lit, ok := inner.(*syntax.Lit); ok {
					sb.WriteString(lit.Value)
				} else {
					return "", false
				}
			}
		default:
			return "", false
		}
	}
	return sb.String(), true
}

// SplitWords parses an input command line into words using the shell syntax parser,
// properly preserving quoted substrings with whitespace and escaping.
func SplitWords(input string) []string {
	var words []string
	p := syntax.NewParser()
	err := p.Words(strings.NewReader(input), func(w *syntax.Word) bool {
		val, ok := WordString(w)
		if !ok {
			val = w.Lit()
		}
		words = append(words, val)
		return true
	})
	if err != nil || len(words) == 0 {
		return strings.Fields(input)
	}
	return words
}

// DecomposeCommand normalizes a command and args. If args is empty and the command
// is a single simple statement (e.g. "git status --short"), it decomposes it into
// the binary command and separate arguments using the formal shell AST parser.
// Any other command line (pipes, &&, redirects, expansions) runs through the
// platform shell.
func DecomposeCommand(command string, args []string) (string, []string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return "", nil, fmt.Errorf("command cannot be empty")
	}
	if len(args) > 0 || !strings.ContainsAny(command, " \t\n;|&<>()$`") {
		return command, args, nil
	}

	parser := syntax.NewParser(syntax.Variant(syntax.LangBash))
	file, err := parser.Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) != 1 {
		bin, shellArgs := ShellInvocation(command)
		return bin, shellArgs, nil
	}

	stmt := file.Stmts[0]
	needsShell := false // patterns, ~, braces, and escapes mean nothing to a program
	syntax.Walk(stmt, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.Lit:
			needsShell = needsShell || strings.ContainsAny(n.Value, "\\*?[{~")
		case *syntax.SglQuoted:
			needsShell = needsShell || n.Dollar
		}
		return true
	})
	if needsShell && runtime.GOOS != "windows" {
		bin, shellArgs := ShellInvocation(command)
		return bin, shellArgs, nil
	}
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 || len(call.Assigns) > 0 || len(stmt.Redirs) > 0 || stmt.Background || stmt.Negated {
		bin, shellArgs := ShellInvocation(command)
		return bin, shellArgs, nil
	}

	bin, ok := WordString(call.Args[0])
	if !ok || bin == "" {
		bin, shellArgs := ShellInvocation(command)
		return bin, shellArgs, nil
	}

	parsedArgs := make([]string, 0, len(call.Args)-1)
	for _, argWord := range call.Args[1:] {
		val, ok := WordString(argWord)
		if !ok {
			bin, shellArgs := ShellInvocation(command)
			return bin, shellArgs, nil
		}
		parsedArgs = append(parsedArgs, val)
	}
	return bin, parsedArgs, nil
}

// ShellInvocation runs a command line through the platform shell.
func ShellInvocation(script string) (string, []string) {
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/C", script}
	}
	if _, err := exec.LookPath("bash"); err == nil {
		return "bash", []string{"-c", script}
	}
	return "sh", []string{"-c", script}
}

// BaseCommandName returns the normalized binary name without leading path.
func BaseCommandName(cmd string) string {
	return filepath.Base(filepath.Clean(cmd))
}
