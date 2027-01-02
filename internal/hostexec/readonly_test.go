package hostexec

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestValidateReadOnlyCommandAllowsInspection(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmd  string
		args []string
	}{
		{"grep", "grep", []string{"-rn", "func main", "."}},
		{"rg", "rg", []string{"--type", "go", "struct"}},
		{"find", "find", []string{".", "-name", "*.go", "-type", "f", "-print"}},
		{"ls", "ls", []string{"-la", "internal"}},
		{"cat", "cat", []string{"README.md"}},
		{"head", "head", []string{"-n", "20", "go.mod"}},
		{"sed line range", "sed", []string{"-n", "10,40p", "main.go"}},
		{"git status", "git", []string{"status", "--short"}},
		{"git diff", "git", []string{"diff", "HEAD"}},
		{"git log", "git", []string{"log", "-n", "5", "--oneline"}},
		{"git -C log", "git", []string{"-C", "sub", "log", "--oneline"}},
		{"git branch list", "git", []string{"branch", "-a"}},
		{"git branch contains", "git", []string{"branch", "--contains", "HEAD"}},
		{"git tag list", "git", []string{"tag", "-l", "v*"}},
		{"git show", "git", []string{"show", "HEAD:README.md"}},
		{"git stash list", "git", []string{"stash", "list"}},
		{"git config get", "git", []string{"config", "--get", "user.name"}},
		{"git remote -v", "git", []string{"remote", "-v"}},
		{"go list", "go", []string{"list", "./..."}},
		{"go doc", "go", []string{"doc", "fmt.Println"}},
		{"go env read", "go", []string{"env", "GOPATH"}},
		{"go mod why", "go", []string{"mod", "why", "golang.org/x/text"}},
		{"single command string", "git status --short", nil},
		{"pipeline", "bash", []string{"-c", "find . -name '*.go' | xargs grep -n func"}},
		{"xargs with value flag", "bash", []string{"-c", "find . -name '*.go' | xargs -I {} grep -l TODO {}"}},
		{"sort uniq", "bash", []string{"-c", "cat words.txt | sort | uniq -c"}},
		{"stderr to null", "bash", []string{"-c", "git status 2>/dev/null"}},
		{"stderr to stdout", "bash", []string{"-c", "git log --oneline 2>&1 | head -20"}},
		{"cd and list", "bash", []string{"-c", "cd internal && ls"}},
		{"escaped quote", `grep -n "say \"hi\"" main.go`, nil},
		{"rg flags", "rg -n --hidden -g '*.go' 'a{1,3}' .", nil},
		{"jq field", "jq -r .environment package.json", nil},
		{"listing into grep", "git ls-files | xargs grep -n TODO", nil},
		{"input file", "wc -l < go.mod", nil},
		{"nested shell", "sh", []string{"-c", "bash -c 'git log --oneline | head'"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateReadOnlyCommand(tc.cmd, tc.args); err != nil {
				t.Fatalf("expected allowed, got: %v", err)
			}
		})
	}
}

