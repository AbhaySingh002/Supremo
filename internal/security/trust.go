// Package security implements the workspace trust boundary. Supremo treats
// the working directory as untrusted until the user explicitly trusts it;
// the decision gates repository instruction loading, session state
// restoration, and tool approval policy.
package security

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/AbhaySingh002/supremo/internal/storage"
)

const trustFileName = "trusted_workspaces.json"

// DefaultTrustDir returns the directory holding Supremo's trust state.
// SUPREMO_DATA_DIR overrides the default (~/.supremo) so tests stay hermetic,
// mirroring state.DataDir.
func DefaultTrustDir() string {
	if custom := os.Getenv("SUPREMO_DATA_DIR"); strings.TrimSpace(custom) != "" {
		return filepath.Clean(custom)
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ".supremo"
	}
	return filepath.Join(home, ".supremo")
}

type trustFile struct {
	Version int      `json:"version"`
	Trusted []string `json:"trusted"`
}

// TrustManager persists the set of trusted absolute workspace paths in a
// local JSON file. The zero contract is fail closed: construction errors and
// unreadable state mean "nothing is trusted".
type TrustManager struct {
	mu   sync.Mutex
	file string
	set  map[string]bool
}

// NewTrustManager loads (or initializes) the trust store inside dir.
func NewTrustManager(dir string) (*TrustManager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create trust directory: %w", err)
	}
	manager := &TrustManager{file: filepath.Join(dir, trustFileName), set: map[string]bool{}}
	data, err := os.ReadFile(manager.file)
	if errors.Is(err, os.ErrNotExist) {
		return manager, nil
	}
	if err != nil {
		return nil, err
	}
	var parsed trustFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("parse %s: %w", manager.file, err)
	}
	for _, path := range parsed.Trusted {
		if cleaned := canonicalPath(path); cleaned != "" {
			manager.set[cleaned] = true
		}
	}
	return manager, nil
}

// IsTrusted reports whether path was explicitly trusted by the user.
// ponytail: no EvalSymlinks — macOS /tmp is a symlink to /private/tmp, so
// resolving would split one decision across two spellings of the same
// directory; revisit only if symlink spoofing of an already-trusted path
// becomes a realistic threat.
func (t *TrustManager) IsTrusted(path string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.set[canonicalPath(path)]
}

// Trust marks path as trusted and persists the decision.
func (t *TrustManager) Trust(path string) error { return t.setMembership(path, true) }

// Distrust removes path from the trust set and persists the change.
func (t *TrustManager) Distrust(path string) error { return t.setMembership(path, false) }

func (t *TrustManager) setMembership(path string, trusted bool) error {
	cleaned := canonicalPath(path)
	if cleaned == "" {
		return fmt.Errorf("invalid workspace path %q", path)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.set[cleaned] == trusted {
		return nil
	}
	if trusted {
		t.set[cleaned] = true
	} else {
		delete(t.set, cleaned)
	}
	return t.save()
}

func (t *TrustManager) save() error {
	list := make([]string, 0, len(t.set))
	for path := range t.set {
		list = append(list, path)
	}
	sort.Strings(list)
	data, err := json.MarshalIndent(trustFile{Version: 1, Trusted: list}, "", "  ")
	if err != nil {
		return err
	}
	return storage.WriteFileAtomic(t.file, data, 0o600)
}

func canonicalPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return abs
}
