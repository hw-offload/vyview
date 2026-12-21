package live

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestScanLargestStorageFilesUsesAllocatedSizesAndSkipsSymlinks(t *testing.T) {
	root := t.TempDir()
	for name, size := range map[string]int{
		"small.img": 8 << 10,
		"large.img": 64 << 10,
	} {
		if err := os.WriteFile(filepath.Join(root, name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "large.img"), filepath.Join(root, "linked.img")); err != nil {
		t.Fatal(err)
	}

	scan := scanLargestStorageFiles(context.Background(), []storageScanRoot{{Path: root, Category: "test"}}, 100, storageScanBudget)
	if scan.Partial {
		t.Fatalf("scan unexpectedly partial: %+v", scan)
	}
	if len(scan.Files) != 2 || scan.Files[0].Path != "large.img" || scan.Files[1].Path != "small.img" {
		t.Fatalf("files = %+v, want allocated-size order and no symlink", scan.Files)
	}
	if scan.Files[0].Allocated <= scan.Files[1].Allocated || scan.Files[0].FilesystemUse == 0 {
		t.Fatalf("file size or filesystem denominator missing: %+v", scan.Files[0])
	}
	view := storageFilesView(scan)
	if view.Status != "Scan complete" || view.CheckedAt == "" || view.Files[0].FilesystemShare == "—" {
		t.Fatalf("storage file view omitted status, check time, or filesystem share: %+v", view)
	}
}

func TestStorageFilesViewDoesNotCallMissingRootsACompletedScan(t *testing.T) {
	view := storageFilesView(scanLargestStorageFiles(context.Background(), []storageScanRoot{
		{Path: filepath.Join(t.TempDir(), "missing"), Category: "test"},
	}, 10, storageScanBudget))
	if view.Status != "No scan data" || view.Empty != "No configured scan locations were readable." {
		t.Fatalf("missing roots = %+v, want explicit unavailable state", view)
	}
}

func TestScanLargestStorageFilesMarksEntryLimitAsPartial(t *testing.T) {
	root := t.TempDir()
	for i := range 8 {
		if err := os.WriteFile(filepath.Join(root, string(rune('a'+i))), []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	scan := scanLargestStorageFiles(context.Background(), []storageScanRoot{{Path: root, Category: "test"}}, 3, storageScanBudget)
	if !scan.Partial || scan.Inspected != 3 {
		t.Fatalf("bounded scan = %+v, want partial after exactly three entries", scan)
	}
}
