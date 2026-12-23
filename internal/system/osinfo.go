package system

import (
	"bufio"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

type InstalledPackage struct {
	Name, Version, Architecture, Group string
}

type KernelModule struct {
	Name, State string
	SizeBytes   uint64
}

type OSInfo struct {
	DistroID, DistroLike, DistroVersion, DistroCodename string
	DebianVersion, Architecture, RunningImage, BootID   string
	KernelTaint                                         uint64
	HasTaint                                            bool
	KdumpLoaded                                         bool
	HasKdumpLoaded                                      bool
	KdumpBytes                                          uint64
	HasKdumpSize                                        bool
	HasKdump                                            bool
	HasImages                                           bool
	Images                                              []string
	ModuleCount                                         int
	Modules                                             []KernelModule
	HasModules                                          bool
	HasPackageDatabase                                  bool
	Packages                                            []InstalledPackage
}

type packageSpec struct {
	Name, Group string
	prefix      bool
}

var keyPackageSpecs = []packageSpec{
	{Name: "vyos-1x", Group: "VyOS & dataplane"},
	{Name: "vyos-utils", Group: "VyOS & dataplane"},
	{Name: "vyos-fdo-modules", Group: "VyOS & dataplane"},
	{Name: "vyos-kernel", Group: "VyOS & dataplane"},
	{Name: "frr", Group: "Routing & services"},
	{Name: "kea-dhcp4-server", Group: "Routing & services"},
	{Name: "kea-dhcp6-server", Group: "Routing & services"},
	{Name: "kea-ctrl-agent", Group: "Routing & services"},
	{Name: "linux-image-", Group: "Kernel", prefix: true},
	{Name: "base-files", Group: "Linux base"},
	{Name: "libc6", Group: "Linux base"},
	{Name: "systemd", Group: "Linux base"},
	{Name: "openssl", Group: "Linux base"},
	{Name: "libssl3", Group: "Linux base"},
	{Name: "libssl3t64", Group: "Linux base"},
	{Name: "openssh-server", Group: "Access & security"},
	{Name: "strongswan", Group: "Access & security"},
	{Name: "wireguard-tools", Group: "Access & security"},
	{Name: "ocserv", Group: "Access & security"},
	{Name: "dropbear", Group: "Access & security"},
	{Name: "stunnel4", Group: "Access & security"},
	{Name: "certbot", Group: "Access & security"},
	{Name: "gnupg", Group: "Access & security"},
	{Name: "suricata", Group: "Access & security"},
	{Name: "libxdp1", Group: "Dataplane & networking"},
	{Name: "librte-eal", Group: "Dataplane & networking", prefix: true},
	{Name: "ppp", Group: "Dataplane & networking"},
	{Name: "pdns-recursor", Group: "Dataplane & networking"},
	{Name: "dnsdist", Group: "Dataplane & networking"},
	{Name: "squid", Group: "Dataplane & networking"},
	{Name: "haproxy", Group: "Dataplane & networking"},
	{Name: "nginx", Group: "Dataplane & networking"},
	{Name: "chrony", Group: "Linux services"},
	{Name: "auditd", Group: "Linux services"},
	{Name: "rsyslog", Group: "Linux services"},
	{Name: "python3", Group: "Linux runtime & tools"},
	{Name: "perl", Group: "Linux runtime & tools"},
	{Name: "coreutils", Group: "Linux runtime & tools"},
	{Name: "util-linux", Group: "Linux runtime & tools"},
	{Name: "apt", Group: "Linux runtime & tools"},
	{Name: "dpkg", Group: "Linux runtime & tools"},
	{Name: "kmod", Group: "Linux runtime & tools"},
	{Name: "curl", Group: "Linux runtime & tools"},
	{Name: "wget", Group: "Linux runtime & tools"},
	{Name: "jq", Group: "Linux runtime & tools"},
	{Name: "git", Group: "Linux runtime & tools"},
	{Name: "iperf3", Group: "Linux runtime & tools"},
	{Name: "nmap", Group: "Linux runtime & tools"},
	{Name: "socat", Group: "Linux runtime & tools"},
	{Name: "atop", Group: "Linux runtime & tools"},
	{Name: "btop", Group: "Linux runtime & tools"},
	{Name: "squashfs-tools", Group: "Storage & boot"},
	{Name: "cryptsetup", Group: "Storage & boot"},
	{Name: "grub-efi-amd64", Group: "Storage & boot"},
	{Name: "grub-efi-arm64", Group: "Storage & boot"},
	{Name: "initramfs-tools", Group: "Storage & boot"},
	{Name: "mdadm", Group: "Storage & boot"},
	{Name: "smartmontools", Group: "Storage & boot"},
	{Name: "nvme-cli", Group: "Storage & boot"},
	{Name: "libsqlite3-0", Group: "Linux runtime & tools"},
	{Name: "nano", Group: "Linux runtime & tools"},
}

func CollectOSInfo(root fs.FS) OSInfo {
	var uts unix.Utsname
	var machine string
	if unix.Uname(&uts) == nil {
		machine = unix.ByteSliceToString(uts.Machine[:])
	}
	return readOSInfo(root, machine)
}

func readOSInfo(root fs.FS, machine string) OSInfo {
	info := OSInfo{Architecture: machine}
	if data, err := fs.ReadFile(root, "etc/os-release"); err == nil {
		values := parseOSRelease(string(data))
		info.DistroID = values["ID"]
		info.DistroLike = values["ID_LIKE"]
		info.DistroVersion = values["VERSION_ID"]
		info.DistroCodename = values["VERSION_CODENAME"]
	}
	if data, err := fs.ReadFile(root, "etc/debian_version"); err == nil {
		info.DebianVersion = strings.TrimSpace(string(data))
	}
	if data, err := fs.ReadFile(root, "proc/cmdline"); err == nil {
		info.RunningImage = parseRunningImage(string(data))
	}
	if data, err := fs.ReadFile(root, "proc/sys/kernel/random/boot_id"); err == nil {
		info.BootID = strings.TrimSpace(string(data))
	}
	if value, ok := readUint64(root, "proc/sys/kernel/tainted"); ok {
		info.KernelTaint, info.HasTaint = value, true
	}
	loaded, hasLoaded := readUint64(root, "sys/kernel/kexec_crash_loaded")
	reserved, hasReserved := readUint64(root, "sys/kernel/kexec_crash_size")
	if hasLoaded || hasReserved {
		info.HasKdump = true
		info.HasKdumpLoaded = hasLoaded
		info.KdumpLoaded = loaded != 0
		info.HasKdumpSize = hasReserved
		info.KdumpBytes = reserved
	}
	info.Images, info.HasImages = readInstalledImages(root)
	info.Modules, info.ModuleCount, info.HasModules = readKernelModules(root)
	info.Packages, info.HasPackageDatabase = readInstalledKeyPackages(root)
	return info
}

func parseOSRelease(raw string) map[string]string {
	values := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "ID", "ID_LIKE", "VERSION_ID", "VERSION_CODENAME":
		default:
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') ||
			(value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	return values
}

func parseRunningImage(raw string) string {
	var bootImage string
	for _, field := range strings.Fields(raw) {
		if image, ok := strings.CutPrefix(field, "vyos-union=/boot/"); ok {
			image, _, _ = strings.Cut(strings.Trim(image, "/"), "/")
			return image
		}
		if image, ok := strings.CutPrefix(field, "BOOT_IMAGE=/boot/"); ok {
			bootImage, _, _ = strings.Cut(image, "/")
		}
	}
	return bootImage
}

func readInstalledImages(root fs.FS) ([]string, bool) {
	entries, err := fs.ReadDir(root, "usr/lib/live/mount/persistence/boot")
	if err != nil {
		return nil, false
	}
	var images []string
	for _, entry := range entries {
		if entry.IsDir() {
			images = append(images, entry.Name())
		}
	}
	slices.Sort(images)
	return images, true
}

func readKernelModules(root fs.FS) ([]KernelModule, int, bool) {
	data, err := fs.ReadFile(root, "proc/modules")
	if err != nil {
		return nil, 0, false
	}
	var modules []KernelModule
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 6 {
			continue
		}
		size, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		modules = append(modules, KernelModule{Name: fields[0], SizeBytes: size, State: fields[4]})
	}
	if scanner.Err() != nil {
		return nil, 0, false
	}
	slices.SortFunc(modules, func(a, b KernelModule) int {
		if a.SizeBytes > b.SizeBytes {
			return -1
		}
		if a.SizeBytes < b.SizeBytes {
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return modules, len(modules), true
}

type dpkgStatusRecord struct {
	name, status, architecture, version string
}

func readInstalledKeyPackages(root fs.FS) ([]InstalledPackage, bool) {
	data, err := fs.ReadFile(root, "var/lib/dpkg/status")
	if err != nil {
		return nil, false
	}
	specs := make(map[string]packageSpec, len(keyPackageSpecs))
	for _, spec := range keyPackageSpecs {
		if !spec.prefix {
			specs[spec.Name] = spec
		}
	}
	var records []dpkgStatusRecord
	var current dpkgStatusRecord
	finish := func() {
		if current.name != "" && current.status == "install ok installed" && current.version != "" {
			_, found := specs[current.name]
			if !found {
				for _, candidate := range keyPackageSpecs {
					if candidate.prefix && strings.HasPrefix(current.name, candidate.Name) {
						found = true
						break
					}
				}
			}
			if found {
				records = append(records, current)
			}
		}
		current = dpkgStatusRecord{}
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			finish()
			continue
		}
		key, value, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		switch key {
		case "Package":
			current.name = value
		case "Status":
			current.status = value
		case "Architecture":
			current.architecture = value
		case "Version":
			current.version = value
		}
	}
	if scanner.Err() != nil {
		return nil, false
	}
	finish()

	byName := make(map[string]dpkgStatusRecord, len(records))
	for _, record := range records {
		byName[record.name] = record
	}
	var packages []InstalledPackage
	for _, spec := range keyPackageSpecs {
		if spec.prefix {
			var names []string
			for name := range byName {
				if strings.HasPrefix(name, spec.Name) {
					names = append(names, name)
				}
			}
			slices.Sort(names)
			for _, name := range names {
				record := byName[name]
				packages = append(packages, InstalledPackage{Name: name, Version: record.version, Architecture: record.architecture, Group: spec.Group})
			}
			continue
		}
		if record, ok := byName[spec.Name]; ok {
			packages = append(packages, InstalledPackage{Name: record.name, Version: record.version, Architecture: record.architecture, Group: spec.Group})
		}
	}
	return packages, true
}
