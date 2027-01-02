package state

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// The journal makes a workspace store durable. Every mutation is appended as
// one JSON line before it is applied in memory, so a failed write fails the
// operation (fail closed) and a restart rebuilds the same state by replaying
// the file. Records are whole values (latest wins), which keeps replay simple
// and lets compaction drop superseded versions.
const (
	journalFile    = "journal.jsonl"
	journalLock    = "lock"
	journalObjects = "objects"

	recordEvent            = "event"
	recordSession          = "session"
	recordMessage          = "message"
	recordMessagesArchived = "messages_archived"
	recordDocument         = "document"
	recordArtifact         = "artifact"
	recordFileVersion      = "file_version"
	recordFileRename       = "file_rename"
	recordMemory           = "memory"
	recordWorkspaceRev     = "workspace_revision"
)

// journalCompactMinBytes: compact on open once superseded records dominate a
// journal at least this large. A variable so tests can exercise compaction.
var journalCompactMinBytes int64 = 4 << 20

// gateEventTypes are lifecycle boundaries that recovery depends on. They are
// fsynced so they survive power loss, not only a process crash.
var gateEventTypes = map[string]bool{
	"run/message.queued": true, "run/start": true, "run/end": true, "tool/call": true,
	"interaction/requested": true, "interaction/resolved": true,
	"subagent/message.queued": true, "subagent/run.end": true,
}

type journalRecord struct {
	Kind string          `json:"k"`
	Data json.RawMessage `json:"d"`
}

type fileVersionRecord struct {
	Path    string      `json:"path"`
	FileID  string      `json:"file_id"`
	Version FileVersion `json:"version"`
}

type fileRenameRecord struct {
	OldPath string `json:"old_path"`
	NewPath string `json:"new_path"`
}

type archivedMessagesRecord struct {
	SessionID string `json:"session_id"`
}

type journal struct {
	path   string
	file   *os.File
	size   int64 // whole records only
	broken error // set when half a record could not be removed
}

// ErrInUse means that another Supremo process has the workspace's history open.
var ErrInUse = errors.New("another Supremo is open in this folder")

// WorkspaceDataDir is where a workspace's durable state lives: outside the
// repository, under the user's Supremo data directory.
func WorkspaceDataDir(dataDir, root string) (string, error) {
	clean, err := canonicalRoot(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "workspaces", workspaceIDFor(clean)), nil
}

// OpenDurable opens the workspace store backed by a journal under dataDir and
// replays it. Later Open calls for the same workspace return this instance,
// so only the composition root needs to choose durability. It returns ErrInUse
// while another process has the journal: two writers would lose chats and run
// queued prompts twice.
func OpenDurable(root, dataDir string) (*Store, error) {
	clean, err := canonicalRoot(root)
	if err != nil {
		return nil, err
	}
	repositories.Lock()
	defer repositories.Unlock()
	if existing := repositories.byRoot[clean]; existing != nil {
		if existing.journal == nil {
			return nil, errors.New("workspace state is already open without durability")
		}
		return existing, nil
	}
	dir := filepath.Join(dataDir, "workspaces", workspaceIDFor(clean))
	if err := os.MkdirAll(filepath.Join(dir, journalObjects), 0o700); err != nil {
		return nil, fmt.Errorf("create workspace data directory: %w", err)
	}
	lock, err := lockFile(filepath.Join(dir, journalLock))
	if err != nil {
		return nil, fmt.Errorf("lock workspace history: %w", err)
	}
	store := newStore(clean, filepath.Join(dir, journalObjects))
	store.durable = true
	j, err := store.loadJournal(filepath.Join(dir, journalFile))
	if err != nil {
		lock.Close()
		return nil, err
	}
	store.journal, store.lock = j, lock
	repositories.byRoot[clean] = store
	return store, nil
}

// RemoveWorkspaceData deletes a workspace's durable state. The store must be
// closed first. It returns ErrInUse while another process has it open.
func RemoveWorkspaceData(root, dataDir string) error {
	dir, err := WorkspaceDataDir(dataDir, root)
	if err != nil {
		return err
	}
	lock, err := lockFile(filepath.Join(dir, journalLock))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock workspace history: %w", err)
	}
	lock.Close() // Windows cannot delete an open file
	return os.RemoveAll(dir)
}

