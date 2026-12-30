package browser

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AbhaySingh002/supremo/internal/selfupdate"
)

const (
	maxArchiveBytes  = 512 << 20
	maxUnpackedBytes = 2 << 30
	maxArchiveFiles  = 2000
)

// Phase names what a running setup is doing.
type Phase string

const (
	Idle        Phase = ""
	Downloading Phase = "downloading"
	Checking    Phase = "checking"
	Unpacking   Phase = "unpacking"
)

// Progress is how far a running setup has come.
type Progress struct {
	Phase Phase
	Done  int64
	Total int64
}

// Release is a published version and its download for this computer.
type Release struct {
	Version string
	Asset   string
	Size    int64 // bytes, or 0 when the server does not say
}

// downloadTransport bounds every wait except the download itself, which only
// has to keep moving (see stallReader).
func downloadTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	return transport
}

// asset names the download for this computer.
func (m *Manager) asset() (string, error) {
	machine := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[m.GOARCH]
	switch {
	case machine == "":
	case m.GOOS == "linux":
		return "obscura-" + machine + "-linux.tar.gz", nil
	case m.GOOS == "darwin":
		return "obscura-" + machine + "-macos.tar.gz", nil
	case m.GOOS == "windows":
		// There is no ARM build; Windows 11 on ARM runs the x86-64 one.
		return "obscura-x86_64-windows.zip", nil
	}
	return "", fmt.Errorf("the browser has no build for %s/%s", m.GOOS, m.GOARCH)
}

// Supported returns nil when a download exists for this computer.
func (m *Manager) Supported() error {
	_, err := m.asset()
	return err
}

// Latest looks up the newest release.
func (m *Manager) Latest(ctx context.Context) (Release, error) {
	asset, err := m.asset()
	if err != nil {
		return Release{}, err
	}
	version, err := selfupdate.LatestTag(ctx, m.Client, m.Repository)
	if err != nil {
		return Release{}, err
	}
	release := Release{Version: version, Asset: asset}
	if request, err := http.NewRequestWithContext(ctx, http.MethodHead, m.assetURL(release, asset), nil); err == nil {
		if answer, err := m.Client.Do(request); err == nil {
			answer.Body.Close()
			if answer.StatusCode == http.StatusOK {
				release.Size = max(0, answer.ContentLength)
			}
		}
	}
	return release, nil
}

func (m *Manager) assetURL(release Release, asset string) string {
	return m.Repository + "/releases/download/" + release.Version + "/" + asset
}

// Progress reports how far a running setup has come.
func (m *Manager) Progress() Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.progress
}

func (m *Manager) report(progress Progress) {
	m.mu.Lock()
	m.progress = progress
	m.mu.Unlock()
}

// Setup downloads the newest browser, or upgrades to it, and turns it on. The
// copy in use stays until the new one has proved that it runs.
func (m *Manager) Setup(ctx context.Context) (Status, error) {
	m.setup.Lock()
	defer m.setup.Unlock()
	defer m.report(Progress{})
	m.report(Progress{Phase: Downloading})

	release, err := m.Latest(ctx)
	if err != nil {
		return Status{}, err
	}
	if status := m.Status(); status.Managed && status.Version == release.Version {
		return m.finish(settings{Choice: On, Version: release.Version})
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return Status{}, fmt.Errorf("create browser folder: %w", err)
	}
	work, err := os.MkdirTemp(m.Dir, ".setup-")
	if err != nil {
		return Status{}, fmt.Errorf("create browser folder: %w", err)
	}
	defer os.RemoveAll(work)

	sums, err := m.fetchSmall(ctx, m.assetURL(release, "SHA256SUMS"))
	if err != nil {
		return Status{}, err
	}
	want, err := selfupdate.FindChecksum(sums, release.Asset)
	if err != nil {
		return Status{}, err
	}
	archive := filepath.Join(work, release.Asset)
	got, err := m.download(ctx, release, archive)
	if err != nil {
		return Status{}, err
	}
	m.report(Progress{Phase: Checking})
	if !strings.EqualFold(got, want) {
		return Status{}, fmt.Errorf("the download of %s is damaged or was changed (checksum mismatch), so it was thrown away", release.Asset)
	}
	m.report(Progress{Phase: Unpacking})
	unpacked := filepath.Join(work, "files")
	if err := unpack(ctx, archive, unpacked); err != nil {
		return Status{}, err
	}
	root, err := folderWith(unpacked, m.binaryName())
	if err != nil {
		return Status{}, err
	}
	binary := filepath.Join(root, m.binaryName())
	if err := os.Chmod(binary, 0o755); err != nil {
		return Status{}, fmt.Errorf("make the browser executable: %w", err)
	}
	m.report(Progress{Phase: Checking})
	if _, err := runVersion(ctx, binary); err != nil {
		if ctx.Err() != nil {
			return Status{}, ctx.Err()
		}
		return Status{}, fmt.Errorf("the browser does not run on this computer, so nothing was changed: %w", err)
	}

	target := filepath.Join(m.Dir, release.Version)
	if err := os.RemoveAll(target); err != nil { // left over from an interrupted setup
		return Status{}, fmt.Errorf("replace old browser files: %w", err)
	}
	if err := os.Rename(root, target); err != nil {
		return Status{}, fmt.Errorf("move the browser into place: %w", err)
	}
	return m.finish(settings{Choice: On, Version: release.Version})
}

