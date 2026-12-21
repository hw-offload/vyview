package system

import (
	"reflect"
	"testing"
	"testing/fstest"
)

func TestCollectOSInfo(t *testing.T) {
	root := fstest.MapFS{
		"etc/os-release":                {Data: []byte("ID=vyos\nID_LIKE=debian\nVERSION_ID=\"1.5\"\nVERSION_CODENAME=equuleus\nPRETTY_NAME=\"VyOS 1.5-rolling\"\n")},
		"etc/debian_version":            {Data: []byte("13.2\n")},
		"proc/cmdline":                  {Data: []byte("boot=live vyos-union=/boot/2026.12.18-2236-rolling/rw console=ttyS0,115200")},
		"proc/sys/kernel/tainted":       {Data: []byte("0\n")},
		"proc/modules":                  {Data: []byte("nf_tables 32768 4 nft_chain_nat,nft_counter, Live 0\ncaam 16384 0 - Live 0\n")},
		"sys/kernel/kexec_crash_loaded": {Data: []byte("1\n")},
		"sys/kernel/kexec_crash_size":   {Data: []byte("67108864\n")},
		"usr/lib/live/mount/persistence/boot/2026.12.18-2236-rolling/rw": {Data: []byte{}},
		"usr/lib/live/mount/persistence/boot/2026.11.12-0017-rolling/rw": {Data: []byte{}},
		"var/lib/dpkg/status": {Data: []byte("Package: base-files\nStatus: install ok installed\nArchitecture: arm64\nVersion: 13.8+deb13u8\n\n" +
			"Package: vyos-fdo-modules\nStatus: install ok installed\nArchitecture: arm64\nVersion: 2.1.0-6.18.68-1-vyos\n\n" +
			"Package: linux-image-6.18.68-1-vyos\nStatus: install ok installed\nArchitecture: arm64\nVersion: 6.18.68-1+b2026.12.182236\n\n" +
			"Package: nginx\nStatus: deinstall ok config-files\nArchitecture: arm64\nVersion: 1.26.3-3\n\n")},
	}

	got := readOSInfo(root, "aarch64")
	if got.DistroID != "vyos" || got.DistroLike != "debian" || got.DistroVersion != "1.5" ||
		got.DistroCodename != "equuleus" || got.DebianVersion != "13.2" || got.Architecture != "aarch64" {
		t.Fatalf("OS release metadata = %+v", got)
	}
	if got.RunningImage != "2026.12.18-2236-rolling" || !got.HasImages ||
		!reflect.DeepEqual(got.Images, []string{"2026.11.12-0017-rolling", "2026.12.18-2236-rolling"}) {
		t.Fatalf("installed image inventory = %+v", got)
	}
	if !got.HasTaint || got.KernelTaint != 0 || !got.HasKdump || !got.HasKdumpLoaded ||
		!got.HasKdumpSize || !got.KdumpLoaded || got.KdumpBytes != 67108864 {
		t.Fatalf("kernel state = %+v", got)
	}
	if got.ModuleCount != 2 || len(got.Modules) != 2 {
		t.Fatalf("loaded modules = %+v", got.Modules)
	}
	if !got.HasPackageDatabase || !reflect.DeepEqual(got.Packages, []InstalledPackage{
		{Name: "vyos-fdo-modules", Version: "2.1.0-6.18.68-1-vyos", Architecture: "arm64", Group: "VyOS & dataplane"},
		{Name: "linux-image-6.18.68-1-vyos", Version: "6.18.68-1+b2026.12.182236", Architecture: "arm64", Group: "Kernel"},
		{Name: "base-files", Version: "13.8+deb13u8", Architecture: "arm64", Group: "Linux base"},
	}) {
		t.Fatalf("installed key packages = %+v", got.Packages)
	}
}

func TestKdumpStateDistinguishesUnavailableFromNotLoaded(t *testing.T) {
	root := fstest.MapFS{
		"sys/kernel/kexec_crash_size": {Data: []byte("0\n")},
	}
	got := readOSInfo(root, "x86_64")
	if !got.HasKdump || got.HasKdumpLoaded || !got.HasKdumpSize || got.KdumpBytes != 0 {
		t.Fatalf("partial kdump evidence = %+v", got)
	}
}

func TestDpkgStatusUnavailableAndUninstalledPackages(t *testing.T) {
	root := fstest.MapFS{
		"var/lib/dpkg/status": {Data: []byte("Package: nginx\nStatus: deinstall ok config-files\nArchitecture: amd64\nVersion: 1.26.3-3\n\n")},
	}
	got := readOSInfo(root, "x86_64")
	if !got.HasPackageDatabase || len(got.Packages) != 0 {
		t.Fatalf("uninstalled packages must not be reported as installed: %+v", got)
	}
	if readOSInfo(fstest.MapFS{}, "x86_64").HasPackageDatabase {
		t.Fatal("missing dpkg status file reported as readable")
	}
}
