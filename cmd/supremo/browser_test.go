package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/browser"
)

func TestBrowserCommandLine(t *testing.T) {
	for line, want := range map[string]string{
		"browser": "status", "browser install": "install", "browser update": "upgrade", "browser upgrade": "upgrade", "browser off": "off", "browser remove": "remove",
		"browser bug in the header": "", "browser compatibility": "", "fix browser": "",
	} {
		if got, ok := browserAction(strings.Fields(line)); got != want || ok != (want != "") {
			t.Errorf("supremo %s: action %q, %t", line, got, ok)
		}
	}
	manager := browser.New(t.TempDir())
	manager.Find = func() (string, error) { return "", os.ErrNotExist }
	var out bytes.Buffer
	if err := manageBrowser(context.Background(), manager, "off", &out, false); err != nil || manager.Offered() || !strings.Contains(out.String(), "supremo browser install") {
		t.Fatalf("off: %v %q", err, out.String())
	}
	manager.GOOS = "plan9"
	if err := manageBrowser(context.Background(), manager, "install", &out, false); err == nil {
		t.Fatal("installing on an unsupported system succeeded")
	}
}
