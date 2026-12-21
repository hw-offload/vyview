package live

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/demo"
	"golang.org/x/sys/unix"
)

const (
	storageFileLimit    = 20
	storageEntryLimit   = 10000
	storageDepthLimit   = 16
	storageScanBudget   = 750 * time.Millisecond
	storageFileCacheTTL = 5 * time.Minute
)

var storageScanRoots = []storageScanRoot{
	{Path: "/opt/vyatta/images", Category: "VyOS images"},
	{Path: "/var/log", Category: "Logs"},
	{Path: "/var/lib/containers/storage", Category: "Container storage"},
	{Path: "/var/lib/vyview", Category: "vyview data"},
}

type storageScanRoot struct {
	Path     string
	Category string
}

type storageFileResult struct {
	Category      string
	Path          string
	Allocated     uint64
	FilesystemUse uint64
}

type storageFileScan struct {
	Files        []storageFileResult
	Inspected    int
	RootsScanned int
	Partial      bool
	SkippedRoots int
	Elapsed      time.Duration
	CheckedAt    time.Time
}

type storageScanDir struct {
	file      *os.File
	rel       string
	depth     int
	pending   []os.DirEntry
	nextEntry int
}

func scanLargestStorageFiles(ctx context.Context, roots []storageScanRoot, maxEntries int, budget time.Duration) storageFileScan {
	started := time.Now()
	result := storageFileScan{}
	seen := make(map[[2]uint64]struct{})

	stop := func() bool {
		if ctx.Err() != nil {
			return true
		}
		if result.Inspected >= maxEntries || time.Since(started) >= budget {
			result.Partial = true
			return true
		}
		return false
	}

	for _, root := range roots {
		if stop() {
			break
		}
		rootFD, err := unix.Open(root.Path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			result.SkippedRoots++
			continue
		}
		rootFile := os.NewFile(uintptr(rootFD), root.Path)
		var rootStat unix.Statx_t
		if err := unix.Statx(rootFD, "", unix.AT_EMPTY_PATH|unix.AT_STATX_DONT_SYNC,
			unix.STATX_BASIC_STATS|unix.STATX_MNT_ID, &rootStat); err != nil ||
			rootStat.Mask&unix.STATX_MNT_ID == 0 {
			result.SkippedRoots++
			_ = rootFile.Close()
			continue
		}
		result.RootsScanned++
		var filesystemUsed uint64
		var statfs unix.Statfs_t
		if err := unix.Fstatfs(rootFD, &statfs); err == nil && statfs.Bsize > 0 && statfs.Blocks >= statfs.Bfree {
			blocks, blockSize := statfs.Blocks-statfs.Bfree, uint64(statfs.Bsize)
			if blocks <= math.MaxUint64/blockSize {
				filesystemUsed = blocks * blockSize
			}
		}

		dirs := []storageScanDir{{file: rootFile}}
		for len(dirs) > 0 && !stop() {
			current := &dirs[len(dirs)-1]
			if current.nextEntry >= len(current.pending) {
				entries, err := current.file.ReadDir(128)
				if err != nil && !errors.Is(err, io.EOF) {
					result.SkippedRoots++
					result.Partial = true
					_ = current.file.Close()
					dirs = dirs[:len(dirs)-1]
					continue
				}
				if len(entries) == 0 {
					_ = current.file.Close()
					dirs = dirs[:len(dirs)-1]
					continue
				}
				current.pending = entries
				current.nextEntry = 0
				continue
			}
			entry := current.pending[current.nextEntry]
			current.nextEntry++
			result.Inspected++
			var stat unix.Statx_t
			if err := unix.Statx(int(current.file.Fd()), entry.Name(),
				unix.AT_SYMLINK_NOFOLLOW|unix.AT_STATX_DONT_SYNC,
				unix.STATX_BASIC_STATS|unix.STATX_MNT_ID, &stat); err != nil ||
				stat.Mask&unix.STATX_MNT_ID == 0 {
				result.SkippedRoots++
				result.Partial = true
				continue
			}
			if stat.Mode&unix.S_IFMT == unix.S_IFLNK || stat.Mnt_id != rootStat.Mnt_id {
				continue
			}
			switch stat.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				if current.depth+1 >= storageDepthLimit {
					result.Partial = true
					continue
				}
				fd, err := unix.Openat(int(current.file.Fd()), entry.Name(),
					unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
				if err != nil {
					result.SkippedRoots++
					result.Partial = true
					continue
				}
				var opened unix.Statx_t
				if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_STATX_DONT_SYNC,
					unix.STATX_BASIC_STATS|unix.STATX_MNT_ID, &opened); err != nil ||
					opened.Mnt_id != rootStat.Mnt_id || opened.Ino != stat.Ino {
					_ = unix.Close(fd)
					result.SkippedRoots++
					result.Partial = true
					continue
				}
				child := os.NewFile(uintptr(fd), entry.Name())
				dirs = append(dirs, storageScanDir{
					file:  child,
					rel:   joinStoragePath(current.rel, entry.Name()),
					depth: current.depth + 1,
				})
			case unix.S_IFREG:
				if stat.Blocks <= 0 {
					continue
				}
				inode := [2]uint64{stat.Mnt_id, stat.Ino}
				if _, duplicate := seen[inode]; duplicate {
					continue
				}
				seen[inode] = struct{}{}
				candidate := storageFileResult{
					Category:      root.Category,
					Path:          joinStoragePath(current.rel, entry.Name()),
					Allocated:     stat.Blocks * 512,
					FilesystemUse: filesystemUsed,
				}
				result.Files = append(result.Files, candidate)
				slices.SortFunc(result.Files, func(a, b storageFileResult) int {
					if a.Allocated > b.Allocated {
						return -1
					}
					if a.Allocated < b.Allocated {
						return 1
					}
					return strings.Compare(a.Path, b.Path)
				})
				if len(result.Files) > storageFileLimit {
					result.Files = result.Files[:storageFileLimit]
				}
			}
		}
		for _, dir := range dirs {
			_ = dir.file.Close()
		}
	}
	if ctx.Err() != nil {
		result.Partial = true
	}
	if result.SkippedRoots > 0 {
		result.Partial = true
	}
	result.Elapsed = time.Since(started)
	result.CheckedAt = time.Now().UTC()
	return result
}

