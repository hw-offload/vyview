package system

import (
	"bufio"
	"io/fs"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
)

type Pressure struct {
	SomeAvg10, SomeAvg60, SomeAvg300 float64
	FullAvg10, FullAvg60, FullAvg300 float64
	HasSome, HasFull                 bool
}

type MemoryActivity struct {
	SwapInPages, SwapOutPages                                   uint64
	MajorFaults, OOMKills                                       uint64
	OOMKillDelta                                                uint64
	ReclaimScan, ReclaimSteal                                   uint64
	HasCounters                                                 bool
	HasSwapIn, HasSwapOut                                       bool
	HasMajorFaults, HasOOMKills, HasOOMDelta                    bool
	HasReclaimScan, HasReclaimSteal                             bool
	SwapInPerSecond                                             float64
	SwapOutPerSecond                                            float64
	MajorFaultsPerSecond                                        float64
	ReclaimScanPerSecond                                        float64
	ReclaimStealPerSecond                                       float64
	HasRates                                                    bool
	HasSwapInRate, HasSwapOutRate                               bool
	HasMajorFaultsRate, HasReclaimScanRate, HasReclaimStealRate bool
}

type CPUInfo struct {
	Sockets, PhysicalCores, LogicalCPUs int
	BaseFrequencyHz, MaxFrequencyHz     uint64
	CurrentFrequencyHz                  uint64
	FrequencyDriver, Governor           string
	PowerPreference, Virtualization     string
	IsVirtualMachine                    bool
	Caches                              []CPUCache
	Threads, ProcessCount               uint64
	RunQueue, Blocked                   uint64
	HasThreads, HasProcessCount         bool
	HasRunQueue, HasBlocked             bool
	Pressure                            *Pressure
	IdleStates                          []CPUIdleState
}

type CPUCache struct {
	Level, Type, Size, SharedCPUs string
}

type CPUIdleState struct {
	Name   string
	TimeUS uint64
	Usage  uint64
}

type ThermalZone struct {
	Name  string
	Trips []ThermalTrip
}

type ThermalTrip struct {
	Type string
	Temp float64
}

type CoolingDevice struct {
	Type     string
	Current  uint64
	Maximum  uint64
	HasState bool
}

type CPUThrottle struct {
	CoreCount, PackageCount       uint64
	CoreTimeMS, PackageTimeMS     uint64
	HasCoreCount, HasPackageCount bool
	HasCoreTime, HasPackageTime   bool
}

type BlockDevice struct {
	Name                               string
	Model                              string
	SizeBytes                          uint64
	HasSize                            bool
	Rotational, Removable, RO          bool
	HasRotational, HasRemovable, HasRO bool
	LogicalBlockBytes                  uint64
	PhysicalBlockBytes                 uint64
	Partitions                         []BlockPartition
	Counters                           DiskCounters
	IO                                 DiskRates
}

type BlockPartition struct {
	Name      string
	Number    uint64
	SizeBytes uint64
	HasSize   bool
}

type DiskCounters struct {
	Reads, SectorsRead, ReadMS      uint64
	Writes, SectorsWritten, WriteMS uint64
	IOMS                            uint64
	HasCounters                     bool
}

type DiskRates struct {
	ReadBytesPerSecond, WriteBytesPerSecond float64
	BusyPercent, AverageLatencyMS           float64
	HasRate                                 bool
}

func CPUUsageBreakdown(previous, current CPUStat) (map[string]float64, bool) {
	previousTotal, currentTotal := previous.Total(), current.Total()
	if currentTotal <= previousTotal {
		return nil, false
	}
	fields := []struct {
		name        string
		before, now uint64
	}{
		{"User", previous.User, current.User},
		{"Nice", previous.Nice, current.Nice},
		{"System", previous.System, current.System},
		{"Idle", previous.Idle, current.Idle},
		{"I/O wait", previous.IOWait, current.IOWait},
		{"IRQ", previous.IRQ, current.IRQ},
		{"SoftIRQ", previous.SoftIRQ, current.SoftIRQ},
		{"Steal", previous.Steal, current.Steal},
	}
	deltaTotal := currentTotal - previousTotal
	out := make(map[string]float64, len(fields))
	for _, field := range fields {
		if field.now < field.before {
			return nil, false
		}
		out[field.name] = 100 * float64(field.now-field.before) / float64(deltaTotal)
	}
	return out, true
}

