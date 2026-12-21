package state

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func evidenceFixture(n int) []Observation {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	observations := make([]Observation, 0, n)
	for i := 0; i < n; i++ {
		observations = append(observations, Observation{
			ID: fmt.Sprintf("obs-%03d", i), Tool: "read_file", Path: fmt.Sprintf("pkg/file_%03d.go", i),
			Summary: strings.Repeat("summary ", 8), SourceHash: "abcdef0123456789", CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
	}
	return observations
}

// The same observations must always render the same evidence, so request
// digests are reproducible.
func TestResearchEvidenceIsDeterministic(t *testing.T) {
	observations := evidenceFixture(40)
	first := FormatRelevantResearchEvidence(observations, nil, "", "", 600)
	time.Sleep(10 * time.Millisecond)
	if again := FormatRelevantResearchEvidence(observations, nil, "", "", 600); again != first {
		t.Fatalf("evidence changed with wall-clock time:\n%s\n---\n%s", first, again)
	}
	if !strings.Contains(first, "pkg/file_039.go") {
		t.Fatalf("the newest observation should rank into the evidence:\n%s", first)
	}
}

// The retained index is budgeted like the rest of the evidence instead of
// growing with every observation.
func TestResearchEvidenceIndexIsBounded(t *testing.T) {
	small := FormatRelevantResearchEvidence(evidenceFixture(50), nil, "", "", 400)
	large := FormatRelevantResearchEvidence(evidenceFixture(2000), nil, "", "", 400)
	if len(large) > 3*len(small) {
		t.Fatalf("evidence grew with observation count: %d bytes for 50, %d bytes for 2000", len(small), len(large))
	}
	if !strings.Contains(large, "older observations omitted") {
		t.Fatalf("an omitted-count line is expected when the index is cut:\n%s", large)
	}
}