// journalLocked appends one record. It is a no-op for an in-memory store.
func (s *Store) journalLocked(kind string, value any, sync bool) error {
	if s.journal == nil {
		return nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode %s record: %w", kind, err)
	}
	line, err := json.Marshal(journalRecord{Kind: kind, Data: data})
	if err != nil {
		return fmt.Errorf("encode %s record: %w", kind, err)
	}
	return s.journal.append(append(line, '\n'), sync)
}

func (j *journal) append(line []byte, sync bool) error {
	if j.broken != nil {
		return j.broken
	}
	_, err := j.file.Write(line)
	if err == nil && sync {
		err = j.file.Sync()
	}
	if err == nil {
		j.size += int64(len(line))
		return nil
	}
	return j.cut(fmt.Errorf("write workspace journal: %w", err))
}

// cut removes what a failed write, such as on a full disk, left behind: a
// record after half a record would make the whole journal unreadable.
func (j *journal) cut(err error) error {
	if cutErr := j.file.Truncate(j.size); cutErr != nil {
		j.broken = errors.Join(err, cutErr)
		return j.broken
	}
	return err
}

// loadJournal replays an existing journal into the store, truncates a torn
// final line left by a crash, compacts when superseded records dominate, and
// leaves the file open for appending.
func (s *Store) loadJournal(path string) (*journal, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open workspace journal: %w", err)
	}
	records, good, size, err := s.replayJournal(file)
	if err != nil {
		file.Close()
		return nil, err
	}
	if good < size {
		// Only the last line can be torn: a single writer appends whole lines.
		if err := file.Truncate(good); err != nil {
			file.Close()
			return nil, fmt.Errorf("truncate torn journal tail: %w", err)
		}
	}
	j := &journal{path: path, file: file, size: good}
	if good >= journalCompactMinBytes && records > 2*s.liveRecordCount() {
		if err := s.compactJournal(j); err != nil {
			file.Close()
			return nil, err
		}
	}
	return j, nil
}

func (s *Store) replayJournal(file *os.File) (records int, good, size int64, err error) {
	info, err := file.Stat()
	if err != nil {
		return 0, 0, 0, err
	}
	size = info.Size()
	reader := bufio.NewReaderSize(file, 1<<20)
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			if err := s.applyRecordLocked(bytes.TrimSpace(line)); err != nil {
				return records, good, size, fmt.Errorf("workspace journal is corrupt at byte %d (move %s aside to start fresh): %w", good, file.Name(), err)
			}
			records++
			good += int64(len(line))
		}
		if readErr == io.EOF {
			return records, good, size, nil
		}
		if readErr != nil {
			return records, good, size, fmt.Errorf("read workspace journal: %w", readErr)
		}
	}
}

