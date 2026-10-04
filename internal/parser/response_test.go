package parser

import (
	"testing"
)

func TestExtractAssistantTurnProgress(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantProg string
		wantGoal string
	}{
		{
			name:     "standard progress and goal",
			input:    "Progress: Checked config\nNext Goal: Update schema",
			wantProg: "Checked config",
			wantGoal: "Update schema",
		},
		{
			name:     "status tag extraction",
			input:    "<status>Inspecting directory structure</status>",
			wantProg: "Inspecting directory structure",
			wantGoal: "",
		},
		{
			name:     "status tag with markdown list prefix",
			input:    "- <status>Running test suite</status>\nNext Goal: Fix failing test",
			wantProg: "Running test suite",
			wantGoal: "Fix failing test",
		},
		{
			name:     "no progress markers",
			input:    "Here is the code you requested without progress lines.",
			wantProg: "",
			wantGoal: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := ExtractAssistantTurnProgress(tc.input)
			if tc.wantProg == "" && tc.wantGoal == "" {
				if res != nil {
					t.Fatalf("expected nil, got %+v", res)
				}
				return
			}
			if res == nil {
				t.Fatalf("expected progress, got nil")
			}
			if res.Progress != tc.wantProg {
				t.Errorf("Progress = %q, want %q", res.Progress, tc.wantProg)
			}
			if res.NextGoal != tc.wantGoal {
				t.Errorf("NextGoal = %q, want %q", res.NextGoal, tc.wantGoal)
			}
		})
	}
}