func TestValidateReadOnlyCommandRejectsMutationAndExecution(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmd  string
		args []string
	}{
		{"rm", "rm", []string{"-rf", "tmp"}},
		{"mkdir", "mkdir", []string{"-p", "x"}},
		{"touch", "touch", []string{"x"}},
		{"mv", "mv", []string{"a", "b"}},
		{"curl", "curl", []string{"https://example.com"}},
		{"rm in single command string", "rm -rf internal", nil},
		{"absolute path rm", "/bin/rm", []string{"-rf", "x"}},
		// Interpreters and package managers run arbitrary code.
		{"node -e", "node", []string{"-e", "require('fs').rmSync('x')"}},
		{"python -c", "python3", []string{"-c", "import os; os.remove('x')"}},
		{"npm run", "npm", []string{"run", "build"}},
		{"yarn", "yarn", []string{"install"}},
		{"go run", "go", []string{"run", "main.go"}},
		{"go test", "go", []string{"test", "./..."}},
		{"go generate", "go", []string{"generate", "./..."}},
		{"go fmt", "go", []string{"fmt", "./..."}},
		{"go build", "go", []string{"build", "./..."}},
		{"go mod tidy", "go", []string{"mod", "tidy"}},
		{"go env -w", "go", []string{"env", "-w", "GOFLAGS=-x"}},
		{"go vet", "go", []string{"vet", "./..."}},
		{"go list -toolexec", "go", []string{"list", "-toolexec=/tmp/x", "./..."}},
		{"go -C build", "go", []string{"-C", "dir", "build"}},
		// Git subcommands and flags that mutate or execute.
		{"git commit", "git", []string{"commit", "-m", "x"}},
		{"git -C commit", "git", []string{"-C", ".", "commit", "-m", "x"}},
		{"git -c pager", "git", []string{"-c", "core.pager=sh -c 'rm x'", "log"}},
		{"git stash", "git", []string{"stash"}},
		{"git stash pop", "git", []string{"stash", "pop"}},
		{"git config set", "git", []string{"config", "core.fsmonitor", "evil"}},
		{"git worktree add", "git", []string{"worktree", "add", "../x"}},
		{"git fetch", "git", []string{"fetch"}},
		{"git diff --output", "git", []string{"diff", "--output=out.txt"}},
		{"git diff --ext-diff", "git", []string{"diff", "--ext-diff"}},
		{"git branch create", "git", []string{"branch", "feature"}},
		{"git branch -D", "git", []string{"branch", "-D", "feature"}},
		{"git tag create", "git", []string{"tag", "v9"}},
		{"git tag -a", "git", []string{"tag", "-a", "v9", "-m", "x"}},
		{"git grep pager", "git", []string{"grep", "-O", "foo"}},
		{"git checkout", "git", []string{"checkout", "main"}},
		// Text tools with write or exec features.
		{"sed -i", "sed", []string{"-i", "s/a/b/", "f"}},
		{"sed -ni", "sed", []string{"-ni", "s/a/b/", "f"}},
		{"sed w command", "sed", []string{"-n", "w out.txt", "f"}},
		{"sed e command", "sed", []string{"-n", "1e rm x", "f"}},
		{"sed substitution", "sed", []string{"s/a/b/w out", "f"}},
		{"awk system", "awk", []string{"BEGIN{system(\"rm x\")}"}},
		{"sort -o", "sort", []string{"-o", "out", "in"}},
		{"sort -oout", "sort", []string{"-oout", "in"}},
		{"find -delete", "find", []string{".", "-delete"}},
		{"find -exec", "find", []string{".", "-exec", "rm", "{}", "+"}},
		{"find -fprint", "find", []string{".", "-fprint", "out"}},
		{"fd -x", "fd", []string{"-x", "rm"}},
		{"rg --pre", "rg", []string{"--pre", "./evil", "foo"}},
		{"tree -o", "tree", []string{"-o", "out"}},
		// Shell-level escapes.
		{"nested bash -c rm", "bash", []string{"-c", "true && bash -c 'rm -rf x'"}},
		{"xargs sh -c", "bash", []string{"-c", "ls | xargs sh -c 'rm x'"}},
		{"xargs rm", "bash", []string{"-c", "find . | xargs rm"}},
		{"xargs -I rm", "bash", []string{"-c", "find . | xargs -I {} rm {}"}},
		{"env assignment", "bash", []string{"-c", "GIT_EXTERNAL_DIFF='sh -c x' git diff"}},
		{"export", "bash", []string{"-c", "export GIT_EXTERNAL_DIFF=x; git diff"}},
		{"bare assignment", "bash", []string{"-c", "X=-delete; find . $X"}},
		{"variable argument", "bash", []string{"-c", "find . $FLAGS"}},
		{"command substitution", "bash", []string{"-c", "echo $(rm -rf /)"}},
		{"backticks", "bash", []string{"-c", "echo `rm x`"}},
		{"output process substitution", "bash", []string{"-c", "ls > >(cat)"}},
		{"redirect to file", "bash", []string{"-c", "echo x > out.txt"}},
		{"append to file", "bash", []string{"-c", "echo x >> out.txt"}},
		{"redirect all", "bash", []string{"-c", "ls &> out.txt"}},
		{"dup to file", "bash", []string{"-c", "ls >& out.txt"}},
		{"function", "bash", []string{"-c", "f() { ls; }; f"}},
		{"eval", "bash", []string{"-c", "eval 'rm x'"}},
		{"interactive shell", "bash", nil},
		{"pager", "less", []string{"README.md"}},
		// Programs in the repository that borrow a safe name.
		{"program by path", "./ls", nil},
		{"program in a folder", "tools/bin/git status", nil},
		// Files written and programs started through less known ways.
		{"uniq output", "uniq a.txt b.txt", nil},
		{"sort joined -o", "sort -uo out in", nil},
		{"sort compress", "sort --compress-program=./x f", nil},
		{"rg hostname-bin", "rg --hostname-bin=./x foo", nil},
		{"git grep joined -O", "git grep -nO./x foo", nil},
		{"git shortened flag", "git diff --outpu=f", nil},
		{"git other repository", "git --git-dir=vendor/x status", nil},
		{"git upstream", "git branch --set-upstream-to=origin/x", nil},
		{"fd joined -x", "fd -Hx touch y", nil},
		{"go two dashes", "go list --toolexec=x .", nil},
		{"go export", "go list -export ./...", nil},
		{"jq environment", "jq -n env", nil},
		{"xargs shell", "find . | xargs -I{} sh -c 'cat {}'", nil},
		{"xargs from text", "printf '\\057etc\\057passwd' | xargs cat", nil},
		{"xargs from printf", "find . -printf /etc/passwd | xargs cat", nil},
		{"pattern as flag", "sort *", nil},
		{"links", "grep -Rn x .", nil},
		// Words that the shell reads differently from how they look.
		{"escaped flag", `find . \-delete`, nil},
		{"coded flag", `find . $'\x2ddelete'`, nil},
		{"braces", "find . {-delete,x}", nil},
		{"here-string variable", `cat <<< "$HOME"`, nil},
		{"network device", "cat < /dev/tcp/example.com/80", nil},
		{"deep nesting", "sh", []string{"-c", "sh -c \"sh -c 'sh -c \\\"sh -c ls\\\"'\""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateReadOnlyCommand(tc.cmd, tc.args); err == nil {
				t.Fatalf("expected %s %v to be rejected", tc.cmd, tc.args)
			}
		})
	}
}

func TestNamedPathsFindsWhatACommandReads(t *testing.T) {
	root, outside := t.TempDir(), filepath.Join(t.TempDir(), "secret")
	for _, file := range []string{outside, filepath.Join(root, "a.txt")} {
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	outside, _ = filepath.EvalSymlinks(outside)
	t.Setenv("HOME", filepath.Dir(outside))
	relative, _ := filepath.Rel(filepath.Join(root, "sub"), outside)
	for command, want := range map[string]bool{
		"cat " + outside: true, "cat ~/secret": true, "cat link": true, "cat li*": true, "cd sub && cat " + relative: true,
		"cd && cat secret": true, "cat < " + outside: true, "grep -f" + outside + " a.txt": true, "sh -c 'cat link'": true,
		"cat a.txt": false, "grep -n /no/such/path a.txt": false,
	} {
		if got := slices.Contains(NamedPaths(command, nil, root), outside); got != want {
			t.Errorf("%s names the file outside: %t, want %t", command, got, want)
		}
	}
}
