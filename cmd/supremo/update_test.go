package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/AbhaySingh002/supremo/internal/browser"
	"github.com/AbhaySingh002/supremo/internal/selfupdate"
)

func TestUpdateCoversTheObscuraInUse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in browser is a shell script")
	}
	const asset = "obscura-x86_64-linux.tar.gz"
	obscura, broken := "v0.1.0", false
	archive := func() []byte {
		var data bytes.Buffer
		script := "#!/bin/sh\necho obscura " + strings.TrimPrefix(obscura, "v") + "\n"
		zipped := gzip.NewWriter(&data)
		files := tar.NewWriter(zipped)
		_ = files.WriteHeader(&tar.Header{Name: "obscura", Mode: 0o755, Size: int64(len(script)), Typeflag: tar.TypeReg})
		_, _ = files.Write([]byte(script))
		_ = files.Close()
		_ = zipped.Close()
		return data.Bytes()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/supremo/releases/latest":
			http.Redirect(w, request, "/tag/v1.0.0", http.StatusFound)
		case request.URL.Path == "/obscura/releases/latest":
			http.Redirect(w, request, "/tag/"+obscura, http.StatusFound)
		case path.Base(request.URL.Path) == "SHA256SUMS" && broken:
			fmt.Fprintf(w, "%064d  %s\n", 0, asset)
		case path.Base(request.URL.Path) == "SHA256SUMS":
			fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(archive()), asset)
		case path.Base(request.URL.Path) == asset:
			_, _ = w.Write(archive())
		default:
			http.NotFound(w, request)
		}
	}))
	defer server.Close()

	manager := browser.New(t.TempDir())
	manager.Repository, manager.GOOS, manager.GOARCH = server.URL+"/obscura", "linux", "amd64"
	manager.Find = func() (string, error) { return "", os.ErrNotExist }
	run := func(name string, checkOnly bool, version string, wants ...string) {
		t.Helper()
		var out bytes.Buffer
		err := update(context.Background(), selfupdate.Updater{
			Repository: server.URL + "/supremo", Current: "v1.0.0", GOOS: "linux", GOARCH: "amd64",
		}, manager, checkOnly, newStepPrinter(&out, false))
		text := out.String() + fmt.Sprint(err)
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s: missing %q in\n%s", name, want, text)
			}
		}
		if version == "" && strings.Contains(text, "Obscura") {
			t.Errorf("%s: Obscura is not in use, but it was mentioned:\n%s", name, text)
		}
		if got := manager.Status().Version; got != version {
			t.Errorf("%s: Obscura is %q, want %q", name, got, version)
		}
	}

	run("never added", false, "", "You have the newest Supremo.")
	if _, err := manager.Setup(context.Background()); err != nil {
		t.Fatal(err)
	}
	run("newest", false, "v0.1.0", "Obscura   v0.1.0, the newest", "You have the newest Supremo.")

	obscura = "v0.2.0"
	run("check", true, "v0.1.0", "Available: Obscura v0.2.0. Get it with: supremo update")
	if err := manager.SetWeb(false); err != nil {
		t.Fatal(err)
	}
	run("web off", false, "v0.1.0", "You have the newest Supremo.")
	if manager.WebAllowed() {
		t.Fatal("the update turned web access back on")
	}
	if err := manager.SetWeb(true); err != nil {
		t.Fatal(err)
	}
	broken = true
	run("damaged", false, "v0.1.0", "Obscura was left as it was", "checksum mismatch", "You have the newest Supremo.", "<nil>")
	broken = false
	run("update", false, "v0.2.0", "Updated to Obscura v0.2.0.")

	own := filepath.Join(t.TempDir(), "obscura")
	if err := os.WriteFile(own, []byte("#!/bin/sh\necho obscura 0.1.5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := manager.Remove(); err != nil {
		t.Fatal(err)
	}
	manager.Find = func() (string, error) { return own, nil }
	if err := manager.UseInstalled(); err != nil {
		t.Fatal(err)
	}
	run("the user's own copy", false, "v0.1.5", "installed by you. For v0.2.0: supremo browser upgrade", "You have the newest Supremo.")
}