func readCPUInfo(root fs.FS) CPUInfo {
	var info CPUInfo
	if data, err := fs.ReadFile(root, "proc/stat"); err == nil {
		for _, stat := range parseProcStat(string(data)) {
			if stat.Name != "cpu" {
				info.LogicalCPUs++
			}
		}
	}

	cpuDirs, _ := fs.ReadDir(root, "sys/devices/system/cpu")
	packages := make(map[string]bool)
	cores := make(map[string]bool)
	for _, entry := range cpuDirs {
		if !strings.HasPrefix(entry.Name(), "cpu") {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "cpu")); err != nil {
			continue
		}
		base := path.Join("sys/devices/system/cpu", entry.Name(), "topology")
		if online, ok := readUint64(root, path.Join("sys/devices/system/cpu", entry.Name(), "online")); ok && online == 0 {
			continue
		}
		packageID := strings.TrimSpace(readFileString(root, path.Join(base, "physical_package_id")))
		coreID := strings.TrimSpace(readFileString(root, path.Join(base, "core_id")))
		if packageID != "" && coreID != "" {
			packages[packageID] = true
			cores[packageID+":"+coreID] = true
		}
	}
	info.Sockets = len(packages)
	info.PhysicalCores = len(cores)
	info.ProcessCount, info.HasProcessCount = countProcProcesses(root)
	if data, err := fs.ReadFile(root, "proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			key, value, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			switch strings.TrimSpace(key) {
			case "flags", "Features":
				for _, flag := range strings.Fields(value) {
					switch strings.ToLower(flag) {
					case "vmx", "svm":
						info.Virtualization = strings.ToUpper(flag)
					case "hypervisor":
						info.IsVirtualMachine = true
					}
				}
			}
		}
	}
	info.FrequencyDriver = readFirst(root,
		"sys/devices/system/cpu/cpufreq/policy0/scaling_driver",
		"sys/devices/system/cpu/cpu0/cpufreq/scaling_driver")
	info.Governor = readFirst(root,
		"sys/devices/system/cpu/cpufreq/policy0/scaling_governor",
		"sys/devices/system/cpu/cpu0/cpufreq/scaling_governor")
	info.PowerPreference = readFirst(root,
		"sys/devices/system/cpu/cpufreq/policy0/energy_performance_preference",
		"sys/devices/system/cpu/cpu0/cpufreq/energy_performance_preference")
	info.BaseFrequencyHz = readFrequency(root,
		"sys/devices/system/cpu/cpufreq/policy0/base_frequency",
		"sys/devices/system/cpu/cpu0/cpufreq/base_frequency")
	info.MaxFrequencyHz = readFrequency(root,
		"sys/devices/system/cpu/cpufreq/policy0/cpuinfo_max_freq",
		"sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq")
	info.CurrentFrequencyHz = readFrequency(root,
		"sys/devices/system/cpu/cpufreq/policy0/scaling_cur_freq",
		"sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq")
	info.Caches = readCPUCaches(root)
	return info
}

func readCPUCaches(root fs.FS) []CPUCache {
	dir := "sys/devices/system/cpu/cpu0/cache"
	entries, err := fs.ReadDir(root, dir)
	if err != nil {
		return nil
	}
	var caches []CPUCache
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "index") {
			continue
		}
		base := path.Join(dir, entry.Name())
		level := strings.TrimSpace(readFileString(root, path.Join(base, "level")))
		cacheType := strings.TrimSpace(readFileString(root, path.Join(base, "type")))
		size := strings.TrimSpace(readFileString(root, path.Join(base, "size")))
		if level == "" || cacheType == "" || size == "" {
			continue
		}
		caches = append(caches, CPUCache{
			Level: level, Type: cacheType, Size: size,
			SharedCPUs: strings.TrimSpace(readFileString(root, path.Join(base, "shared_cpu_list"))),
		})
	}
	slices.SortFunc(caches, func(a, b CPUCache) int {
		if a.Level != b.Level {
			return strings.Compare(a.Level, b.Level)
		}
		return strings.Compare(a.Type, b.Type)
	})
	return caches
}

func readFrequency(root fs.FS, paths ...string) uint64 {
	raw := readUintFirst(root, paths...)
	if raw == 0 || raw > math.MaxUint64/1000 {
		return 0
	}
	return raw * 1000
}

