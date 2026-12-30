// Package browser sets up and runs the optional web browser, Obscura. Nothing
// here happens until the user agrees: the browser is a separate program that
// Supremo downloads into its own data folder, or finds already installed.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/AbhaySingh002/supremo/internal/selfupdate"
)

// DefaultRepository is where Obscura is published.
const DefaultRepository = "https://github.com/h4ckf0r0day/obscura"

// Choice is the user's answer about the browser.
type Choice string

const (
	Undecided Choice = ""
	On        Choice = "on"  // yes: pages open in Obscura
	Off       Choice = "off" // no: pages are read without a browser
)

// Status describes the browser on this computer.
type Status struct {
	Choice  Choice
	WebOff  bool   // no web access at all, with or without the browser
	Path    string // empty when no copy was found
	Version string // such as v0.3.0
	Managed bool   // Supremo downloaded this copy, so it can upgrade and remove it
}

// Ready reports whether the agent may use the browser now.
func (s Status) Ready() bool { return s.Choice == On && s.Path != "" && !s.WebOff }

// Manager owns the browser's files and the user's choice about it.
type Manager struct {
	Dir        string // Supremo's own folder for the browser
	Repository string
	GOOS       string
	GOARCH     string
	Client     *http.Client
	// Find locates a copy the user installed themselves.
	Find func() (string, error)
	// CallTimeout bounds one action on a page.
	CallTimeout time.Duration

	setup    sync.Mutex // one download at a time
	mu       sync.Mutex
	progress Progress
	versions map[string]string // reported version per path
	pages    map[string]*page
}

// New returns a manager for the browser below Supremo's data folder.
func New(dataDir string) *Manager {
	return &Manager{
		Dir: filepath.Join(dataDir, "browser"), Repository: DefaultRepository, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Client: &http.Client{Transport: downloadTransport()}, CallTimeout: callTimeout,
		Find: func() (string, error) { return exec.LookPath("obscura") },
	}
}

// settings is the small file that outlives a Supremo process.
type settings struct {
	Choice  Choice `json:"choice"`
	WebOff  bool   `json:"web_off,omitempty"`
	Version string `json:"version,omitempty"` // the downloaded copy in use
}

func (m *Manager) settingsPath() string { return filepath.Join(m.Dir, "browser.json") }

func (m *Manager) load() settings {
	var saved settings
	if data, err := os.ReadFile(m.settingsPath()); err == nil {
		_ = json.Unmarshal(data, &saved)
	}
	return saved
}

func (m *Manager) save(saved settings) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return fmt.Errorf("create browser folder: %w", err)
	}
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(m.Dir, ".browser-*.json")
	if err != nil {
		return fmt.Errorf("save browser choice: %w", err)
	}
	defer os.Remove(temporary.Name()) // no-op once renamed
	_, writeErr := temporary.Write(data)
	if err := errors.Join(writeErr, temporary.Close()); err != nil {
		return fmt.Errorf("save browser choice: %w", err)
	}
	if err := os.Rename(temporary.Name(), m.settingsPath()); err != nil {
		return fmt.Errorf("save browser choice: %w", err)
	}
	return nil
}

func (m *Manager) binaryName() string {
	if m.GOOS == "windows" {
		return "obscura.exe"
	}
	return "obscura"
}

// Status looks at the disk each time, so a change made by another Supremo or
// by `supremo browser` is seen at once.
func (m *Manager) Status() Status {
	saved := m.load()
	status := Status{Choice: saved.Choice, WebOff: saved.WebOff}
	if saved.Version != "" {
		path := filepath.Join(m.Dir, saved.Version, m.binaryName())
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			status.Path, status.Version, status.Managed = path, saved.Version, true
			return status
		}
	}
	if m.Find != nil {
		if path, err := m.Find(); err == nil {
			status.Path, status.Version = path, m.versionOf(path)
		}
	}
	return status
}

// Ready reports whether the agent may use the browser now.
func (m *Manager) Ready() bool { return m != nil && m.Status().Ready() }

var versionNumber = regexp.MustCompile(`\d+\.\d+\.\d+`)

// versionOf asks a copy the user installed for its version, once.
func (m *Manager) versionOf(path string) string {
	m.mu.Lock()
	version, known := m.versions[path]
	m.mu.Unlock()
	if known {
		return version
	}
	if output, err := runVersion(context.Background(), path); err == nil {
		if number := versionNumber.FindString(output); number != "" {
			version = "v" + number
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.versions == nil {
		m.versions = make(map[string]string)
	}
	m.versions[path] = version
	return version
}

func runVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, path, "--version")
	command.Env = childEnvironment()
	output, err := command.CombinedOutput()
	if err != nil {
		if detail := strings.TrimSpace(string(output)); detail != "" {
			return "", fmt.Errorf("%w: %s", err, firstLine(detail))
		}
		return "", err
	}
	return string(output), nil
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}

// childEnvironment is what the browser may know about the user's environment:
// enough to run, and none of their API keys.
func childEnvironment() []string {
	var kept []string
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "TEMP", "TMP", "LANG", "LC_ALL", "SystemRoot", "SYSTEMROOT", "WINDIR", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		if value, ok := os.LookupEnv(name); ok {
			kept = append(kept, name+"="+value)
		}
	}
	return kept
}

// WebAllowed reports whether the agent may reach the web at all.
func (m *Manager) WebAllowed() bool { return m == nil || !m.load().WebOff }

// SetWeb turns all web access on or off. It keeps the answer about the browser,
// so turning the web on again brings back the reader the user had.
func (m *Manager) SetWeb(on bool) error {
	if !on {
		m.CloseAll()
	}
	saved := m.load()
	saved.WebOff = !on
	return m.save(saved)
}

// UseInstalled opens pages in the copy that is already here.
func (m *Manager) UseInstalled() error {
	if m.Status().Path == "" {
		return errors.New("no browser is installed yet")
	}
	saved := m.load()
	saved.Choice, saved.WebOff = On, false
	return m.save(saved)
}

// Decline reads pages without the browser. A downloaded copy stays for later.
func (m *Manager) Decline() error {
	m.CloseAll()
	saved := m.load()
	saved.Choice = Off
	return m.save(saved)
}

// Remove deletes everything Supremo downloaded and goes back to reading pages
// without a browser. A copy the user installed is never touched.
func (m *Manager) Remove() error {
	m.setup.Lock()
	defer m.setup.Unlock()
	m.CloseAll()
	if err := m.save(settings{Choice: Off, WebOff: !m.WebAllowed()}); err != nil {
		return err
	}
	return m.clean("")
}

// Upgradable reports whether latest is newer than the copy in use.
func (s Status) Upgradable(latest string) bool {
	return s.Path != "" && selfupdate.Newer(latest, s.Version)
}
