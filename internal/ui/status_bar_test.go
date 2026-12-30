package ui

import "testing"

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
	u.m.provider, u.m.modelName, u.m.contextLimit, u.m.inputTokens = "openai", "gpt-large", 128000, 64000
	u.m.session.PlanMode, u.m.session.DryRun = true, true
	status := func() string { rows := u.rows(); return rows[len(rows)-1] }
	u.want("wide status", status(), "ask before risky actions", "plan mode", "dry run", "openai · gpt-large", "64k / 128k (50%)")
	u.send(sizeMsg(70, 30))
	u.want("medium status", status(), "plan mode", "dry run", "(50%)")
	u.reject("medium status", status(), "gpt-large")
	u.send(sizeMsg(40, 30))
	u.reject("narrow status", status(), "50%")
}