func readUintFirst(root fs.FS, paths ...string) uint64 {
	for _, name := range paths {
		if value, ok := readUint64(root, name); ok {
			return value
		}
	}
	return 0
}

func readFirst(root fs.FS, paths ...string) string {
	for _, name := range paths {
		if value := strings.TrimSpace(readFileString(root, name)); value != "" {
			return value
		}
	}
	return ""
}

func countProcProcesses(root fs.FS) (uint64, bool) {
	entries, err := fs.ReadDir(root, "proc")
	if err != nil {
		return 0, false
	}
	var count uint64
	for _, entry := range entries {
		if entry.IsDir() {
			if _, err := strconv.ParseUint(entry.Name(), 10, 32); err == nil {
				count++
			}
		}
	}
	return count, true
}

func readRunQueue(root fs.FS) (uint64, uint64, bool, bool) {
	data, err := fs.ReadFile(root, "proc/stat")
	if err != nil {
		return 0, 0, false, false
	}
	var running, blocked uint64
	var hasRunning, hasBlocked bool
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "procs_running":
			running, hasRunning = value, true
		case "procs_blocked":
			blocked, hasBlocked = value, true
		}
	}
	return running, blocked, hasRunning, hasBlocked
}

func readPressure(root fs.FS, name string) *Pressure {
	data, err := fs.ReadFile(root, name)
	if err != nil {
		return nil
	}
	pressure := &Pressure{}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		values := make(map[string]float64, 3)
		for _, field := range fields[1:] {
			key, raw, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			value, err := strconv.ParseFloat(raw, 64)
			if err == nil && value >= 0 && !math.IsNaN(value) && !math.IsInf(value, 0) {
				values[key] = value
			}
		}
		avg10, ok10 := values["avg10"]
		avg60, ok60 := values["avg60"]
		avg300, ok300 := values["avg300"]
		if !ok10 || !ok60 || !ok300 {
			continue
		}
		switch fields[0] {
		case "some":
			pressure.SomeAvg10, pressure.SomeAvg60, pressure.SomeAvg300 = avg10, avg60, avg300
			pressure.HasSome = true
		case "full":
			pressure.FullAvg10, pressure.FullAvg60, pressure.FullAvg300 = avg10, avg60, avg300
			pressure.HasFull = true
		}
	}
	if !pressure.HasSome && !pressure.HasFull {
		return nil
	}
	return pressure
}

func readMemoryActivity(root fs.FS) MemoryActivity {
	data, err := fs.ReadFile(root, "proc/vmstat")
	if err != nil {
		return MemoryActivity{}
	}
	values := make(map[string]uint64)
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			continue
		}
		switch fields[0] {
		case "pswpin", "pswpout", "pgmajfault", "oom_kill", "pgscan_direct", "pgsteal_direct":
			if value, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
				values[fields[0]] = value
			}
		}
	}
	if scanner.Err() != nil {
		return MemoryActivity{}
	}
	_, hasIn := values["pswpin"]
	_, hasOut := values["pswpout"]
	_, hasFaults := values["pgmajfault"]
	_, hasOOM := values["oom_kill"]
	_, hasScan := values["pgscan_direct"]
	_, hasSteal := values["pgsteal_direct"]
	return MemoryActivity{
		SwapInPages: values["pswpin"], SwapOutPages: values["pswpout"],
		MajorFaults: values["pgmajfault"], OOMKills: values["oom_kill"],
		ReclaimScan: values["pgscan_direct"], ReclaimSteal: values["pgsteal_direct"],
		HasCounters: hasIn || hasOut || hasFaults || hasOOM || hasScan || hasSteal,
		HasSwapIn:   hasIn, HasSwapOut: hasOut, HasMajorFaults: hasFaults, HasOOMKills: hasOOM,
		HasReclaimScan: hasScan, HasReclaimSteal: hasSteal,
	}
}

func readZramStats(root fs.FS) (original, compressed, memory uint64, devices int, ok bool) {
	entries, err := fs.ReadDir(root, "sys/block")
	if err != nil {
		return 0, 0, 0, 0, false
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "zram") {
			continue
		}
		fields := strings.Fields(readFileString(root, path.Join("sys/block", entry.Name(), "mm_stat")))
		if len(fields) < 3 {
			continue
		}
		values := [3]uint64{}
		valid := true
		for i := range values {
			value, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				valid = false
				break
			}
			values[i] = value
		}
		if !valid {
			continue
		}
		if original > ^uint64(0)-values[0] || compressed > ^uint64(0)-values[1] || memory > ^uint64(0)-values[2] {
			continue
		}
		original += values[0]
		compressed += values[1]
		memory += values[2]
		devices++
	}
	return original, compressed, memory, devices, devices > 0
}

