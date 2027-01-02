package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStepsArePlainWithoutATerminal(t *testing.T) {
	var out bytes.Buffer
	steps := newStepPrinter(&out, false)
	steps.title("Update")
	steps.progress("Downloading", 5, 10)
	steps.info("Installed", "v1.0.0")
	steps.done("Checksum verified")
	if got, want := out.String(), "\n  SUPREMO · Update\n\n  · Installed v1.0.0\n  ✓ Checksum verified\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestProgressBarRedrawsOneLine(t *testing.T) {
	var out bytes.Buffer
	steps := newStepPrinter(&out, true)
	for _, done := range []int64{0, 5_000_000, 10_000_000, 12_000_000} { // more than announced
		steps.progress("Downloading", done, 10_000_000)
	}
	steps.progress("Checking", 0, 0)
	frames := strings.Split(ansi.Strip(out.String()), "\r")
	if strings.Contains(out.String(), "\n") || len(frames) != 6 {
		t.Fatalf("the bar left its line: %q", frames)
	}
	for i, want := range []string{"  0%  0.0 MB of 10.0 MB", " 50%  5.0 MB of 10.0 MB", "100%", "100%", "Checking…"} {
		if !strings.Contains(frames[i+1], want) {
			t.Errorf("frame %d = %q, want %q", i, frames[i+1], want)
		}
	}
	if half := strings.Count(frames[2], "█"); half != 12 {
		t.Errorf("half a bar has %d of 24 cells", half)
	}
}
