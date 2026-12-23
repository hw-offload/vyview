package live

import (
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"

	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
)

func TestSystemOSPageShowsInstalledInventoryAndExactVersions(t *testing.T) {
	page := systemOSPage(ring.Snapshot{System: system.Snapshot{
		OSPrettyName:  "VyOS 1.5-rolling",
		Kernel:        "6.18.68-amd64-vyos",
		UptimeSeconds: ptrFloat64(3600),
	}}, system.OSInfo{
		DistroID: "vyos", DistroVersion: "1.5", DistroCodename: "equuleus",
		DebianVersion: "13.2", Architecture: "x86_64", RunningImage: "2026.12.18-2236-rolling",
		HasImages: true, Images: []string{"2026.11.12-0017-rolling", "2026.12.18-2236-rolling"},
		HasTaint: true, HasKdump: true, HasKdumpLoaded: true, KdumpLoaded: true,
		HasKdumpSize: true, KdumpBytes: 64 << 20,
		HasModules: true, ModuleCount: 1, Modules: []system.KernelModule{{Name: "caam", SizeBytes: 16384, State: "Live"}},
		HasPackageDatabase: true, Packages: []system.InstalledPackage{
			{Name: "linux-image-6.18.68-amd64-vyos", Version: "6.18.68-1+b2026.12", Architecture: "amd64", Group: "Kernel"},
			{Name: "base-files", Version: "13.8+deb13u8", Architecture: "amd64", Group: "Linux base"},
		},
	}, true)

	var rendered []string
	for _, record := range page.Sections[0].Records {
		rendered = append(rendered, record.Name, record.Status, record.Category)
		rendered = append(rendered, record.Values...)
	}
	body := strings.Join(rendered, " ")
	for _, want := range []string{
		"VyOS 1.5-rolling", "Debian 13.2", "x86_64", "2026.12.18-2236-rolling",
		"2026.11.12-0017-rolling", "64.0 MiB reserved", "caam", "6.18.68-1+b2026.12",
		"13.8+deb13u8", "Kernel", "Linux base",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("OS page missing %q in %q", want, body)
		}
	}
	if strings.Contains(body, "apt candidate") || strings.Contains(body, "update available") {
		t.Fatalf("installed package versions must not imply repository update status: %q", body)
	}
}

func TestSystemOSDoesNotInferUnavailableKdumpState(t *testing.T) {
	page := systemOSPage(ring.Snapshot{}, system.OSInfo{
		HasKdump: true, HasKdumpSize: true,
	}, true)
	for _, record := range page.Sections[0].Records {
		if record.ID == "kdump" {
			if len(record.Values) != 2 || record.Values[0] != "Loaded state unavailable" || record.Values[1] != "0 B reserved" {
				t.Fatalf("kdump state was inferred or measured zero was hidden: %+v", record)
			}
			return
		}
	}
	t.Fatal("partial kdump evidence not shown")
}

func TestSystemOverviewIncludesMeasuredLoadAverages(t *testing.T) {
	provider := NewProvider(ring.NewStore(1))
	snap := ring.Snapshot{System: system.Snapshot{Load: &[3]float64{1.25, 0.75, 0.50}}}
	page := provider.systemOverview(t.Context(), snap, false)
	for _, record := range page.Sections[0].Records {
		if record.ID == "cpu" {
			if record.SummaryLabel != "Load average" || !slices.Equal(record.Values, []string{"1.25 / 0.75 / 0.50", "1 / 5 / 15 minutes"}) || record.Status != "Measured" {
				t.Fatalf("CPU summary should report load without inferring capacity: %+v", record)
			}
			return
		}
	}
	t.Fatal("CPU load summary not rendered")
}

func TestSystemOverviewUsesOneMinuteLoadPerLogicalCPU(t *testing.T) {
	provider := NewProvider(ring.NewStore(1))
	for _, tt := range []struct {
		load float64
		want string
	}{{0, "Idle"}, {4.99, "Idle"}, {5, "Warm"}, {7.99, "Warm"}, {8, "Hot"}, {9.99, "Hot"}, {10, "Full-tilt"}, {15, "Full-tilt"}} {
		snap := ring.Snapshot{
			HasCPU: true, CPUTotal: 47.5,
			System: system.Snapshot{Load: &[3]float64{tt.load, 12, 12}, CPUInfo: system.CPUInfo{LogicalCPUs: 10}},
		}
		page := provider.systemOverview(t.Context(), snap, true)
		i := slices.IndexFunc(page.Sections[0].Records, func(record demo.Record) bool { return record.ID == "cpu" })
		if i < 0 || page.Sections[0].Records[i].Status != tt.want {
			t.Errorf("load %g on 10 logical CPUs: want %s, got %+v", tt.load, tt.want, page.Sections[0].Records)
		}
	}
}

