package terminal

import (
	"strings"
	"testing"
)

func TestValidateReadOnlyCommand_Allowed(t *testing.T) {
	tests := []struct {
		name string
		cmd  string
		args []string
	}{
		{"grep direct", "grep", []string{"-rn", "func main", "."}},
		{"rg direct", "rg", []string{"--type", "go", "struct"}},
		{"find direct", "find", []string{".", "-name", "*.go"}},
		{"find with -print", "find", []string{".", "-type", "f", "-print"}},
		{"ls -la", "ls", []string{"-la", "internal"}},
		{"cat file", "cat", []string{"README.md"}},
		{"head file", "head", []string{"-n", "20", "go.mod"}},
		{"git status", "git", []string{"status", "--short"}},
		{"git diff", "git", []string{"diff", "HEAD"}},
		{"git log", "git", []string{"log", "-n", "5", "--oneline"}},
		{"git branch list", "git", []string{"branch", "-a"}},
		{"git show", "git", []string{"show", "HEAD:README.md"}},
		{"git ls-files", "git", []string{"ls-files"}},
		{"go list", "go", []string{"list", "./..."}},
		{"go doc", "go", []string{"doc", "fmt.Println"}},
		{"go version", "go", []string{"version"}},
		{"go env", "go", []string{"env", "GOPATH"}},
		{"go vet", "go", []string{"vet", "./..."}},
		{"diff direct", "diff", []string{"-u", "a.txt", "b.txt"}},
		{"pipeline via bash -c", "bash", []string{"-c", "find . -name '*.go' | xargs grep 'func'"}},
		{"pipeline with sort and uniq", "bash", []string{"-c", "cat words.txt | sort | uniq -c"}},
		{"redirection to /dev/null", "bash", []string{"-c", "git status 2>/dev/null"}},
		{"grep with /dev/null redirect", "bash", []string{"-c", "grep foo bar.txt >/dev/null"}},
		{"compound statement with semicolon", "bash", []string{"-c", "pwd; ls -la"}},
		{"compound statement with and-and", "bash", []string{"-c", "which go && go version"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateReadOnlyCommand(tt.cmd, tt.args); err != nil {
				t.Errorf("expected command to be allowed, got err: %v", err)
			}
		})
	}
}

func TestValidateReadOnlyCommand_Forbidden(t *testing.T) {
	tests := []struct {
		name    string
		cmd     string
		args    []string
		wantErr string
	}{
		{"rm direct", "rm", []string{"-rf", "tmp"}, "not permitted in Plan Mode"},
		{"mkdir direct", "mkdir", []string{"-p", "newdir"}, "not permitted in Plan Mode"},
		{"touch direct", "touch", []string{"foo.txt"}, "not permitted in Plan Mode"},
		{"mv direct", "mv", []string{"a.txt", "b.txt"}, "not permitted in Plan Mode"},
		{"cp direct", "cp", []string{"a.txt", "b.txt"}, "not permitted in Plan Mode"},
		{"curl direct", "curl", []string{"https://evil.com"}, "not permitted in Plan Mode"},
		{"wget direct", "wget", []string{"https://evil.com"}, "not permitted in Plan Mode"},
		{"sed -i", "sed", []string{"-i", "s/foo/bar/g", "file.go"}, "sed in-place editing"},
		{"find -delete", "find", []string{".", "-name", "*.tmp", "-delete"}, "mutating flag \"-delete\""},
		{"find -exec", "find", []string{".", "-exec", "rm", "{}", "+"}, "mutating flag \"-exec\""},
		{"git commit", "git", []string{"commit", "-m", "msg"}, "mutating git operations are not allowed"},
		{"git add", "git", []string{"add", "."}, "mutating git operations are not allowed"},
		{"git push", "git", []string{"push", "origin", "main"}, "mutating git operations are not allowed"},
		{"git checkout", "git", []string{"checkout", "main"}, "mutating git operations are not allowed"},
		{"git reset", "git", []string{"reset", "--hard"}, "mutating git operations are not allowed"},
		{"git clean", "git", []string{"clean", "-fd"}, "mutating git operations are not allowed"},
		{"git branch -D", "git", []string{"branch", "-D", "feature"}, "git branch modification"},
		{"go build", "go", []string{"build", "./..."}, "mutating go commands"},
		{"go install", "go", []string{"install", "pkg"}, "mutating go commands"},
		{"go get", "go", []string{"get", "pkg"}, "mutating go commands"},
		{"go mod tidy", "go", []string{"mod", "tidy"}, "go mod tidy"},
		{"less pager", "less", []string{"file.txt"}, "interactive command \"less\""},
		{"vim editor", "vim", []string{"file.txt"}, "interactive command \"vim\""},
		{"nano editor", "nano", []string{"file.txt"}, "interactive command \"nano\""},
		{"file output redirection >", "bash", []string{"-c", "echo 'hello' > output.txt"}, "file redirection"},
		{"file append redirection >>", "bash", []string{"-c", "echo 'hello' >> output.txt"}, "file redirection"},
		{"command substitution $(...)", "bash", []string{"-c", "echo $(rm -rf /)"}, "command substitution"},
		{"command substitution backticks", "bash", []string{"-c", "echo `cat secret`"}, "command substitution"},
		{"xargs invoking rm", "bash", []string{"-c", "find . | xargs rm"}, "xargs invoking \"rm\" is forbidden"},
		{"interactive bash without -c", "bash", nil, "without -c script is forbidden"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateReadOnlyCommand(tt.cmd, tt.args)
			if err == nil {
				t.Fatalf("expected error for %s, but got nil", tt.name)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}