func readCPUIdleStates(root fs.FS) []CPUIdleState {
	base := "sys/devices/system/cpu"
	cpus, err := fs.ReadDir(root, base)
	if err != nil {
		return nil
	}
	states := make(map[string]CPUIdleState)
	for _, cpu := range cpus {
		if !strings.HasPrefix(cpu.Name(), "cpu") {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimPrefix(cpu.Name(), "cpu")); err != nil {
			continue
		}
		idleDir := path.Join(base, cpu.Name(), "cpuidle")
		entries, err := fs.ReadDir(root, idleDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), "state") {
				continue
			}
			dir := path.Join(idleDir, entry.Name())
			name := strings.TrimSpace(readFileString(root, path.Join(dir, "name")))
			timeUS, hasTime := readUint64(root, path.Join(dir, "time"))
			usage, hasUsage := readUint64(root, path.Join(dir, "usage"))
			if name == "" || !hasTime || !hasUsage {
				continue
			}
			state := states[name]
			state.Name = name
			state.TimeUS += timeUS
			state.Usage += usage
			states[name] = state
		}
	}
	out := make([]CPUIdleState, 0, len(states))
	for _, state := range states {
		out = append(out, state)
	}
	slices.SortFunc(out, func(a, b CPUIdleState) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func readBlockDevices(root fs.FS) []BlockDevice {
	entries, err := fs.ReadDir(root, "sys/block")
	if err != nil {
		return nil
	}
	var devices []BlockDevice
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") ||
			strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "md") ||
			strings.HasPrefix(name, "zram") {
			continue
		}
		base := path.Join("sys/block", name)
		size, hasSize := readUint64(root, path.Join(base, "size"))
		device := BlockDevice{Name: name, HasSize: hasSize}
		if hasSize && size <= math.MaxUint64/512 {
			device.SizeBytes = size * 512
		} else {
			device.HasSize = false
		}
		device.Model = strings.TrimSpace(readFileString(root, path.Join(base, "device/model")))
		if device.Model == "" {
			device.Model = strings.TrimSpace(readFileString(root, path.Join(base, "device/name")))
		}
		if value, ok := readUint64(root, path.Join(base, "queue/rotational")); ok {
			device.Rotational, device.HasRotational = value != 0, true
		}
		if value, ok := readUint64(root, path.Join(base, "removable")); ok {
			device.Removable, device.HasRemovable = value != 0, true
		}
		if value, ok := readUint64(root, path.Join(base, "ro")); ok {
			device.RO, device.HasRO = value != 0, true
		}
		device.LogicalBlockBytes, _ = readUint64(root, path.Join(base, "queue/logical_block_size"))
		device.PhysicalBlockBytes, _ = readUint64(root, path.Join(base, "queue/physical_block_size"))
		children, _ := fs.ReadDir(root, base)
		for _, child := range children {
			partPath := path.Join(base, child.Name(), "partition")
			partNum, ok := readUint64(root, partPath)
			if !ok {
				continue
			}
			partSectors, hasPartSize := readUint64(root, path.Join(base, child.Name(), "size"))
			part := BlockPartition{Name: child.Name(), Number: partNum, HasSize: hasPartSize}
			if hasPartSize && partSectors <= math.MaxUint64/512 {
				part.SizeBytes = partSectors * 512
			} else {
				part.HasSize = false
			}
			device.Partitions = append(device.Partitions, part)
		}
		slices.SortFunc(device.Partitions, func(a, b BlockPartition) int {
			return cmpUint64(a.Number, b.Number)
		})
		devices = append(devices, device)
	}
	slices.SortFunc(devices, func(a, b BlockDevice) int { return strings.Compare(a.Name, b.Name) })
	return devices
}

func readDiskCounters(root fs.FS) map[string]DiskCounters {
	data, err := fs.ReadFile(root, "proc/diskstats")
	if err != nil {
		return nil
	}
	out := make(map[string]DiskCounters)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 14 {
			continue
		}
		values := make([]uint64, 11)
		valid := true
		for i := 0; i < len(values); i++ {
			value, err := strconv.ParseUint(fields[i+3], 10, 64)
			if err != nil {
				valid = false
				break
			}
			values[i] = value
		}
		if !valid {
			continue
		}
		out[fields[2]] = DiskCounters{
			Reads: values[0], SectorsRead: values[2], ReadMS: values[3],
			Writes: values[4], SectorsWritten: values[6], WriteMS: values[7],
			IOMS: values[9], HasCounters: true,
		}
	}
	return out
}