func TestSystemOverviewShowsOSVersionKernelAndUptime(t *testing.T) {
	provider := NewProvider(ring.NewStore(1))
	snap := ring.Snapshot{System: system.Snapshot{
		OSPrettyName: "2026.11.12-0017-rolling", IsVyOS: true, DebianVersion: "13.2", Kernel: "6.18.68-vyos", UptimeSeconds: ptrFloat64(3600),
	}}
	page := provider.systemOverview(t.Context(), snap, false)
	for _, record := range page.Sections[0].Records {
		if record.ID == "os" {
			want := []demo.SummaryReading{{Label: "VyOS", Value: "2026.11.12-0017-rolling"}, {Label: "Kernel", Value: "6.18.68-vyos"}, {Label: "Uptime", Value: system.FormatUptime(3600)}}
			if !slices.Equal(record.SummaryRows, want) {
				t.Fatalf("OS summary = %+v, want %+v", record.SummaryRows, want)
			}
			return
		}
	}
	t.Fatal("OS summary not rendered")
}

func TestSystemStorageSummarizesMountedPartitionsNotOverlayOrDuplicateBinds(t *testing.T) {
	old := statfs
	t.Cleanup(func() { statfs = old })
	statfs = func(path string, st *syscall.Statfs_t) error {
		st.Bsize, st.Blocks, st.Bfree = 4096, 100, 100
		switch path {
		case "/mounted disk":
			st.Bfree = 25
			st.Files, st.Ffree = 31_244_288, 31_200_028
		case "/data":
			st.Files = 12_300
		case "/scratch":
		default:
			t.Errorf("unexpected statfs path: %q", path)
		}
		return nil
	}
	root := fstest.MapFS{
		"proc/self/mountinfo": {Data: []byte(`1 0 0:42 / / rw - overlay overlay rw
2 1 259:3 / /mounted\040disk rw - ext4 /dev/root rw
3 1 259:3 /some/path /bind rw - ext4 /dev/nvme0n1p3 rw
4 1 259:4 / /data rw - ext4 /dev/nvme0n1p4 rw
5 1 7:0 / /image ro - squashfs /dev/loop0 ro
6 1 259:5 / /scratch rw - ext4 /dev/nvme0n1p5 rw
`)},
		"sys/dev/block/259:3/uevent": {Data: []byte("DEVNAME=nvme0n1p3\n")},
	}
	got := mountedStorageReadings(root, []system.BlockDevice{
		{Name: "nvme0n1", Partitions: []system.BlockPartition{{Name: "nvme0n1p3"}, {Name: "nvme0n1p4"}, {Name: "nvme0n1p5"}}},
		{Name: "loop0"},
	})
	want := []demo.SummaryReading{
		{Label: "nvme0n1:nvme0n1p3", Value: "75% full", Detail: "300.0 KiB used of 400.0 KiB · 31.20M of 31.24M inodes free"},
		{Label: "nvme0n1:nvme0n1p4", Value: "0% full", Detail: "0 B used of 400.0 KiB · 0 of 12.30k inodes free"},
		{Label: "nvme0n1:nvme0n1p5", Value: "0% full", Detail: "0 B used of 400.0 KiB"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("mounted storage = %+v, want %+v", got, want)
	}
}

func TestSystemOSPageLoadsAndCachesInventoryOnDemand(t *testing.T) {
	const bootID = "48a234df-accd-4626-84f3-babab3fa0aa0"
	provider := NewProvider(ring.NewStore(1))
	provider.ConfigRoot = fstest.MapFS{
		"etc/os-release":                 {Data: []byte("ID=vyos\nVERSION_ID=1.5\n")},
		"etc/debian_version":             {Data: []byte("13.2\n")},
		"proc/sys/kernel/random/boot_id": {Data: []byte(bootID + "\n")},
		"var/lib/dpkg/status":            {Data: []byte("Package: base-files\nStatus: install ok installed\nArchitecture: amd64\nVersion: 13.8+deb13u8\n\n")},
	}
	page, err := provider.Page(t.Context(), "/system/os", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if !provider.hasOSInfoCache {
		t.Fatal("OS inventory was not cached")
	}
	var hasBootID, hasPackage bool
	for _, record := range page.Sections[0].Records {
		if record.ID == "boot-id" {
			hasBootID = record.Name == "Boot ID" && record.Category == "Operating system & boot" &&
				len(record.Values) > 0 && record.Values[0] == bootID
		}
		if record.ID == "package-base-files" && len(record.Values) > 0 && record.Values[0] == "13.8+deb13u8" {
			hasPackage = true
		}
	}
	if !hasBootID || !hasPackage {
		t.Fatalf("OS page missing expected inventory (boot ID: %t, package version: %t): %+v", hasBootID, hasPackage, page.Sections[0].Records)
	}
}

func TestSystemOSPageOmitsUnavailableBootID(t *testing.T) {
	for _, root := range []fstest.MapFS{
		{},
		{"proc/sys/kernel/random/boot_id": {Data: []byte("\n")}},
	} {
		page := systemOSPage(ring.Snapshot{}, system.CollectOSInfo(root), true)
		for _, record := range page.Sections[0].Records {
			if record.ID == "boot-id" {
				t.Fatalf("OS page showed an unavailable boot ID: %+v", record)
			}
		}
	}
}

func ptrFloat64(value float64) *float64 {
	return &value
}
