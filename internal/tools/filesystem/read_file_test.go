package filesystem

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/tools"
)

func TestReadFileRejectsOversizedFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "large.txt")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, tools.MaxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	result, err := (&ReadFile{}).Execute(tools.WithWorkspace(context.Background(), root), map[string]any{"path": "large.txt"})
	if err != nil || result.Success || !result.Retryable || !strings.Contains(result.Message, "start_line") {
		t.Fatalf("oversized read: result=%#v err=%v", result, err)
	}
	if result.Data["truncated"] != true {
		t.Fatalf("expected truncated, got %#v", result.Data)
	}
}

func TestReadFileRangeAndHash(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&b, "line-%d\n", i)
	}
	if err := os.WriteFile(filepath.Join(root, "big.go"), []byte(b.String()), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := tools.WithWorkspace(context.Background(), root)
	result, err := (&ReadFile{}).Execute(ctx, map[string]any{"path": "big.go", "start_line": 190, "end_line": 250})
	if err != nil || !result.Success {
		t.Fatalf("range read: %#v %v", result, err)
	}
	content, _ := result.Data["content"].(string)
	if !strings.Contains(content, "190 | line-190") || strings.Contains(content, "189 |") || strings.Contains(content, "251 |") {
		t.Fatalf("expected numbered 190-250 without whole file, got %q", content)
	}
	if _, ok := result.Data["hash"].(string); !ok || result.Data["hash"] == "" {
		t.Fatal("missing hash")
	}
}

func TestReadFileWholeFileLimit1500(t *testing.T) {
	root := t.TempDir()

	// 1. 600-line file (common HTML/CSS/JS file) should succeed completely
	var b600 strings.Builder
	for i := 1; i <= 600; i++ {
		fmt.Fprintf(&b600, "line-%d\n", i)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte(b600.String()), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := tools.WithWorkspace(context.Background(), root)
	res600, err := (&ReadFile{}).Execute(ctx, map[string]any{"path": "index.html"})
	if err != nil || !res600.Success {
		t.Fatalf("expected 600-line file to read cleanly, got %#v, err: %v", res600, err)
	}
	var total int
	switch v := res600.Data["total_lines"].(type) {
	case int:
		total = v
	case float64:
		total = int(v)
	}
	if total != 600 {
		t.Fatalf("expected total_lines=600, got %v", res600.Data["total_lines"])
	}
	if trunc, _ := res600.Data["truncated"].(bool); trunc {
		t.Fatalf("expected truncated=false for 600 lines")
	}

	// 2. 1,600-line file exceeds 1,500 whole-file limit and asks for range
	var b1600 strings.Builder
	for i := 1; i <= 1600; i++ {
		fmt.Fprintf(&b1600, "code-%d\n", i)
	}
	if err := os.WriteFile(filepath.Join(root, "giant.go"), []byte(b1600.String()), 0600); err != nil {
		t.Fatal(err)
	}
	res1600, err := (&ReadFile{}).Execute(ctx, map[string]any{"path": "giant.go"})
	if err != nil || res1600.Success || !res1600.Retryable {
		t.Fatalf("expected 1,600-line file to fail whole-file read with retryable guidance: %#v", res1600)
	}
	if !strings.Contains(res1600.Message, "1,500 whole-file limit") {
		t.Fatalf("expected guidance message mentioning 1,500 whole-file limit, got %q", res1600.Message)
	}
}
