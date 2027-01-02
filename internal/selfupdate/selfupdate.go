// Package selfupdate replaces the running Supremo binary with the latest
// published GitHub release, using the same assets and checksums the install
// scripts use.
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultRepository is the release source used by the install scripts.
const DefaultRepository = "https://github.com/AbhaySingh002/Supremo"

// maxDownload bounds the archive and the extracted binary.
const maxDownload = 256 << 20

var releaseTag = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

// Updater holds everything an update depends on, so tests can point it at a
// local server and a temporary executable.
type Updater struct {
	Repository string // GitHub repository URL, without a trailing slash
	Current    string // version of the running binary, e.g. v2.1.7
	Executable string // path of the binary to replace
	GOOS       string
	GOARCH     string
	Client     *http.Client
	// Report, when set, hears about each step, on the goroutine of Run.
	Report func(Event)
	// Verify runs the downloaded binary before it replaces the current one.
	Verify func(ctx context.Context, binary, version string) error
}

// Stage names a step of an update.
type Stage int

const (
	Found       Stage = iota // Event.Name is the newest version
	Downloading              // Event.Name is the file; repeated as bytes arrive
	Downloaded
	Checked   // the download matches the published checksum
	Installed // the new binary ran and replaced the old one
)

// Event is one step of an update.
type Event struct {
	Stage       Stage
	Name        string
	Done, Total int64 // bytes; Total is 0 when the server does not say
}

// Result reports what Run found and did.
type Result struct {
	Current string
	Latest  string
	Updated bool
}

// Available reports whether Latest is newer than Current.
func (r Result) Available() bool { return Newer(r.Latest, r.Current) }

// Run resolves the latest release and, unless checkOnly is set, installs it
// over u.Executable.
func (u Updater) Run(ctx context.Context, checkOnly bool) (Result, error) {
	result := Result{Current: u.Current}
	if !releaseTag.MatchString(u.Current) {
		return result, fmt.Errorf("this is a development build (%s); update it from source, or install a release with the install script", u.Current)
	}
	asset, binaryName, err := assetName(u.GOOS, u.GOARCH)
	if err != nil {
		return result, err
	}
	latest, err := u.latest(ctx)
	if err != nil {
		return result, err
	}
	result.Latest = latest
	u.report(Event{Stage: Found, Name: latest})
	if checkOnly || !result.Available() {
		return result, nil
	}

	exe, err := filepath.EvalSymlinks(u.Executable)
	if err != nil {
		return result, fmt.Errorf("locate current binary: %w", err)
	}
	if err := checkWritable(filepath.Dir(exe)); err != nil {
		return result, err
	}
	asset = fmt.Sprintf(asset, latest)
	base := u.Repository + "/releases/download/" + latest + "/"

	archive, err := u.get(ctx, base+asset, func(done, total int64) {
		u.report(Event{Stage: Downloading, Name: asset, Done: done, Total: total})
	})
	if err != nil {
		return result, err
	}
	u.report(Event{Stage: Downloaded, Name: asset, Done: int64(len(archive)), Total: int64(len(archive))})
	sums, err := u.get(ctx, base+"checksums.txt", nil)
	if err != nil {
		return result, err
	}
	if err := verifyChecksum(archive, sums, asset); err != nil {
		return result, err
	}
	u.report(Event{Stage: Checked, Name: asset})
	binary, err := extract(archive, asset, binaryName)
	if err != nil {
		return result, err
	}
	if err := u.install(ctx, exe, binary, latest); err != nil {
		return result, err
	}
	result.Updated = true
	u.report(Event{Stage: Installed, Name: latest})
	return result, nil
}

func (u Updater) latest(ctx context.Context) (string, error) {
	return LatestTag(ctx, u.client(), u.Repository)
}

// LatestTag reads the tag that github.com/<repo>/releases/latest redirects to.
// Unlike api.github.com this is not rate limited, and unlike a version file in
// the repository it only names releases whose assets are already published.
func LatestTag(ctx context.Context, base *http.Client, repository string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, repository+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	client := *base
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("check latest release: %w", err)
	}
	resp.Body.Close()
	location, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("check latest release: no published release found (HTTP %d)", resp.StatusCode)
	}
	tag, err := url.PathUnescape(path.Base(location.Path))
	if err != nil || !releaseTag.MatchString(tag) {
		return "", fmt.Errorf("check latest release: unexpected release tag %q", path.Base(location.Path))
	}
	return tag, nil
}

func (u Updater) report(event Event) {
	if u.Report != nil {
		u.Report(event)
	}
}

// meter calls progress as bytes pass through, a few times a second.
type meter struct {
	io.Reader
	done, total int64
	progress    func(done, total int64)
	next        time.Time
}

func (m *meter) Read(buffer []byte) (int, error) {
	n, err := m.Reader.Read(buffer)
	m.done += int64(n)
	if now := time.Now(); now.After(m.next) {
		m.next = now.Add(80 * time.Millisecond)
		m.progress(m.done, m.total)
	}
	return n, err
}

// get downloads a file; progress may be nil.
func (u Updater) get(ctx context.Context, rawURL string, progress func(done, total int64)) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", path.Base(rawURL), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", path.Base(rawURL), resp.StatusCode)
	}
	var body io.Reader = resp.Body
	if progress != nil {
		body = &meter{Reader: body, total: max(0, resp.ContentLength), progress: progress}
	}
	return readLimited(body, path.Base(rawURL))
}

