// Package settings keeps vyview's own settings.json beside vyview.ring. It
// never touches router configuration; see docs/architecture/storage-format.md §8.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Version is the newest schema this binary writes. Version 2 adds the
// router-wide speed-test provider switches to the version 1 user records.
const Version = 2

// MaxFileBytes bounds the file read at startup and every write.
const MaxFileBytes = 256 << 10

// FileName is the settings file in the data directory.
const FileName = "settings.json"

// MaxUsers bounds the user records; a new identity beyond it is refused
// rather than evicting another user.
const MaxUsers = 64

// MaxRecordBytes bounds one user's serialized record.
const MaxRecordBytes = 4 << 10

// coalesceWindow is the shortest gap between two preference writes to disk.
const coalesceWindow = 2 * time.Second

// ErrNewerVersion refuses writes to a file saved by a newer vyview, so a
// downgrade cannot discard its settings.
var ErrNewerVersion = errors.New("settings.json was saved by a newer vyview")

// Preference write refusals; the store is unchanged after each.
var (
	ErrNoIdentity     = errors.New("preferences need a signed-in identity")
	ErrTooManyUsers   = errors.New("settings.json holds the most user records it allows")
	ErrRecordTooLarge = errors.New("user preference record is too large")
	ErrFileTooLarge   = errors.New("settings.json would be too large")
)

type document struct {
	Version   int             `json:"version"`
	Users     json.RawMessage `json:"users,omitempty"`
	SpeedTest *speedTest      `json:"speedtest,omitempty"`
}

type speedTest struct {
	// Providers maps each configured provider to whether it runs.
	Providers map[string]bool `json:"providers"`
}

// Store is the in-memory copy of settings.json and its only writer.
type Store struct {
	mu       sync.Mutex
	path     string // empty keeps settings in memory
	doc      document
	users    map[string]map[string]json.RawMessage // parsed doc.Users
	readOnly bool

	coalesce  time.Duration
	lastWrite time.Time
	pending   *time.Timer // a coalesced preference write not yet on disk
}

// Memory returns a store that is never written to disk.
func Memory() *Store { return newStore("") }

func newStore(path string) *Store {
	return &Store{path: path, doc: document{Version: Version}, users: map[string]map[string]json.RawMessage{}, coalesce: coalesceWindow}
}

// Open loads dir/settings.json. A missing file starts with defaults; a file
// that does not parse is renamed to settings.json.<UTC time>.corrupt.
func Open(dir string) (*Store, error) {
	s := newStore(filepath.Join(dir, FileName))
	f, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	_ = f.Close()
	if err != nil {
		return nil, err
	}
	var doc document
	users := map[string]map[string]json.RawMessage{}
	if len(data) > MaxFileBytes || json.Unmarshal(data, &doc) != nil || doc.Version < 1 ||
		(len(doc.Users) > 0 && json.Unmarshal(doc.Users, &users) != nil) {
		corrupt := s.path + "." + time.Now().UTC().Format("20060102T150405Z") + ".corrupt"
		if err := os.Rename(s.path, corrupt); err != nil {
			return nil, fmt.Errorf("set aside unreadable %s: %w", s.path, err)
		}
		log.Printf("settings: %s was unreadable; moved to %s and started with defaults", s.path, corrupt)
		return s, nil
	}
	if doc.Version > Version {
		s.readOnly = true
		log.Printf("settings: %s is version %d, newer than %d; applying known keys and refusing writes", s.path, doc.Version, Version)
	}
	s.doc = doc
	for name, rec := range users {
		if rec != nil {
			s.users[name] = rec
		}
	}
	return s, nil
}

// Persistent reports whether changes survive a restart.
func (s *Store) Persistent() bool { return s.path != "" && !s.readOnly }

// SpeedTestProviders returns the saved provider switches; a provider absent
// from the map runs.
func (s *Store) SpeedTestProviders() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.doc.SpeedTest == nil {
		return nil
	}
	return maps.Clone(s.doc.SpeedTest.Providers)
}

