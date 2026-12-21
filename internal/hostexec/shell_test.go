package hostexec

import (
	"reflect"
	"testing"
)

func TestQuoteArgs(t *testing.T) {
	tests := []struct {
		cmd  string
		args []string
		want string
	}{
		{"git", []string{"status"}, "git status"},
		{"git", []string{"commit", "-m", "hello world"}, "git commit -m 'hello world'"},
		{"echo", []string{`foo"bar`}, `echo 'foo"bar'`},
		{"ls", nil, "ls"},
		{"grep", []string{"-rn", "TODO", "."}, "grep -rn TODO ."},
	}

	for _, tt := range tests {
		got := QuoteArgs(tt.cmd, tt.args)
		if got != tt.want {
			t.Errorf("QuoteArgs(%q, %v) = %q; want %q", tt.cmd, tt.args, got, tt.want)
		}
	}
}

func TestSplitWords(t *testing.T) {
	tests := []struct {
		input string
		want  []string
	}{
		{`/plan "inspect state"`, []string{"/plan", "inspect state"}},
		{`/rename-session "My Session Name"`, []string{"/rename-session", "My Session Name"}},
		{`/strict`, []string{"/strict"}},
		{`/model "custom-provider" "gpt-4o"`, []string{"/model", "custom-provider", "gpt-4o"}},
	}

	for _, tt := range tests {
		got := SplitWords(tt.input)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("SplitWords(%q) = %v; want %v", tt.input, got, tt.want)
		}
	}
}

func TestDecomposeCommand(t *testing.T) {
	tests := []struct {
		cmd      string
		args     []string
		wantBin  string
		wantArgs []string
	}{
		{
			cmd:      "git status --short",
			args:     nil,
			wantBin:  "git",
			wantArgs: []string{"status", "--short"},
		},
		{
			cmd:      "python -c 'import sys; print(sys.version)'",
			args:     nil,
			wantBin:  "python",
			wantArgs: []string{"-c", "import sys; print(sys.version)"},
		},
		{
			cmd:      "git",
			args:     []string{"diff"},
			wantBin:  "git",
			wantArgs: []string{"diff"},
		},
		{
			cmd:      "ls",
			args:     nil,
			wantBin:  "ls",
			wantArgs: nil,
		},
	}

	for _, tt := range tests {
		bin, args, err := DecomposeCommand(tt.cmd, tt.args)
		if err != nil {
			t.Errorf("DecomposeCommand(%q, %v) error = %v", tt.cmd, tt.args, err)
			continue
		}
		if bin != tt.wantBin || !reflect.DeepEqual(args, tt.wantArgs) {
			t.Errorf("DecomposeCommand(%q, %v) = (%q, %v); want (%q, %v)", tt.cmd, tt.args, bin, args, tt.wantBin, tt.wantArgs)
		}
	}
}

// A full command line with shell syntax runs through the shell instead of
// being passed to exec as one program name.
func TestDecomposeCommandRunsShellSyntaxThroughShell(t *testing.T) {
	bin, args, err := DecomposeCommand("git status --short", nil)
	if err != nil || bin != "git" || len(args) != 2 {
		t.Fatalf("simple command = %q %q %v", bin, args, err)
	}
	for _, line := range []string{"go test ./... 2>&1 | tail -40", "make build && ./supremo --version", "echo $HOME", "FOO=1 env"} {
		bin, args, err := DecomposeCommand(line, nil)
		if err != nil || len(args) == 0 || args[len(args)-1] != line {
			t.Fatalf("%q decomposed to %q %q %v; want a shell invocation", line, bin, args, err)
		}
	}
}
