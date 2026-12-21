package filesystem

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AbhaySingh002/supremo/internal/tools"
)

func searchWorkspace(t *testing.T, files map[string]string) (string, context.Context) {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, tools.WithWorkspace(context.Background(), root)
}

func runSearch(t *testing.T, ctx context.Context, tool tools.Tool, input map[string]any) *tools.ToolResult {
	t.Helper()
	result, err := tool.Execute(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestGrepFindsMatchesWithLineNumbersAndFilters(t *testing.T) {
	_, ctx := searchWorkspace(t, map[string]string{
		"main.go":                 "package main\n\nfunc NewServer() {}\n",
		"internal/app/app.go":     "package app\n\n// TODO: wire\nfunc newApp() {}\n",
		"internal/app/app.md":     "func NewServer in docs\n",
		"node_modules/x/index.js": "func NewServer() {}\n",
		"image.bin":               "func NewServer\x00binary",
	})
	result := runSearch(t, ctx, &Grep{}, map[string]any{"pattern": `func\s+New`, "glob": "*.go"})
	out := result.Data["results"].(string)
	if !result.Success || out != "main.go:3:func NewServer() {}" {
		t.Fatalf("results = %q (%s)", out, result.Message)
	}
	insensitive := runSearch(t, ctx, &Grep{}, map[string]any{"pattern": "todo", "case_insensitive": true, "output_mode": "files_with_matches"})
	if insensitive.Data["results"] != "internal/app/app.go" {
		t.Fatalf("case-insensitive files = %q", insensitive.Data["results"])
	}
	scoped := runSearch(t, ctx, &Grep{}, map[string]any{"pattern": "NewServer", "path": "internal", "output_mode": "count"})
	if scoped.Data["results"] != "internal/app/app.md:1" {
		t.Fatalf("scoped count = %q", scoped.Data["results"])
	}
	if bad := runSearch(t, ctx, &Grep{}, map[string]any{"pattern": "func("}); bad.Success || !strings.Contains(bad.Message, "Invalid regular expression") {
		t.Fatalf("invalid pattern result = %+v", bad)
	}
}

func TestGrepPaginatesLargeResults(t *testing.T) {
	var body strings.Builder
	for i := 0; i < 250; i++ {
		fmt.Fprintf(&body, "match %d\n", i)
	}
	_, ctx := searchWorkspace(t, map[string]string{"big.txt": body.String()})
	first := runSearch(t, ctx, &Grep{}, map[string]any{"pattern": "match"})
	if lines := strings.Count(first.Data["results"].(string), "\n") + 1; lines != searchDefaultLimit || !strings.Contains(first.Message, "offset=100") {
		t.Fatalf("first page lines=%d message=%q", lines, first.Message)
	}
	last := runSearch(t, ctx, &Grep{}, map[string]any{"pattern": "match", "offset": 200})
	if lines := strings.Count(last.Data["results"].(string), "\n") + 1; lines != 50 || strings.Contains(last.Message, "offset=") {
		t.Fatalf("last page lines=%d message=%q", lines, last.Message)
	}
}

func TestGlobMatchesPatternsNewestFirst(t *testing.T) {
	files := []string{"a.go", "cmd/tool/main.go", "internal/x/x_test.go", "README.md", "docs/guide.md"}
	fixture := map[string]string{}
	for _, name := range files {
		fixture[name] = ""
	}
	root, ctx := searchWorkspace(t, fixture)
	// Equal times order by path; a.go is older, so it sorts last.
	now := time.Now()
	for _, name := range files {
		stamp := now
		if name == "a.go" {
			stamp = now.Add(-time.Hour)
		}
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(name)), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	for pattern, want := range map[string]string{
		"**/*_test.go":  "internal/x/x_test.go",
		"cmd/*/main.go": "cmd/tool/main.go",
		"*.md":          "README.md\ndocs/guide.md",
		"**/*.{md,mdx}": "README.md\ndocs/guide.md",
		"*.go":          "cmd/tool/main.go\ninternal/x/x_test.go\na.go",
	} {
		if got := runSearch(t, ctx, &Glob{}, map[string]any{"pattern": pattern}).Data["files"]; got != want {
			t.Errorf("%s = %q, want %q", pattern, got, want)
		}
	}
	if scoped := runSearch(t, ctx, &Glob{}, map[string]any{"pattern": "*.md", "path": "docs"}).Data["files"]; scoped != "docs/guide.md" {
		t.Fatalf("scoped glob = %q", scoped)
	}
}

func TestSearchRespectsGitignore(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root, ctx := searchWorkspace(t, map[string]string{
		".gitignore": "generated/\n", "src/keep.go": "needle\n", "generated/skip.go": "needle\n",
	})
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	grep := runSearch(t, ctx, &Grep{}, map[string]any{"pattern": "needle", "output_mode": "files_with_matches"})
	if grep.Data["results"] != "src/keep.go" {
		t.Fatalf("grep searched ignored files: %q", grep.Data["results"])
	}
	glob := runSearch(t, ctx, &Glob{}, map[string]any{"pattern": "**/*.go"})
	if glob.Data["files"] != "src/keep.go" {
		t.Fatalf("glob listed ignored files: %q", glob.Data["files"])
	}
}
