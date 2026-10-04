package ui

import (
	"strings"
	"testing"
)

func TestParseUserError(t *testing.T) {
	tests := []struct {
		name            string
		raw             string
		wantTitle       string
		wantExplanation string
		wantActionPart  string
	}{
		{
			name:            "default unexpected error recommends /doctor or /debug",
			raw:             "something unexpected happened in runtime",
			wantTitle:       "something unexpected happened in runtime",
			wantExplanation: "An unexpected error occurred during execution.",
			wantActionPart:  "/doctor (or /debug)",
		},
		{
			name:            "strips prefix marks",
			raw:             "✕ ERROR: error: destination resolves to a non-public IP address",
			wantTitle:       "destination resolves to a non-public IP address",
			wantExplanation: "An unexpected error occurred during execution.",
			wantActionPart:  "/doctor (or /debug)",
		},
		{
			name:            "external url context",
			raw:             "could not fetch external url context:https://example.com/spec",
			wantTitle:       "Could not load external URL context (https://example.com/spec)",
			wantExplanation: "Supremo operates directly on your local workspace repository files.",
			wantActionPart:  "Copy and paste",
		},
		{
			name:            "command usage",
			raw:             "usage: /mode [strict|batman|superman]",
			wantTitle:       "Invalid command syntax: /mode [strict|batman|superman]",
			wantExplanation: "Command was provided with unexpected or incomplete arguments.",
			wantActionPart:  "/mode or type /help",
		},
		{
			name:            "missing api key",
			raw:             "provider openai needs an api key",
			wantTitle:       "API key is missing or unauthorized",
			wantExplanation: "The active model provider requires a verified API key to process requests.",
			wantActionPart:  "/auth",
		},
		{
			name:            "network offline",
			raw:             "dial tcp 127.0.0.1:443: connection refused",
			wantTitle:       "Network connection failed — could not reach model provider",
			wantExplanation: "Unable to connect to the remote AI provider endpoint (DNS lookup failed or network offline).",
			wantActionPart:  "Check your internet connection",
		},
		{
			name:            "rate limit",
			raw:             "HTTP 429 Too Many Requests: resource_exhausted",
			wantTitle:       "Provider rate limit or quota exceeded",
			wantExplanation: "Your account has reached its provider rate limit or run out of credits.",
			wantActionPart:  "/usage",
		},
		{
			name:            "context length exceeded",
			raw:             "maximum context length exceeded",
			wantTitle:       "Conversation exceeded model token context window",
			wantExplanation: "The current session has accumulated too much conversation history for the model.",
			wantActionPart:  "/session new",
		},
		{
			name:            "sanitizes raw HTTP transport errors without URL leakage",
			raw:             `Post "https://html.duckduckgo.com/html/": destination resolves to a non-public IP address`,
			wantTitle:       "Web request failed: destination resolves to a non-public IP address",
			wantExplanation: "An unexpected error occurred during execution.",
			wantActionPart:  "/doctor (or /debug)",
		},
		{
			name:            "strips credentials embedded in URLs",
			raw:             "request to https://user:secret-token@api.example.com/v1 failed: connection reset by peer",
			wantTitle:       "request to https://api.example.com/v1 failed: connection reset by peer",
			wantExplanation: "An unexpected error occurred during execution.",
			wantActionPart:  "/doctor (or /debug)",
		},
		{
			name:            "repeated tool failure circuit breaker",
			raw:             "turn aborted after 5 consecutive failed tool results",
			wantTitle:       "Agent stopped: tools kept failing",
			wantExplanation: "Several tool calls failed in a row without progress, so the run was stopped instead of looping.",
			wantActionPart:  "Review the failed tool output above",
		},
		{
			name:            "truncates multi-line stack traces to single summary line",
			raw:             "panic: runtime error: index out of range\ngoroutine 1 [running]:\nmain.main()\n\t/path/to/main.go:42",
			wantTitle:       "panic: runtime error: index out of range",
			wantExplanation: "An unexpected error occurred during execution.",
			wantActionPart:  "/doctor (or /debug)",
		},
		{
			name:            "tool execution error",
			raw:             "tool execution failed: git command failed",
			wantTitle:       "Tool execution error in workspace",
			wantExplanation: "tool execution failed: git command failed",
			wantActionPart:  "Verify required CLI tools are installed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseUserError(tt.raw)
			if got.Title != tt.wantTitle {
				t.Errorf("Title = %q, want %q", got.Title, tt.wantTitle)
			}
			if got.Explanation != tt.wantExplanation {
				t.Errorf("Explanation = %q, want %q", got.Explanation, tt.wantExplanation)
			}
			if !strings.Contains(got.Action, tt.wantActionPart) {
				t.Errorf("Action = %q, want containing %q", got.Action, tt.wantActionPart)
			}
		})
	}
}