func mergeDiskCounters(devices []BlockDevice, counters map[string]DiskCounters) []BlockDevice {
	if len(devices) == 0 || len(counters) == 0 {
		return devices
	}
	merged := append([]BlockDevice(nil), devices...)
	for i := range merged {
		merged[i].Counters = counters[merged[i].Name]
	}
	return merged
}

func readThermalZones(root fs.FS) []ThermalZone {
	entries, err := fs.ReadDir(root, "sys/class/thermal")
	if err != nil {
		return nil
	}
	var zones []ThermalZone
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "thermal_zone") {
			continue
		}
		dir := path.Join("sys/class/thermal", entry.Name())
		name := strings.TrimSpace(readFileString(root, path.Join(dir, "type")))
		if name == "" {
			name = entry.Name()
		}
		zone := ThermalZone{Name: name}
		files, _ := fs.ReadDir(root, dir)
		for _, file := range files {
			if !strings.HasPrefix(file.Name(), "trip_point_") || !strings.HasSuffix(file.Name(), "_type") {
				continue
			}
			prefix := strings.TrimSuffix(file.Name(), "_type")
			tripType := strings.TrimSpace(readFileString(root, path.Join(dir, file.Name())))
			temp, ok := readInt64(root, path.Join(dir, prefix+"_temp"))
			if tripType == "" || !ok || temp <= 0 || temp > 200000 {
				continue
			}
			zone.Trips = append(zone.Trips, ThermalTrip{Type: tripType, Temp: float64(temp) / 1000})
		}
		slices.SortFunc(zone.Trips, func(a, b ThermalTrip) int {
			if a.Temp < b.Temp {
				return -1
			}
			if a.Temp > b.Temp {
				return 1
			}
			return strings.Compare(a.Type, b.Type)
		})
		if len(zone.Trips) > 0 {
			zones = append(zones, zone)
		}
	}
	slices.SortFunc(zones, func(a, b ThermalZone) int { return strings.Compare(a.Name, b.Name) })
	return zones
}

func readCoolingDevices(root fs.FS) []CoolingDevice {
	entries, err := fs.ReadDir(root, "sys/class/thermal")
	if err != nil {
		return nil
	}
	var devices []CoolingDevice
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "cooling_device") {
			continue
		}
		dir := path.Join("sys/class/thermal", entry.Name())
		kind := strings.TrimSpace(readFileString(root, path.Join(dir, "type")))
		current, hasCurrent := readUint64(root, path.Join(dir, "cur_state"))
		maximum, hasMaximum := readUint64(root, path.Join(dir, "max_state"))
		if kind == "" || !hasCurrent || !hasMaximum || current > maximum {
			continue
		}
		devices = append(devices, CoolingDevice{Type: kind, Current: current, Maximum: maximum, HasState: true})
	}
	slices.SortFunc(devices, func(a, b CoolingDevice) int {
		if a.Type != b.Type {
			return strings.Compare(a.Type, b.Type)
		}
		if a.Maximum < b.Maximum {
			return -1
		}
		if a.Maximum > b.Maximum {
			return 1
		}
		return 0
	})
	return devices
}

func readCPUThrottle(root fs.FS) *CPUThrottle {
	base := "sys/devices/system/cpu/cpu0/thermal_throttle"
	throttle := &CPUThrottle{}
	throttle.CoreCount, throttle.HasCoreCount = readUint64(root, path.Join(base, "core_throttle_count"))
	throttle.PackageCount, throttle.HasPackageCount = readUint64(root, path.Join(base, "package_throttle_count"))
	throttle.CoreTimeMS, throttle.HasCoreTime = readUint64(root, path.Join(base, "core_throttle_total_time_ms"))
	throttle.PackageTimeMS, throttle.HasPackageTime = readUint64(root, path.Join(base, "package_throttle_total_time_ms"))
	if !throttle.HasCoreCount && !throttle.HasPackageCount && !throttle.HasCoreTime && !throttle.HasPackageTime {
		return nil
	}
	return throttle
}

func cmpUint64(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