func joinStoragePath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}

func (p *Provider) loadStorageFilesCached(ctx context.Context) (storageFileScan, bool) {
	return cachedFetch(p, "storage:largest-files", storageFileCacheTTL,
		&p.storageFiles, &p.storageFilesAt, &p.hasStorageFiles,
		func(ctx context.Context) (storageFileScan, error) {
			scanCtx, cancel := context.WithTimeout(ctx, storageScanBudget)
			defer cancel()
			return scanLargestStorageFiles(scanCtx, storageScanRoots, storageEntryLimit, storageScanBudget), nil
		}, ctx)
}

func storageFilesView(scan storageFileScan) *demo.StorageFiles {
	status := "Scan complete"
	empty := "No allocated files found in the scanned locations."
	if scan.RootsScanned == 0 {
		status = "No scan data"
		empty = "No configured scan locations were readable."
	} else if scan.Partial {
		status = "Partial results"
	}
	view := &demo.StorageFiles{
		Status:    status,
		Inspected: fmt.Sprintf("%d entries inspected", scan.Inspected),
		Elapsed:   fmt.Sprintf("%d ms", scan.Elapsed.Milliseconds()),
		CheckedAt: scan.CheckedAt.Format(time.RFC3339),
		Empty:     empty,
		Note:      "Configured locations: /opt/vyatta/images, /var/log, /var/lib/containers/storage and /var/lib/vyview. Only existing readable roots are scanned. File contents are never read, and other directories may contain additional space use.",
	}
	if scan.SkippedRoots > 0 {
		view.Note += fmt.Sprintf(" %d inaccessible or changing paths were skipped.", scan.SkippedRoots)
	}
	for _, file := range scan.Files {
		share := "—"
		if file.FilesystemUse > 0 {
			share = fmt.Sprintf("%.2f%%", 100*float64(file.Allocated)/float64(file.FilesystemUse))
		}
		view.Files = append(view.Files, demo.StorageFile{
			Category:        file.Category,
			Path:            file.Path,
			Allocated:       formatBytes(file.Allocated),
			FilesystemShare: share,
		})
	}
	return view
}