// install writes the new binary beside the old one, proves it runs, and only
// then swaps it in, so a failed update leaves the current binary untouched.
func (u Updater) install(ctx context.Context, exe string, binary []byte, version string) error {
	dir := filepath.Dir(exe)
	if u.GOOS == "windows" {
		_ = os.Remove(exe + ".old") // left behind by the previous update
	}
	tmp, err := os.CreateTemp(dir, ".supremo-update-*"+filepath.Ext(exe))
	if err != nil {
		return writeError(dir, err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op once renamed
	if _, err := tmp.Write(binary); err != nil {
		tmp.Close()
		return fmt.Errorf("write new binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write new binary: %w", err)
	}
	mode := os.FileMode(0o755)
	if info, err := os.Stat(exe); err == nil {
		mode = info.Mode().Perm() | 0o100
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return fmt.Errorf("make new binary executable: %w", err)
	}
	if u.Verify != nil {
		if err := u.Verify(ctx, tmpPath, version); err != nil {
			return fmt.Errorf("new binary failed its check, current version kept: %w", err)
		}
	}
	return replace(exe, tmpPath, u.GOOS)
}

// checkWritable fails before any download when the binary's directory
// cannot take the replacement.
func checkWritable(dir string) error {
	probe, err := os.CreateTemp(dir, ".supremo-update-*")
	if err != nil {
		return writeError(dir, err)
	}
	probe.Close()
	return os.Remove(probe.Name())
}

func writeError(dir string, err error) error {
	return fmt.Errorf("cannot write to %s; rerun with permission to modify it: %w", dir, err)
}

// replace swaps newPath into exe. A running executable can be renamed but
// not overwritten on Windows, so the old one moves aside first and is removed
// by the next update.
func replace(exe, newPath, goos string) error {
	if goos != "windows" {
		if err := os.Rename(newPath, exe); err != nil {
			return fmt.Errorf("replace %s: %w", exe, err)
		}
		return nil
	}
	old := exe + ".old"
	if err := os.Rename(exe, old); err != nil {
		return fmt.Errorf("move current binary aside: %w", err)
	}
	if err := os.Rename(newPath, exe); err != nil {
		if restoreErr := os.Rename(old, exe); restoreErr != nil {
			return errors.Join(fmt.Errorf("replace %s: %w", exe, err), fmt.Errorf("restore %s from %s: %w", exe, old, restoreErr))
		}
		return fmt.Errorf("replace %s: %w", exe, err)
	}
	_ = os.Remove(old) // fails while the old binary is still running
	return nil
}

// VerifyVersion runs `binary --version` and checks that it reports version.
func VerifyVersion(ctx context.Context, binary, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, binary, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("run %s --version: %w", filepath.Base(binary), err)
	}
	if got := strings.TrimSpace(string(output)); got != "supremo "+version {
		return fmt.Errorf("new binary reports %q, want %q", got, "supremo "+version)
	}
	return nil
}

func assetName(goos, goarch string) (asset, binary string, err error) {
	if goarch != "amd64" && goarch != "arm64" {
		return "", "", fmt.Errorf("no release builds for %s/%s", goos, goarch)
	}
	switch goos {
	case "linux", "darwin":
		return "supremo_%s_" + goos + "_" + goarch + ".tar.gz", "supremo", nil
	case "windows":
		return "supremo_%s_windows_" + goarch + ".zip", "supremo.exe", nil
	}
	return "", "", fmt.Errorf("no release builds for %s/%s", goos, goarch)
}

func verifyChecksum(archive, sums []byte, asset string) error {
	want, err := FindChecksum(sums, asset)
	if err != nil {
		return err
	}
	if digest := sha256.Sum256(archive); !strings.EqualFold(want, hex.EncodeToString(digest[:])) {
		return fmt.Errorf("checksum mismatch for %s; download rejected", asset)
	}
	return nil
}

// FindChecksum returns the SHA-256 that a sha256sum-style list gives asset.
func FindChecksum(sums []byte, asset string) (string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(sums))
	for scanner.Scan() {
		if fields := strings.Fields(scanner.Text()); len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == asset {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("the checksum list has no entry for %s", asset)
}

func extract(archive []byte, asset, binary string) ([]byte, error) {
	if strings.HasSuffix(asset, ".zip") {
		reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", asset, err)
		}
		for _, file := range reader.File {
			if file.Name != binary || file.FileInfo().IsDir() {
				continue
			}
			body, err := file.Open()
			if err != nil {
				return nil, fmt.Errorf("open %s in %s: %w", binary, asset, err)
			}
			defer body.Close()
			return readLimited(body, binary)
		}
		return nil, fmt.Errorf("%s does not contain %s", asset, binary)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", asset, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s does not contain %s", asset, binary)
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", asset, err)
		}
		if header.Name == binary && header.Typeflag == tar.TypeReg {
			return readLimited(tr, binary)
		}
	}
}

func readLimited(r io.Reader, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxDownload+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if len(data) > maxDownload {
		return nil, fmt.Errorf("%s is larger than %d MiB; refusing it", name, maxDownload>>20)
	}
	return data, nil
}

// Newer reports whether tag a is a higher release than tag b.
func Newer(a, b string) bool {
	pa, pb := releaseTag.FindStringSubmatch(a), releaseTag.FindStringSubmatch(b)
	if pa == nil || pb == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		na, _ := strconv.Atoi(pa[i])
		nb, _ := strconv.Atoi(pb[i])
		if na != nb {
			return na > nb
		}
	}
	return false
}

func (u Updater) client() *http.Client {
	if u.Client != nil {
		return u.Client
	}
	return &http.Client{Timeout: 5 * time.Minute}
}
