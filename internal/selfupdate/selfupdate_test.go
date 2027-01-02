package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const newBinary = "new supremo binary"

type fakeRelease struct {
	latest    string
	assets    map[string][]byte
	downloads int
}

func (f *fakeRelease) serve(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/owner/repo/releases/latest" {
			http.Redirect(w, r, "/owner/repo/releases/tag/"+f.latest, http.StatusFound)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/owner/repo/releases/download/"+f.latest+"/")
		body, ok := f.assets[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		f.downloads++
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return server
}

func newRelease(t *testing.T, version, asset string, archive []byte) *fakeRelease {
	t.Helper()
	sum := sha256.Sum256(archive)
	return &fakeRelease{latest: version, assets: map[string][]byte{
		asset:           archive,
		"checksums.txt": fmt.Appendf(nil, "%s  %s\n", hex.EncodeToString(sum[:]), asset),
	}}
}

func tarGz(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipped(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newUpdater(t *testing.T, server *httptest.Server, goos, exeName string) (Updater, string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), exeName)
	if err := os.WriteFile(exe, []byte("old supremo binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	return Updater{
		Repository: server.URL + "/owner/repo",
		Current:    "v2.1.7",
		Executable: exe,
		GOOS:       goos,
		GOARCH:     "arm64",
		Client:     server.Client(),
		Verify:     func(context.Context, string, string) error { return nil },
	}, exe
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRunInstallsVerifiedRelease(t *testing.T) {
	release := newRelease(t, "v2.1.8", "supremo_v2.1.8_linux_arm64.tar.gz", tarGz(t, "supremo", newBinary))
	updater, exe := newUpdater(t, release.serve(t), "linux", "supremo")
	var verified string
	updater.Verify = func(_ context.Context, binary, version string) error {
		if readFile(t, binary) != newBinary {
			t.Errorf("verified a binary with unexpected contents")
		}
		verified = version
		return nil
	}

	var stages []Stage
	updater.Report = func(event Event) {
		if len(stages) == 0 || stages[len(stages)-1] != event.Stage {
			stages = append(stages, event.Stage)
		}
	}

	result, err := updater.Run(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Updated || result.Latest != "v2.1.8" || verified != "v2.1.8" {
		t.Fatalf("result=%+v verified=%q", result, verified)
	}
	if want := []Stage{Found, Downloading, Downloaded, Checked, Installed}; !slices.Equal(stages, want) {
		t.Fatalf("reported stages %v, want %v", stages, want)
	}
	if got := readFile(t, exe); got != newBinary {
		t.Fatalf("binary = %q, want the new release", got)
	}
	if info, err := os.Stat(exe); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0) {
		t.Fatalf("installed binary is not executable: %v %v", info.Mode(), err)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".supremo-update-*")); len(leftovers) > 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}

func TestRunKeepsCurrentBinaryWhenDownloadIsUntrusted(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tamper func(*fakeRelease)
		verify error
	}{
		{name: "checksum mismatch", tamper: func(f *fakeRelease) {
			f.assets["supremo_v2.1.8_linux_arm64.tar.gz"] = tarGz(t, "supremo", "tampered")
		}},
		{name: "missing checksum entry", tamper: func(f *fakeRelease) { f.assets["checksums.txt"] = []byte("abc  other.tar.gz\n") }},
		{name: "binary fails its check", verify: errors.New("exec format error")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := newRelease(t, "v2.1.8", "supremo_v2.1.8_linux_arm64.tar.gz", tarGz(t, "supremo", newBinary))
			if tc.tamper != nil {
				tc.tamper(release)
			}
			updater, exe := newUpdater(t, release.serve(t), "linux", "supremo")
			updater.Verify = func(context.Context, string, string) error { return tc.verify }

			if _, err := updater.Run(context.Background(), false); err == nil {
				t.Fatal("expected the update to be rejected")
			}
			if got := readFile(t, exe); got != "old supremo binary" {
				t.Fatalf("current binary was modified: %q", got)
			}
			if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".supremo-update-*")); len(leftovers) > 0 {
				t.Fatalf("temporary files left behind: %v", leftovers)
			}
		})
	}
}

