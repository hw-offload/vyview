package live

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/storage"
)

func openTestRing(t *testing.T, dir string) *ring.Store {
	t.Helper()
	rf, err := storage.Open(storage.Options{Path: filepath.Join(dir, "vyview.ring"), Profile: storage.ProfileLean})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rf.Close() })
	store := ring.NewStore(10)
	store.AttachStorage(rf, "")
	return store
}

func useInstallerCopy(t *testing.T, path string) {
	t.Helper()
	old := installerCopy
	installerCopy = path
	t.Cleanup(func() { installerCopy = old })
}

func TestSettingsShowsDatastoreAndResetCommand(t *testing.T) {
	copyPath := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(copyPath, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	useInstallerCopy(t, copyPath)
	dir := filepath.Join(t.TempDir(), "ring dir")
	page, err := NewProvider(openTestRing(t, dir)).Page(context.Background(), "/settings", "", "")
	if err != nil {
		t.Fatal(err)
	}
	ds := page.DataStore
	if ds == nil {
		t.Fatal("Settings has no datastore section")
	}
	if ds.Path != filepath.Join(dir, "vyview.ring") || ds.Profile != "lean" || ds.Size == "" {
		t.Fatalf("datastore = %+v", ds)
	}
	want := "sudo bash " + copyPath + " --reset-data --data-dir '" + dir + "'"
	if ds.ResetCommand != want {
		t.Fatalf("reset command = %q, want %q", ds.ResetCommand, want)
	}
}

func TestSettingsExplainsLiveOnlyDatastore(t *testing.T) {
	store := ring.NewStore(10)
	store.AttachStorage(nil, "open /data/vyview.ring: read-only file system")
	page, err := NewProvider(store).Page(context.Background(), "/settings", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if page.DataStore == nil || page.DataStore.ResetCommand != "" || !strings.Contains(page.DataStore.Note, "read-only file system") {
		t.Fatalf("datastore = %+v, want live-only note and no reset command", page.DataStore)
	}
}

func TestSettingsGivesManualStepsWithoutInstallerCopy(t *testing.T) {
	useInstallerCopy(t, filepath.Join(t.TempDir(), "missing", "install.sh"))
	dir := t.TempDir()
	page, err := NewProvider(openTestRing(t, dir)).Page(context.Background(), "/settings", "", "")
	if err != nil {
		t.Fatal(err)
	}
	ds := page.DataStore
	if ds == nil || ds.ResetCommand != "" || !strings.Contains(ds.Note, "not installed with install.sh") ||
		!strings.Contains(ds.Note, filepath.Join(dir, "vyview.ring")) {
		t.Fatalf("datastore = %+v, want manual steps and no command", ds)
	}
}
