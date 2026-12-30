package browser

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as the browser, so installs and pages run a real
// child process.
func TestMain(m *testing.M) {
	if version := os.Getenv("FAKE_OBSCURA"); version != "" {
		fakeObscura(version)
		return
	}
	os.Exit(m.Run())
}

func fakeObscura(version string) {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println("obscura", version)
		return
	}
	visited := "nothing"
	for scanner := bufio.NewScanner(os.Stdin); scanner.Scan(); {
		var message struct {
			ID     *int64 `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &message) != nil || message.ID == nil {
			continue
		}
		text := ""
		switch message.Params.Name {
		case "browser_navigate":
			visited = fmt.Sprint(message.Params.Arguments["url"])
			text = "Navigated to " + visited
		case "crash":
			os.Exit(3)
		case "stuck":
			continue
		case "environment":
			text = strings.Join(os.Environ(), "\n")
		default:
			text = "on " + visited
		}
		answer, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": *message.ID, "result": map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}})
		fmt.Println(string(answer))
	}
}

// program is a script that runs the test binary as the given version.
func program(t *testing.T, version string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("#!/bin/sh\nFAKE_OBSCURA=%s exec '%s' \"$@\"\n", version, self)
}

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)
	for name, content := range files {
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = archive.Write([]byte(content))
	}
	_ = archive.WriteHeader(&tar.Header{Name: "link", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink})
	_ = archive.Close()
	_ = compressed.Close()
	return out.Bytes()
}

// releases serves one published version, the way GitHub does.
type releases struct {
	version string
	assets  map[string][]byte
	sums    string // replaces the honest checksum list
}

func (r *releases) manager(t *testing.T) *Manager {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in browser is a shell script")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch name := filepath.Base(request.URL.Path); {
		case strings.HasSuffix(request.URL.Path, "/releases/latest"):
			http.Redirect(w, request, "/releases/tag/"+r.version, http.StatusFound)
		case name == "SHA256SUMS" && r.sums != "":
			fmt.Fprint(w, r.sums)
		case name == "SHA256SUMS":
			for asset, data := range r.assets {
				fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(data), asset)
			}
		case r.assets[name] != nil:
			w.Header().Set("Content-Length", fmt.Sprint(len(r.assets[name])))
			_, _ = w.Write(r.assets[name])
		default:
			http.NotFound(w, request)
		}
	}))
	t.Cleanup(server.Close)
	manager := New(t.TempDir())
	manager.Repository, manager.GOOS, manager.GOARCH = server.URL, "linux", "amd64"
	manager.Find = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(manager.CloseAll)
	return manager
}

const linuxAsset = "obscura-x86_64-linux.tar.gz"

func published(t *testing.T, number string) *releases {
	return &releases{version: "v" + number, assets: map[string][]byte{linuxAsset: tarball(t, map[string]string{"obscura": program(t, number), "obscura-worker": "helper"})}}
}

func TestEverySystemGetsItsOwnDownload(t *testing.T) {
	for system, want := range map[[2]string]string{
		{"darwin", "arm64"}: "obscura-aarch64-macos.tar.gz", {"darwin", "amd64"}: "obscura-x86_64-macos.tar.gz",
		{"linux", "arm64"}: "obscura-aarch64-linux.tar.gz", {"linux", "amd64"}: linuxAsset,
		{"windows", "amd64"}: "obscura-x86_64-windows.zip", {"windows", "arm64"}: "obscura-x86_64-windows.zip",
		{"freebsd", "amd64"}: "", {"linux", "386"}: "",
	} {
		manager := &Manager{GOOS: system[0], GOARCH: system[1]}
		if got, err := manager.asset(); got != want || (err == nil) != (want != "") {
			t.Errorf("%v: asset %q, error %v; want %q", system, got, err, want)
		}
	}
}

func TestSetupUpgradeAndRemove(t *testing.T) {
	source := published(t, "0.3.0")
	manager := source.manager(t)
	if manager.Ready() || manager.Status().Choice != Undecided {
		t.Fatal("a new user has no browser, but may be asked")
	}
	status, err := manager.Setup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Ready() || !status.Managed || status.Version != "v0.3.0" || manager.Progress() != (Progress{}) {
		t.Fatalf("after setup: %+v, progress %+v", status, manager.Progress())
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(status.Path), "link")); err == nil {
		t.Fatal("a link from the archive was created")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(status.Path), "obscura-worker")); err != nil {
		t.Fatal("the files next to the browser are missing")
	}

	newer := published(t, "0.4.0")
	source.version, source.assets = newer.version, newer.assets
	release, err := manager.Latest(context.Background())
	if err != nil || !status.Upgradable(release.Version) || release.Size != int64(len(newer.assets[linuxAsset])) {
		t.Fatalf("latest = %+v, %v", release, err)
	}
	if status, err = manager.Setup(context.Background()); err != nil || status.Version != "v0.4.0" {
		t.Fatalf("upgrade: %+v, %v", status, err)
	}
	if entries, _ := filepath.Glob(filepath.Join(manager.Dir, "*")); len(entries) != 2 {
		t.Fatalf("old files were left behind: %v", entries)
	}
	if err := manager.Remove(); err != nil {
		t.Fatal(err)
	}
	if status := manager.Status(); status.Choice != Off || status.Path != "" {
		t.Fatal("the browser is still there after it was removed")
	}
}

func TestABadDownloadChangesNothing(t *testing.T) {
	good := program(t, "0.3.0")
	for name, bad := range map[string]*releases{
		"wrong checksum":   {assets: map[string][]byte{linuxAsset: tarball(t, map[string]string{"obscura": good})}, sums: strings.Repeat("0", 64) + "  " + linuxAsset + "\n"},
		"no checksum":      {assets: map[string][]byte{linuxAsset: tarball(t, map[string]string{"obscura": good})}, sums: "nothing here\n"},
		"escaping path":    {assets: map[string][]byte{linuxAsset: tarball(t, map[string]string{"../../evil": "x", "obscura": good})}},
		"no browser in it": {assets: map[string][]byte{linuxAsset: tarball(t, map[string]string{"readme": "hi"})}},
		"does not run":     {assets: map[string][]byte{linuxAsset: tarball(t, map[string]string{"obscura": "#!/bin/sh\necho needs a newer system >&2\nexit 1\n"})}},
		"missing asset":    {assets: map[string][]byte{}},
	} {
		t.Run(name, func(t *testing.T) {
			bad.version = "v9.9.9"
			manager := bad.manager(t)
			if _, err := manager.Setup(context.Background()); err == nil {
				t.Fatal("setup accepted it")
			}
			left, _ := os.ReadDir(manager.Dir)
			if manager.Status().Choice != Undecided || len(left) != 0 {
				t.Fatalf("a failed setup left ready=%t files=%v", manager.Ready(), left)
			}
		})
	}
}

func TestZipArchivesUnpack(t *testing.T) {
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	for _, name := range []string{"obscura/obscura.exe", "obscura/runtime.dll"} {
		file, _ := archive.Create(name)
		_, _ = file.Write([]byte(name))
	}
	_ = archive.Close()
	path := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(path, data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "files")
	if err := unpack(context.Background(), path, target); err != nil {
		t.Fatal(err)
	}
	root, err := folderWith(target, "obscura.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "runtime.dll")); err != nil {
		t.Fatal("Windows needs the libraries next to the program")
	}
}

func TestTheUsersOwnCopyIsUsedOnlyWithTheirSay(t *testing.T) {
	manager := published(t, "0.3.0").manager(t)
	own := filepath.Join(t.TempDir(), "obscura")
	if err := os.WriteFile(own, []byte(program(t, "0.2.9")), 0o755); err != nil {
		t.Fatal(err)
	}
	manager.Find = func() (string, error) { return own, nil }
	if status := manager.Status(); status.Ready() || status.Path != own || status.Version != "v0.2.9" || status.Managed {
		t.Fatalf("status = %+v", status)
	}
	if err := manager.UseInstalled(); err != nil || !manager.Ready() {
		t.Fatalf("ready=%t err=%v", manager.Ready(), err)
	}
	if err := manager.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own); err != nil || manager.Ready() {
		t.Fatal("removing must not touch the user's copy, but must stop using it")
	}
}

func TestChatsHaveTheirOwnPagesAndNoSecrets(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "sk-secret")
	manager := published(t, "0.3.0").manager(t)
	ctx := context.Background()
	if _, err := manager.Setup(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Call(ctx, "one", false, "read", nil); err != ErrNoPage {
		t.Fatalf("reading before opening: %v", err)
	}
	visit := func(chat, url string) {
		t.Helper()
		if _, err := manager.Call(ctx, chat, true, "browser_navigate", map[string]any{"url": url}); err != nil {
			t.Fatal(err)
		}
	}
	visit("one", "https://one.example")
	visit("two", "https://two.example")
	if result, err := manager.Call(ctx, "one", false, "read", nil); err != nil || result.Text != "on https://one.example" {
		t.Fatalf("chat one sees %q, %v", result.Text, err)
	}
	if result, _ := manager.Call(ctx, "one", false, "environment", nil); strings.Contains(result.Text, "sk-secret") || !strings.Contains(result.Text, "PATH=") {
		t.Fatalf("the browser's environment: %q", result.Text)
	}
	if _, err := manager.Call(ctx, "one", false, "crash", nil); err == nil {
		t.Fatal("a crash was not reported")
	}
	if _, err := manager.Call(ctx, "one", false, "read", nil); err != ErrNoPage {
		t.Fatalf("after a crash: %v", err)
	}
	visit("one", "https://again.example")
	manager.CallTimeout = 100 * time.Millisecond
	if _, err := manager.Call(ctx, "one", false, "stuck", nil); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("a stuck page: %v", err)
	}
	manager.CallTimeout = callTimeout
	manager.CloseAll()
	if _, err := manager.Call(ctx, "two", false, "read", nil); err != ErrNoPage {
		t.Fatalf("after closing: %v", err)
	}
}