func TestRunInstallsWindowsZipAndCleansPreviousBackup(t *testing.T) {
	release := newRelease(t, "v2.1.8", "supremo_v2.1.8_windows_arm64.zip", zipped(t, "supremo.exe", newBinary))
	updater, exe := newUpdater(t, release.serve(t), "windows", "supremo.exe")
	if err := os.WriteFile(exe+".old", []byte("stale"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := updater.Run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, exe); got != newBinary {
		t.Fatalf("binary = %q, want the new release", got)
	}
	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Fatalf("backup of the previous binary was not removed: %v", err)
	}
}

func TestRunChecksWithoutDownloading(t *testing.T) {
	for _, tc := range []struct {
		name, current string
		checkOnly     bool
		wantAvailable bool
	}{
		{name: "check only", current: "v2.1.7", checkOnly: true, wantAvailable: true},
		{name: "already latest", current: "v2.1.8"},
		{name: "ahead of latest", current: "v2.2.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := newRelease(t, "v2.1.8", "supremo_v2.1.8_linux_arm64.tar.gz", tarGz(t, "supremo", newBinary))
			updater, exe := newUpdater(t, release.serve(t), "linux", "supremo")
			updater.Current = tc.current

			result, err := updater.Run(context.Background(), tc.checkOnly)
			if err != nil {
				t.Fatal(err)
			}
			if result.Updated || result.Available() != tc.wantAvailable || release.downloads != 0 {
				t.Fatalf("result=%+v available=%v downloads=%d", result, result.Available(), release.downloads)
			}
			if got := readFile(t, exe); got != "old supremo binary" {
				t.Fatalf("binary changed: %q", got)
			}
		})
	}
}

func TestRunRefusesDevelopmentBuildsAndUnknownPlatforms(t *testing.T) {
	release := newRelease(t, "v2.1.8", "supremo_v2.1.8_linux_arm64.tar.gz", tarGz(t, "supremo", newBinary))
	server := release.serve(t)

	dev, _ := newUpdater(t, server, "linux", "supremo")
	dev.Current = "dev"
	if _, err := dev.Run(context.Background(), false); err == nil || !strings.Contains(err.Error(), "development build") {
		t.Fatalf("dev build err = %v", err)
	}
	other, _ := newUpdater(t, server, "freebsd", "supremo")
	if _, err := other.Run(context.Background(), false); err == nil {
		t.Fatal("expected an unsupported platform to fail")
	}
}

func TestNewerComparesNumerically(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"v2.1.10", "v2.1.9", true},
		{"v2.1.8", "v2.1.8", false},
		{"v2.1.7", "v2.1.8", false},
		{"v3.0.0", "v2.9.9", true},
		{"dev", "v2.1.8", false},
	} {
		if got := Newer(tc.a, tc.b); got != tc.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestVerifyVersionRunsBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the fake binary")
	}
	script := filepath.Join(t.TempDir(), "supremo")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho supremo v2.1.8\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := VerifyVersion(context.Background(), script, "v2.1.8"); err != nil {
		t.Fatal(err)
	}
	if err := VerifyVersion(context.Background(), script, "v2.1.9"); err == nil {
		t.Fatal("expected a version mismatch to fail")
	}
}

func TestRunFailsBeforeDownloadWhenDirectoryIsReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions differ on Windows")
	}
	release := newRelease(t, "v2.1.8", "supremo_v2.1.8_linux_arm64.tar.gz", tarGz(t, "supremo", newBinary))
	updater, exe := newUpdater(t, release.serve(t), "linux", "supremo")
	dir := filepath.Dir(exe)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		t.Skip("running with privileges that ignore directory permissions")
	}

	if _, err := updater.Run(context.Background(), false); err == nil || !strings.Contains(err.Error(), "cannot write") {
		t.Fatalf("err = %v, want a permission error", err)
	}
	if release.downloads != 0 {
		t.Fatalf("downloaded %d files before checking permissions", release.downloads)
	}
}
