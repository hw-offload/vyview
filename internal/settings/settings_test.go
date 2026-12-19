package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSpeedTestProvidersPersistAcrossOpen(t *testing.T) {
	dir := t.TempDir()
	users := `{"vyos":{"theme":"dark"}}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{"version":1,"users":`+users+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil || !s.Persistent() || s.SpeedTestProviders() != nil {
		t.Fatalf("Open = %v, persistent %v", err, s.Persistent())
	}
	want := map[string]bool{"ookla": true, "mlab": false}
	if err := s.SetSpeedTestProviders(want); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("settings.json mode = %v, %v", info, err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.SpeedTestProviders(); len(got) != 2 || got["ookla"] != true || got["mlab"] != false {
		t.Fatalf("reopened providers = %v", got)
	}
	var doc document
	data, _ := os.ReadFile(filepath.Join(dir, FileName))
	var compact bytes.Buffer
	if json.Unmarshal(data, &doc) != nil || doc.Version != Version || json.Compact(&compact, doc.Users) != nil || compact.String() != users {
		t.Fatalf("write lost user records or version: %s", data)
	}
}

func TestCorruptFileIsSetAside(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil || s.SpeedTestProviders() != nil {
		t.Fatalf("Open corrupt = %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".corrupt") {
		t.Fatalf("corrupt file not set aside: %v", entries)
	}
}

func TestNewerVersionRefusesWrites(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":99,"speedtest":{"providers":{"fast":false}}}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil || s.Persistent() || s.SpeedTestProviders()["fast"] {
		t.Fatalf("Open newer = %v, persistent %v, providers %v", err, s.Persistent(), s.SpeedTestProviders())
	}
	if err := s.SetSpeedTestProviders(map[string]bool{"fast": true}); !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("write to newer file = %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, FileName)); string(data) != body {
		t.Fatalf("newer file rewritten: %s", data)
	}
}

func readDoc(t *testing.T, dir string) document {
	t.Helper()
	var doc document
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil || json.Unmarshal(data, &doc) != nil {
		t.Fatalf("read settings.json: %v %s", err, data)
	}
	return doc
}

func TestUserPrefsPersistAndKeepUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":2,"speedtest":{"providers":{"fast":false}},"users":{"vyos":{"theme":"dark","future":{"x":1}}}}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	layout := json.RawMessage(`{"cols":6}`)
	if err := s.SetUserPref("vyos", "overview", layout); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserPref("alice", "overview", layout); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(reopened.UserPref("vyos", "overview")); got != `{"cols":6}` {
		t.Fatalf("overview = %s", got)
	}
	if got := string(reopened.UserPref("vyos", "future")); got != `{"x":1}` {
		t.Fatalf("unknown key lost: %s", got)
	}
	if got := string(reopened.UserPref("vyos", "theme")); got != `"dark"` {
		t.Fatalf("theme lost: %s", got)
	}
	if reopened.SpeedTestProviders()["fast"] {
		t.Fatal("speed-test switches lost")
	}
	if doc := readDoc(t, dir); doc.Version != 2 {
		t.Fatalf("version = %d, want 2", doc.Version)
	}
	if reopened.UserPref("bob", "overview") != nil || reopened.UserPref("vyos", "nope") != nil {
		t.Fatal("missing preference is not nil")
	}
}

func TestUserPrefDeleteRemovesEmptyRecord(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserPref("vyos", "overview", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserPref("vyos", "overview", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if s.UserPref("vyos", "overview") != nil {
		t.Fatal("deleted preference still read")
	}
	var users map[string]any
	if doc := readDoc(t, dir); len(doc.Users) > 0 && (json.Unmarshal(doc.Users, &users) != nil || len(users) != 0) {
		t.Fatalf("empty record kept: %s", doc.Users)
	}
}

func TestUserPrefLimits(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range MaxUsers {
		if err := s.SetUserPref("user"+strconv.Itoa(i), "overview", json.RawMessage(`1`)); err != nil {
			t.Fatalf("user %d: %v", i, err)
		}
	}
	if err := s.SetUserPref("one-too-many", "overview", json.RawMessage(`1`)); !errors.Is(err, ErrTooManyUsers) {
		t.Fatalf("user %d = %v, want ErrTooManyUsers", MaxUsers+1, err)
	}
	if err := s.SetUserPref("user0", "overview", json.RawMessage(`2`)); err != nil {
		t.Fatalf("existing user refused at the cap: %v", err)
	}
	big := json.RawMessage(`"` + strings.Repeat("a", MaxRecordBytes) + `"`)
	if err := s.SetUserPref("user1", "overview", big); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("oversized record = %v, want ErrRecordTooLarge", err)
	}
	if got := string(s.UserPref("user1", "overview")); got != "1" {
		t.Fatalf("refused write changed the record: %s", got)
	}
	if err := s.SetUserPref("", "overview", json.RawMessage(`1`)); err == nil {
		t.Fatal("empty identity accepted")
	}
}

func TestUserPrefWritesAreCoalesced(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.coalesce = 200 * time.Millisecond
	if err := s.SetUserPref("vyos", "overview", json.RawMessage(`1`)); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil || !strings.Contains(string(first), `"overview": 1`) {
		t.Fatalf("first write not saved at once: %v %s", err, first)
	}
	if err := s.SetUserPref("vyos", "overview", json.RawMessage(`2`)); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(filepath.Join(dir, FileName)); string(now) != string(first) {
		t.Fatalf("second write inside the window reached disk at once: %s", now)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		data, _ := os.ReadFile(filepath.Join(dir, FileName))
		if strings.Contains(string(data), `"overview": 2`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("coalesced write never reached disk: %s", data)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestUserPrefFlushWritesPending(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.coalesce = time.Hour
	_ = s.SetUserPref("vyos", "overview", json.RawMessage(`1`))
	_ = s.SetUserPref("vyos", "overview", json.RawMessage(`3`))
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, FileName)); !strings.Contains(string(data), `"overview": 3`) {
		t.Fatalf("Flush lost the pending write: %s", data)
	}
}

func TestUserPrefRefusedForNewerFileAndKeptInMemory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{"version":99,"users":{"vyos":{"overview":1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(s.UserPref("vyos", "overview")) != "1" {
		t.Fatal("newer file's known keys not applied")
	}
	if err := s.SetUserPref("vyos", "overview", json.RawMessage(`2`)); !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("write to newer file = %v", err)
	}
	m := Memory()
	if err := m.SetUserPref("vyos", "overview", json.RawMessage(`1`)); err != nil || string(m.UserPref("vyos", "overview")) != "1" {
		t.Fatalf("memory store = %v", err)
	}
}

func TestMalformedUserRecordsSetFileAside(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(`{"version":2,"users":["vyos"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil || s.UserPref("vyos", "overview") != nil {
		t.Fatalf("Open = %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".corrupt") {
		t.Fatalf("malformed users not set aside: %v", entries)
	}
}
