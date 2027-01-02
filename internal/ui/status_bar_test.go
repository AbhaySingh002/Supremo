package ui

import (
	"strings"
	"testing"
)

func TestTokenSummaryFormat(t *testing.T) {
	for _, test := range []struct {
		in, out, limit int
		want           string
	}{{1200, 0, 128000, "1.2k / 128k (1%)"}, {12000, 4000, 128000, "16k / 128k (13%)"}, {450, 0, 128000, "450 / 128k (0%)"}, {1200, 0, 0, "1.2k tokens"}, {0, 0, 0, ""}} {
		if got := tokenSummary(test.in, test.out, test.limit); got != test.want {
			t.Errorf("tokenSummary(%d, %d, %d) = %q, want %q", test.in, test.out, test.limit, got, test.want)
		}
	}
}

func TestStatusLineDropsDetailsBeforeWarnings(t *testing.T) {
	u := newUITest(t, 120, 30)
	u.m.provider, u.m.modelName, u.m.contextLimit, u.m.inputTokens = "openai", "gpt-large", 200000, 64000
	u.m.session.PlanMode, u.m.session.DryRun = true, true
	status := func() string { rows := u.rows(); return rows[len(rows)-1] }
	u.want("wide status", status(), "ASK RISKY", "plan mode", "dry run", "64k / 200k (32%)")
	u.send(sizeMsg(36, 30))
	u.reject("narrow status", status(), "32%")
	u.send(sizeMsg(120, 30))
	if strings.Contains(u.m.statusLine(), u.m.styles.Error.Render("64k / 200k (32%)")) {
		t.Fatal("a third full is not a warning")
	}
	u.m.inputTokens = 172000
	if !strings.Contains(u.m.statusLine(), u.m.styles.Error.Render("172k / 200k (86%)")) {
		t.Fatalf("a nearly full context needs a warning: %q", u.m.statusLine())
	}
}