// applyRecordLocked folds one journal record into memory without writing it.
func (s *Store) applyRecordLocked(line []byte) error {
	if len(line) == 0 {
		return nil
	}
	var record journalRecord
	if err := json.Unmarshal(line, &record); err != nil {
		return err
	}
	switch record.Kind {
	case recordEvent:
		var event Event
		if err := json.Unmarshal(record.Data, &event); err != nil {
			return err
		}
		s.indexEventLocked(event)
		s.nextEventSeq = max(s.nextEventSeq, event.Sequence)
	case recordSession:
		var session Session
		if err := json.Unmarshal(record.Data, &session); err != nil {
			return err
		}
		s.sessions[session.ID] = session
	case recordMessage:
		var message Message
		if err := json.Unmarshal(record.Data, &message); err != nil {
			return err
		}
		s.messages[message.SessionID] = append(s.messages[message.SessionID], message)
	case recordMessagesArchived:
		var archived archivedMessagesRecord
		if err := json.Unmarshal(record.Data, &archived); err != nil {
			return err
		}
		s.archiveMessagesLocked(archived.SessionID)
	case recordDocument:
		var document Document
		if err := json.Unmarshal(record.Data, &document); err != nil {
			return err
		}
		s.documents[document.Kind+":"+document.ID] = document
	case recordArtifact:
		var artifact Artifact
		if err := json.Unmarshal(record.Data, &artifact); err != nil {
			return err
		}
		s.artifacts[artifact.Hash] = artifact
	case recordFileVersion:
		var version fileVersionRecord
		if err := json.Unmarshal(record.Data, &version); err != nil {
			return err
		}
		s.files[version.Path] = version.FileID
		s.fileVersions[version.Path] = append(s.fileVersions[version.Path], version.Version)
	case recordFileRename:
		var rename fileRenameRecord
		if err := json.Unmarshal(record.Data, &rename); err != nil {
			return err
		}
		s.renameFileLocked(rename.OldPath, rename.NewPath)
	case recordMemory:
		var memory string
		if err := json.Unmarshal(record.Data, &memory); err != nil {
			return err
		}
		s.workspaceMemory = memory
	case recordWorkspaceRev:
		var revision WorkspaceRevision
		if err := json.Unmarshal(record.Data, &revision); err != nil {
			return err
		}
		s.workspaceRevision = &revision
	default:
		// Unknown kinds come from a newer version; skip rather than fail.
	}
	return nil
}

// liveRecordCount is how many records a compacted journal would hold.
func (s *Store) liveRecordCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := len(s.events) + len(s.sessions) + len(s.documents) + len(s.artifacts)
	for _, messages := range s.messages {
		count += len(messages)
	}
	for _, versions := range s.fileVersions {
		count += len(versions)
	}
	return count
}

// compactJournal rewrites the journal as a snapshot of current state and
// atomically replaces the old file.
func (s *Store) compactJournal(j *journal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	temporary := j.path + ".compact"
	file, err := os.OpenFile(temporary, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("compact workspace journal: %w", err)
	}
	defer os.Remove(temporary)
	writer := bufio.NewWriterSize(file, 1<<20)
	write := func(kind string, value any) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		line, err := json.Marshal(journalRecord{Kind: kind, Data: data})
		if err != nil {
			return err
		}
		_, err = writer.Write(append(line, '\n'))
		return err
	}
	var writeErr error
	emit := func(kind string, value any) {
		if writeErr == nil {
			writeErr = write(kind, value)
		}
	}
	for _, session := range s.sessions {
		emit(recordSession, session)
	}
	for _, artifact := range s.artifacts {
		emit(recordArtifact, artifact)
	}
	paths := make([]string, 0, len(s.fileVersions))
	for path := range s.fileVersions {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		for _, version := range s.fileVersions[path] {
			emit(recordFileVersion, fileVersionRecord{Path: path, FileID: s.files[path], Version: version})
		}
	}
	for _, messages := range s.messages {
		for _, message := range messages {
			emit(recordMessage, message)
		}
	}
	for _, document := range s.documents {
		emit(recordDocument, document)
	}
	for _, event := range s.events {
		emit(recordEvent, event)
	}
	if s.workspaceMemory != "" {
		emit(recordMemory, s.workspaceMemory)
	}
	if s.workspaceRevision != nil {
		emit(recordWorkspaceRev, *s.workspaceRevision)
	}
	if writeErr == nil {
		writeErr = writer.Flush()
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		return fmt.Errorf("compact workspace journal: %w", writeErr)
	}
	if err := os.Rename(temporary, j.path); err != nil {
		return fmt.Errorf("replace compacted journal: %w", err)
	}
	reopened, err := os.OpenFile(j.path, os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("reopen compacted journal: %w", err)
	}
	info, err := reopened.Stat()
	if err != nil {
		reopened.Close()
		return fmt.Errorf("reopen compacted journal: %w", err)
	}
	_ = j.file.Close()
	j.file, j.size = reopened, info.Size()
	return nil
}

func (j *journal) close() error {
	if j == nil || j.file == nil {
		return nil
	}
	err := j.file.Close()
	j.file = nil
	return err
}
