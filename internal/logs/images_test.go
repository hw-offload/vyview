package logs

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestArchivedImagesListsInactiveImagesWithAJournal(t *testing.T) {
	root := t.TempDir()
	day := time.Date(2026, 10, 27, 13, 48, 0, 0, time.UTC)
	for i, name := range []string{"2026.09.01-0034-rolling", "2026.10.27-0026-rolling", "y", "bad name"} {
		dir := filepath.Join(root, name, "rw/var/log/journal")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, day, day.Add(-time.Duration(i)*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"grub", "efi"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmdline := filepath.Join(t.TempDir(), "cmdline")
	if err := os.WriteFile(cmdline, []byte("BOOT_IMAGE=/boot/2026.10.27-0026-rolling/vmlinuz boot=live vyos-union=/boot/2026.10.27-0026-rolling console=tty0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := archivedImages(root, cmdline)
	want := []Image{
		{Name: "2026.09.01-0034-rolling", LastWrite: day},
		{Name: "y", LastWrite: day.Add(-2 * 24 * time.Hour)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("images = %+v\nwant     %+v", got, want)
	}
}