// SetSpeedTestProviders saves the switch of every configured provider.
// Nothing changes when the write fails.
func (s *Store) SetSpeedTestProviders(providers map[string]bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readOnly {
		return ErrNewerVersion
	}
	doc := s.doc
	doc.Version = max(doc.Version, Version)
	doc.SpeedTest = &speedTest{Providers: maps.Clone(providers)}
	if s.path != "" {
		if err := write(s.path, doc); err != nil {
			return err
		}
	}
	s.doc = doc
	return nil
}

// UserPref returns one stored preference of user, or nil when it is not set.
func (s *Store) UserPref(user, key string) json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.users[user][key]
	if !ok {
		return nil
	}
	var out bytes.Buffer
	if json.Compact(&out, v) != nil {
		return nil
	}
	return out.Bytes()
}

// SetUserPref sets key in user's record, or deletes it when value is nil. The
// caller validates the key and value. The first change is written at once;
// later ones within the coalescing window are written together when it ends.
// Nothing changes when the write is refused or fails.
func (s *Store) SetUserPref(user, key string, value json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readOnly {
		return ErrNewerVersion
	}
	if user == "" {
		return ErrNoIdentity
	}
	_, known := s.users[user]
	if !known && value == nil {
		return nil
	}
	if !known && len(s.users) >= MaxUsers {
		return ErrTooManyUsers
	}
	rec := maps.Clone(s.users[user])
	if rec == nil {
		rec = map[string]json.RawMessage{}
	}
	if value == nil {
		delete(rec, key)
	} else {
		rec[key] = append(json.RawMessage(nil), value...)
	}
	if b, err := json.Marshal(rec); err != nil || len(b) > MaxRecordBytes {
		return ErrRecordTooLarge
	}
	users := maps.Clone(s.users)
	if len(rec) == 0 {
		delete(users, user)
	} else {
		users[user] = rec
	}
	doc := s.doc
	doc.Version = max(doc.Version, Version)
	doc.Users = nil
	if len(users) > 0 {
		raw, err := json.Marshal(users)
		if err != nil {
			return err
		}
		doc.Users = raw
	}
	if b, err := json.MarshalIndent(doc, "", "  "); err != nil || len(b) >= MaxFileBytes {
		return ErrFileTooLarge
	}
	if s.path != "" && s.pending == nil {
		if wait := time.Until(s.lastWrite.Add(s.coalesce)); wait > 0 {
			s.pending = time.AfterFunc(wait, s.flushPending)
		} else {
			if err := write(s.path, doc); err != nil {
				return err
			}
			s.lastWrite = time.Now()
		}
	}
	s.doc, s.users = doc, users
	return nil
}

// flushPending writes the coalesced preference changes.
func (s *Store) flushPending() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		return
	}
	s.pending = nil
	if err := write(s.path, s.doc); err != nil {
		log.Printf("settings: saving preferences to %s failed: %v", s.path, err)
		return
	}
	s.lastWrite = time.Now()
}

// Flush writes any coalesced preference changes now; call it before exit.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		return nil
	}
	s.pending.Stop()
	s.pending = nil
	if err := write(s.path, s.doc); err != nil {
		return err
	}
	s.lastWrite = time.Now()
	return nil
}

// write replaces path atomically: a power cut leaves the old or the new file.
func write(path string, doc document) error {
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > MaxFileBytes {
		return fmt.Errorf("settings.json would exceed %d bytes", MaxFileBytes)
	}
	dir := filepath.Dir(path)
	tmp, err := os.OpenFile(path+".tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // G304: settings.json path configured by CLI flag
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	if err != nil {
		_ = os.Remove(path + ".tmp")
		return err
	}
	if d, err := os.Open(dir); err == nil { //nolint:gosec // G304: settings.json parent dir configured by CLI flag
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