// finish switches to the new copy, then drops pages and files of older ones.
func (m *Manager) finish(saved settings) (Status, error) {
	if err := m.save(saved); err != nil {
		return Status{}, err
	}
	m.CloseAll()
	_ = m.clean(saved.Version) // a file still in use goes with the next setup
	return m.Status(), nil
}

var versionFolder = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// clean deletes downloaded versions other than keep.
func (m *Manager) clean(keep string) error {
	entries, err := os.ReadDir(m.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var problems []error
	for _, entry := range entries {
		if entry.IsDir() && versionFolder.MatchString(entry.Name()) && entry.Name() != keep {
			problems = append(problems, os.RemoveAll(filepath.Join(m.Dir, entry.Name())))
		}
	}
	return errors.Join(problems...)
}

func (m *Manager) get(ctx context.Context, address string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	answer, err := m.Client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", path.Base(address), err)
	}
	if answer.StatusCode != http.StatusOK {
		answer.Body.Close()
		return nil, fmt.Errorf("download %s: HTTP %d", path.Base(address), answer.StatusCode)
	}
	return answer, nil
}

func (m *Manager) fetchSmall(ctx context.Context, address string) ([]byte, error) {
	answer, err := m.get(ctx, address)
	if err != nil {
		return nil, err
	}
	defer answer.Body.Close()
	return io.ReadAll(io.LimitReader(answer.Body, 1<<20))
}

// stallTimeout is how long a download may stand still.
const stallTimeout = 45 * time.Second

// download writes the release's archive to target and returns its SHA-256.
func (m *Manager) download(ctx context.Context, release Release, target string) (string, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	answer, err := m.get(ctx, m.assetURL(release, release.Asset))
	if err != nil {
		return "", err
	}
	defer answer.Body.Close()
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer file.Close()

	stalled := time.AfterFunc(stallTimeout, func() { cancel(errors.New("the connection stopped sending data")) })
	defer stalled.Stop()
	digest := sha256.New()
	total, done := max(0, answer.ContentLength), int64(0)
	count := writerFunc(func(data []byte) (int, error) {
		stalled.Reset(stallTimeout)
		done += int64(len(data))
		m.report(Progress{Phase: Downloading, Done: done, Total: total})
		return len(data), nil
	})
	if _, err := io.Copy(io.MultiWriter(file, digest, count), io.LimitReader(answer.Body, maxArchiveBytes+1)); err != nil {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		return "", fmt.Errorf("download %s: %w", release.Asset, err)
	}
	if done > maxArchiveBytes {
		return "", fmt.Errorf("%s is larger than expected; refusing it", release.Asset)
	}
	return hex.EncodeToString(digest.Sum(nil)), file.Close()
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(data []byte) (int, error) { return f(data) }

// unpack extracts regular files only, and only below target.
func unpack(ctx context.Context, archive, target string) error {
	var files, size int64
	write := func(name string, content io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if files++; files > maxArchiveFiles {
			return errors.New("the browser archive holds too many files; refusing it")
		}
		local := filepath.FromSlash(name)
		if !filepath.IsLocal(local) {
			return fmt.Errorf("the browser archive holds an unsafe path %q; refusing it", name)
		}
		destination := filepath.Join(target, local)
		if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
			return err
		}
		file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(file, io.LimitReader(content, maxUnpackedBytes-size+1))
		if size += n; size > maxUnpackedBytes {
			copyErr = errors.New("the browser archive is larger than expected; refusing it")
		}
		return errors.Join(copyErr, file.Close())
	}

	if strings.HasSuffix(archive, ".zip") {
		reader, err := zip.OpenReader(archive)
		if err != nil {
			return fmt.Errorf("open the browser archive: %w", err)
		}
		defer reader.Close()
		for _, entry := range reader.File {
			if !entry.Mode().IsRegular() {
				continue
			}
			content, err := entry.Open()
			if err != nil {
				return fmt.Errorf("read the browser archive: %w", err)
			}
			err = write(entry.Name, content)
			content.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}

	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("open the browser archive: %w", err)
	}
	defer compressed.Close()
	for reader := tar.NewReader(compressed); ; {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the browser archive: %w", err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		if err := write(header.Name, reader); err != nil {
			return err
		}
	}
}

// folderWith finds the folder that holds name, at the top or one level down.
func folderWith(root, name string) (string, error) {
	candidates := []string{filepath.Join(root, name)}
	if nested, err := filepath.Glob(filepath.Join(root, "*", name)); err == nil {
		candidates = append(candidates, nested...)
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return filepath.Dir(candidate), nil
		}
	}
	return "", fmt.Errorf("the download does not contain %s", name)
}
