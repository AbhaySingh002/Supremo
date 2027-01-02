package tools

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func TestClassifyToolOutcome(t *testing.T) {
	tests := []struct {
		name     string
		result   *ToolResult
		err      error
		expected ToolOutcomeClass
	}{
		{
			name:     "successful tool result",
			result:   &ToolResult{Success: true, Status: ToolStatusCompleted},
			err:      nil,
			expected: ToolOutcomeSuccess,
		},
		{
			name:     "recoverable failed tool result",
			result:   &ToolResult{Success: false, Status: ToolStatusFailed, Message: "file not found"},
			err:      nil,
			expected: ToolOutcomeRecoverable,
		},
		{
			name:     "recoverable failed build result",
			result:   &ToolResult{Success: false, Status: ToolStatusFailed, Message: "build failed", Error: &ToolError{Class: "tool_failed", Message: "exit code 1"}},
			err:      nil,
			expected: ToolOutcomeRecoverable,
		},
		{
			name:     "recoverable invalid arguments",
			result:   &ToolResult{Success: false, Status: ToolStatusFailed, Error: &ToolError{Class: ErrorClassToolArgument, Message: "missing required field"}},
			err:      nil,
			expected: ToolOutcomeRecoverable,
		},
		{
			name:     "recoverable classified error",
			result:   nil,
			err:      classify(ErrorClassToolExecution, errors.New("command execution failed")),
			expected: ToolOutcomeRecoverable,
		},
		{
			name:     "recoverable invalid input error",
			result:   nil,
			err:      ErrInvalidInput,
			expected: ToolOutcomeRecoverable,
		},
		{
			name:     "permission blocked from error",
			result:   nil,
			err:      classify(ErrorClassPermission, errors.New("not allowed in read-only mode")),
			expected: ToolOutcomePermissionBlocked,
		},
		{
			name:     "permission blocked from result status",
			result:   &ToolResult{Success: false, Status: ToolStatusDenied, Error: &ToolError{Class: ErrorClassPermission, Message: "approval denied"}},
			err:      nil,
			expected: ToolOutcomePermissionBlocked,
		},
		{
			name:     "cancelled context error",
			result:   nil,
			err:      context.Canceled,
			expected: ToolOutcomeCancelled,
		},

		{
			name:     "internal panic fatal error",
			result:   nil,
			err:      fmt.Errorf("tool %q panicked: nil pointer dereference", "read_file"),
			expected: ToolOutcomeFatal,
		},
		{
			name:     "file conflict result is recoverable",
			result:   &ToolResult{Success: false, Status: ToolStatusFailed, Error: &ToolError{Class: "conflict", Message: "stale file"}},
			err:      nil,
			expected: ToolOutcomeRecoverable,
		},
		{
			name:     "internal panic in result error message",
			result:   &ToolResult{Success: false, Status: ToolStatusFailed, Error: &ToolError{Class: "panic", Message: "tool panicked: out of bounds"}},
			err:      nil,
			expected: ToolOutcomeFatal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClassifyToolOutcome(tt.result, tt.err)
			if got != tt.expected {
				t.Fatalf("ClassifyToolOutcome() = %v (%s), expected %v (%s)", got, got, tt.expected, tt.expected)
			}
		})
	}
}

func TestBuildSerializedToolResult(t *testing.T) {
	result := BuildSerializedToolResult(true, "done", struct {
		Value string `json:"value"`
	}{Value: "ok"})
	if !result.Success || result.Message != "done" || result.Data["value"] != "ok" {
		t.Fatalf("serialized success = %#v", result)
	}

	result = BuildSerializedToolResult(true, "done", map[string]any{"invalid": make(chan int)})
	if result.Success || result.Data != nil || !strings.Contains(result.Message, "Failed to serialize output") {
		t.Fatalf("serialization failure = %#v", result)
	}
}

func TestUnifiedTextDiffMakesWorkspaceChangesVisible(t *testing.T) {
	diff := unifiedTextDiff("web/index.html", "web/index.html", []byte("<h1>Old</h1>\n"), []byte("<h1>New</h1>\n"), true, true)
	for _, want := range []string{"--- a/web/index.html", "+++ b/web/index.html", "-<h1>Old</h1>", "+<h1>New</h1>"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("diff missing %q:\n%s", want, diff)
		}
	}
}

// Applying a diff to the old text must give the new text, whatever changed.
func TestUnifiedTextDiffApplies(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	text := func(lines []string) string { return strings.Join(lines, "\n") + "\n" }
	for range 400 {
		var before []string
		for range random.IntN(40) + 1 {
			before = append(before, fmt.Sprint("line ", random.IntN(6)))
		}
		after := append([]string(nil), before...)
		for range random.IntN(4) + 1 {
			switch at := random.IntN(len(after)); random.IntN(3) {
			case 0:
				after = slices.Insert(after, at, "added")
			case 1:
				after[at] = "changed"
			default:
				if len(after) > 1 {
					after = slices.Delete(after, at, at+1)
				}
			}
		}
		diff := unifiedTextDiff("f", "f", []byte(text(before)), []byte(text(after)), true, true)
		var got []string
		next := 0 // of before
		for _, line := range strings.Split(diff, "\n")[2:] {
			var oldStart, oldCount, newStart, newCount int
			if _, err := fmt.Sscanf(line, "@@ -%d,%d +%d,%d @@", &oldStart, &oldCount, &newStart, &newCount); err == nil {
				if oldCount == 0 {
					oldStart++
				}
				for next < oldStart-1 {
					got = append(got, before[next])
					next++
				}
				if newCount > 0 && len(got) != newStart-1 {
					t.Fatalf("wrong new line number:\n%s", diff)
				}
				continue
			}
			if line[0] != '+' {
				if before[next] != line[1:] {
					t.Fatalf("wrong old line %d:\n%s", next+1, diff)
				}
				next++
			}
			if line[0] != '-' {
				got = append(got, line[1:])
			}
		}
		if got = append(got, before[next:]...); !slices.Equal(got, after) {
			t.Fatalf("applying gives %v, want %v\n%s", got, after, diff)
		}
	}
	far := make([]string, 60)
	for i := range far {
		far[i] = fmt.Sprint(i)
	}
	changed := append([]string(nil), far...)
	changed[2], changed[50] = "x", "y"
	if diff := unifiedTextDiff("f", "f", []byte(text(far)), []byte(text(changed)), true, true); strings.Count(diff, "@@ -") != 2 || strings.Count(diff, "\n") > 20 {
		t.Fatalf("two distant edits should be two small changes:\n%s", diff)
	}
}
