package system

import (
	"math"
	"reflect"
	"testing"
	"testing/fstest"
)

func TestCollectCryptoEngines(t *testing.T) {
	root := fstest.MapFS{
		"proc/crypto": {Data: []byte(`name : cbc(aes)
driver : cbc-aes-aesni
internal : no

name : xts(aes)
driver : xts-aes-vaes-avx2

name : ecb(aes)
driver : __ecb-aes-aesni
internal : yes

name : cbc(aes)
driver : cbc-aes-ccp

name : cbc(aes)
driver : qat_aes_cbc
selftest : failed

name : gcm(aes)
driver : qat_aes_gcm

name : gcm(aes)
driver : gcm-aes-caam-qi

name : gcm(aes)
driver : gcm-aes-caam-qi

name : aes
driver : aes-ce

name : aes
driver : aes-generic

name : unknown
driver : unknown-accelerator`)},
	}
	got := CollectFast(root, CollectSlow(root)).CryptoEngines
	want := []CryptoEngine{
		{CryptoSoftware, 1}, {CryptoX86, 2}, {CryptoARM, 1},
		{CryptoCCP, 1}, {CryptoQAT, 1}, {CryptoCAAM, 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("crypto engines = %+v, want %+v", got, want)
	}
	if got := CollectSlow(fstest.MapFS{}).CryptoEngines; len(got) != 0 {
		t.Fatalf("missing registry reported engines: %+v", got)
	}
}

func TestCollect(t *testing.T) {
	root := fstest.MapFS{
		"proc/sys/kernel/hostname":                  {Data: []byte("vyos-mono\n")},
		"proc/sys/kernel/osrelease":                 {Data: []byte("6.18.2-vyos\n")},
		"opt/vyatta/etc/version":                    {Data: []byte("Version:      VyOS 1.5-rolling-20261120\n")},
		"etc/debian_version":                        {Data: []byte("13.2\n")},
		"sys/firmware/devicetree/base/model":        {Data: []byte("Mono Gateway LS1046A\x00")},
		"proc/uptime":                               {Data: []byte("90061.50 100.00\n")},
		"proc/loadavg":                              {Data: []byte("0.10 0.20 0.30 1/100 42\n")},
		"proc/meminfo":                              {Data: []byte("MemTotal: 1000 kB\nMemAvailable: 250 kB\n")},
		"proc/stat":                                 {Data: []byte("cpu  100 0 50 850 0 0 0 0\ncpu0 50 0 25 425 0 0 0 0\ncpu1 50 0 25 425 0 0 0 0\n")},
		"sys/class/hwmon/hwmon0/name":               {Data: []byte("0x0000000001afd000:00\n")},
		"sys/class/hwmon/hwmon0/temp1_input":        {Data: []byte("42465\n")},
		"sys/class/hwmon/hwmon1/name":               {Data: []byte("cluster_thermal\n")},
		"sys/class/hwmon/hwmon1/temp1_input":        {Data: []byte("51000\n")},
		"sys/class/hwmon/hwmon2/name":               {Data: []byte("tmp431\n")},
		"sys/class/hwmon/hwmon2/temp1_input":        {Data: []byte("33125\n")},
		"sys/class/hwmon/hwmon2/temp2_input":        {Data: []byte("51500\n")},
		"sys/class/hwmon/hwmon2/temp2_crit":         {Data: []byte("85000\n")},
		"sys/class/hwmon/hwmon3/name":               {Data: []byte("tmp431\n")},
		"sys/class/hwmon/hwmon3/temp1_input":        {Data: []byte("39250\n")},
		"sys/class/hwmon/hwmon3/temp2_input":        {Data: []byte("0\n")}, // disconnected diode must be skipped
		"sys/class/hwmon/hwmon4/name":               {Data: []byte("emc2305\n")},
		"sys/class/hwmon/hwmon4/fan1_input":         {Data: []byte("1102\n")},
		"sys/class/hwmon/hwmon5/name":               {Data: []byte("ina234\n")},
		"sys/class/hwmon/hwmon5/of_node/label":      {Data: []byte("USB Power Delivery\x00")},
		"sys/class/hwmon/hwmon5/power1_input":       {Data: []byte("10800000\n")},
		"sys/class/hwmon/hwmon5/in1_input":          {Data: []byte("1250\n")},
		"sys/class/hwmon/hwmon5/curr1_input":        {Data: []byte("33\n")},
		"sys/block/mmcblk0/device/name":             {Data: []byte("BGND3R\n")},
		"sys/block/mmcblk0/device/life_time":        {Data: []byte("0x02 0x03\n")},
		"sys/block/mmcblk0/device/pre_eol_info":     {Data: []byte("0x01\n")},
		"proc/sys/net/netfilter/nf_conntrack_count": {Data: []byte("12400\n")},
		"proc/sys/net/netfilter/nf_conntrack_max":   {Data: []byte("262144\n")},
	}
	snapshot := Collect(root)
	if snapshot.Hostname != "vyos-mono" {
		t.Fatalf("unexpected hostname: %q", snapshot.Hostname)
	}
	if snapshot.OSPrettyName != "VyOS 1.5-rolling-20261120" {
		t.Fatalf("unexpected OS: %q", snapshot.OSPrettyName)
	}
	if snapshot.DebianVersion != "13.2" {
		t.Fatalf("unexpected Debian version: %q", snapshot.DebianVersion)
	}
	if snapshot.Kernel != "6.18.2-vyos" || snapshot.CPUModel != "Mono Gateway LS1046A" {
		t.Fatalf("unexpected kernel/model: %q / %q", snapshot.Kernel, snapshot.CPUModel)
	}
	if snapshot.UptimeSeconds == nil || *snapshot.UptimeSeconds != 90061.5 || FormatUptime(*snapshot.UptimeSeconds) != "1d 1h 1m" {
		t.Fatalf("unexpected uptime: %v", snapshot.UptimeSeconds)
	}
	if snapshot.Load == nil || *snapshot.Load != [3]float64{0.1, 0.2, 0.3} {
		t.Fatalf("unexpected load: %v", snapshot.Load)
	}
	if snapshot.Memory == nil || snapshot.Memory.TotalBytes != 1024000 || snapshot.Memory.AvailableBytes != 256000 {
		t.Fatalf("unexpected memory: %+v", snapshot.Memory)
	}
	if len(snapshot.CPUs) != 3 || snapshot.CPUs[0].Name != "cpu" || snapshot.CPUs[1].Name != "cpu0" {
		t.Fatalf("unexpected CPUs: %+v", snapshot.CPUs)
	}
	// Expect 5 valid thermals (PHY 0, CPU Cluster, tmp431 #1 local, tmp431 #1 remote, tmp431 #2 local); 0 mC remote diode skipped.
	if len(snapshot.Thermals) != 5 {
		t.Fatalf("expected 5 thermals (skipping 0C disconnected diode), got %d: %+v", len(snapshot.Thermals), snapshot.Thermals)
	}
	names := map[string]float64{}
	for _, th := range snapshot.Thermals {
		names[th.Name] = th.TempC
	}
	if math.Abs(names["Ethernet PHY 0"]-42.465) > 0.01 || names["CPU Cluster"] != 51.0 || names["tmp431 #1 · remote"] != 51.5 {
		t.Fatalf("unexpected thermal names/values: %+v", names)
	}
	if len(snapshot.Fans) != 1 || snapshot.Fans[0].RPM != 1102 || snapshot.Fans[0].Name != "Fan controller · fan1" {
		t.Fatalf("unexpected fans: %+v", snapshot.Fans)
	}
	if len(snapshot.PowerRails) != 1 || snapshot.PowerRails[0].Name != "USB Power Delivery" || math.Abs(snapshot.PowerRails[0].Watts-10.8) > 0.01 {
		t.Fatalf("unexpected power rails: %+v", snapshot.PowerRails)
	}
	if len(snapshot.Storage) != 1 || snapshot.Storage[0].TypeBPct != "20–30%" || snapshot.Storage[0].MaxPct != 30 || snapshot.Storage[0].PreEOL != "Normal" {
		t.Fatalf("unexpected storage wear: %+v", snapshot.Storage)
	}
	if snapshot.Conntrack == nil || snapshot.Conntrack.Count != 12400 || snapshot.Conntrack.Max != 262144 {
		t.Fatalf("unexpected conntrack: %+v", snapshot.Conntrack)
	}
}

func TestCPUUsagePercent(t *testing.T) {
	prev := CPUStat{Name: "cpu", User: 100, System: 50, Idle: 850}
	curr := CPUStat{Name: "cpu", User: 120, System: 60, Idle: 920}
	pct, ok := CPUUsagePercent(prev, curr)
	if !ok || math.Abs(pct-30.0) > 0.001 {
		t.Fatalf("expected 30%%, got %.3f (ok=%v)", pct, ok)
	}
	if _, ok := CPUUsagePercent(curr, prev); ok {
		t.Fatal("expected false on non-increasing counters")
	}
}

func TestCollectUnavailableOrMalformed(t *testing.T) {
	root := fstest.MapFS{
		"proc/uptime":  {Data: []byte("-1 0\n")},
		"proc/loadavg": {Data: []byte("0.1 invalid 0.3\n")},
		"proc/meminfo": {Data: []byte("MemTotal: 100 kB\nMemAvailable: 101 kB\n")},
	}
	snapshot := Collect(root)
	if snapshot.UptimeSeconds != nil || snapshot.Load != nil || snapshot.Memory != nil {
		t.Fatalf("malformed data must be unavailable: %+v", snapshot)
	}
	if snapshot := Collect(fstest.MapFS{}); snapshot.UptimeSeconds != nil || snapshot.Load != nil || snapshot.Memory != nil || len(snapshot.Thermals) != 0 {
		t.Fatalf("missing data must be unavailable: %+v", snapshot)
	}
}

func TestCollectReadsSwapOnlyWhenConfigured(t *testing.T) {
	withSwap := Collect(fstest.MapFS{"proc/meminfo": {Data: []byte("MemTotal: 1000 kB\nMemAvailable: 250 kB\nSwapTotal: 400 kB\nSwapFree: 100 kB\n")}})
	if m := withSwap.Memory; m == nil || !m.HasSwap || m.SwapTotalBytes != 409600 || m.SwapFreeBytes != 102400 {
		t.Fatalf("swap = %+v", withSwap.Memory)
	}
	noSwap := Collect(fstest.MapFS{"proc/meminfo": {Data: []byte("MemTotal: 1000 kB\nMemAvailable: 250 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n")}})
	if m := noSwap.Memory; m == nil || m.HasSwap {
		t.Fatalf("a zero-sized swap is not configured swap: %+v", noSwap.Memory)
	}
}

func TestCollectExtendedSystemVitals(t *testing.T) {
	root := fstest.MapFS{
		"proc/loadavg":         {Data: []byte("0.30 0.20 0.10 2/9 42\n")},
		"proc/stat":            {Data: []byte("cpu  100 10 50 840 5 2 3 0\ncpu0 50 5 25 420 2 1 1 0\ncpu1 50 5 25 420 3 1 2 0\nprocs_running 2\nprocs_blocked 1\n")},
		"proc/cpuinfo":         {Data: []byte("processor : 0\nflags : fpu vmx hypervisor\n")},
		"proc/meminfo":         {Data: []byte("MemTotal: 8192 kB\nMemAvailable: 4096 kB\nCached: 1024 kB\nBuffers: 128 kB\nAnonPages: 2048 kB\nCommitted_AS: 3072 kB\nCommitLimit: 6144 kB\nSlab: 300 kB\nSReclaimable: 100 kB\nSUnreclaim: 200 kB\nPageTables: 64 kB\nKernelStack: 32 kB\nPercpu: 16 kB\nUnevictable: 8 kB\nMlocked: 4 kB\nHugePages_Total: 2\nHugePages_Free: 0\nHugepagesize: 2048 kB\nHardwareCorrupted: 0 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n")},
		"proc/vmstat":          {Data: []byte("pswpin 11\npswpout 12\npgmajfault 13\noom_kill 0\npgscan_direct 14\npgsteal_direct 15\n")},
		"proc/pressure/cpu":    {Data: []byte("some avg10=1.25 avg60=2.50 avg300=3.75 total=100\n")},
		"proc/pressure/memory": {Data: []byte("some avg10=0.25 avg60=0.50 avg300=0.75 total=100\nfull avg10=0.10 avg60=0.20 avg300=0.30 total=40\n")},
		"proc/diskstats":       {Data: []byte("259 0 nvme0n1 100 0 200 30 50 0 400 40 0 70 80\n")},
		"proc/42/status":       {Data: []byte("Name: test\n")},
		"sys/devices/system/cpu/cpu0/topology/physical_package_id":                    {Data: []byte("0\n")},
		"sys/devices/system/cpu/cpu0/topology/core_id":                                {Data: []byte("0\n")},
		"sys/devices/system/cpu/cpu1/topology/physical_package_id":                    {Data: []byte("0\n")},
		"sys/devices/system/cpu/cpu1/topology/core_id":                                {Data: []byte("1\n")},
		"sys/devices/system/cpu/cpufreq/policy0/base_frequency":                       {Data: []byte("2000000\n")},
		"sys/devices/system/cpu/cpufreq/policy0/cpuinfo_max_freq":                     {Data: []byte("3800000\n")},
		"sys/devices/system/cpu/cpufreq/policy0/scaling_cur_freq":                     {Data: []byte("3000000\n")},
		"sys/devices/system/cpu/cpufreq/policy0/scaling_driver":                       {Data: []byte("intel_pstate\n")},
		"sys/devices/system/cpu/cpufreq/policy0/scaling_governor":                     {Data: []byte("performance\n")},
		"sys/devices/system/cpu/cpufreq/policy0/energy_performance_preference":        {Data: []byte("performance\n")},
		"sys/devices/system/cpu/cpu0/cache/index0/level":                              {Data: []byte("1\n")},
		"sys/devices/system/cpu/cpu0/cache/index0/type":                               {Data: []byte("Data\n")},
		"sys/devices/system/cpu/cpu0/cache/index0/size":                               {Data: []byte("32K\n")},
		"sys/devices/system/cpu/cpu0/cache/index0/shared_cpu_list":                    {Data: []byte("0-1\n")},
		"sys/devices/system/cpu/cpu0/cpuidle/state0/name":                             {Data: []byte("C1\n")},
		"sys/devices/system/cpu/cpu0/cpuidle/state0/time":                             {Data: []byte("1000\n")},
		"sys/devices/system/cpu/cpu0/cpuidle/state0/usage":                            {Data: []byte("10\n")},
		"sys/class/thermal/thermal_zone0/type":                                        {Data: []byte("cpu-zone\n")},
		"sys/class/thermal/thermal_zone0/trip_point_0_type":                           {Data: []byte("critical\n")},
		"sys/class/thermal/thermal_zone0/trip_point_0_temp":                           {Data: []byte("100000\n")},
		"sys/class/thermal/cooling_device0/type":                                      {Data: []byte("Fan\n")},
		"sys/class/thermal/cooling_device0/cur_state":                                 {Data: []byte("0\n")},
		"sys/class/thermal/cooling_device0/max_state":                                 {Data: []byte("1\n")},
		"sys/devices/system/cpu/cpu0/thermal_throttle/package_throttle_count":         {Data: []byte("3\n")},
		"sys/devices/system/cpu/cpu0/thermal_throttle/package_throttle_total_time_ms": {Data: []byte("0\n")},
		"sys/block/nvme0n1/size":                                                      {Data: []byte("1000\n")},
		"sys/block/nvme0n1/device/model":                                              {Data: []byte("Example NVMe\n")},
		"sys/block/nvme0n1/queue/rotational":                                          {Data: []byte("0\n")},
		"sys/block/nvme0n1/removable":                                                 {Data: []byte("0\n")},
		"sys/block/nvme0n1/ro":                                                        {Data: []byte("0\n")},
		"sys/block/nvme0n1/queue/logical_block_size":                                  {Data: []byte("512\n")},
		"sys/block/nvme0n1/queue/physical_block_size":                                 {Data: []byte("4096\n")},
		"sys/block/nvme0n1/nvme0n1p1/partition":                                       {Data: []byte("1\n")},
		"sys/block/nvme0n1/nvme0n1p1/size":                                            {Data: []byte("500\n")},
		"sys/block/zram0/mm_stat":                                                     {Data: []byte("4096 2048 3072 0 0 0 0 0 0\n")},
	}

	slow := CollectSlow(root)
	snapshot := CollectFast(root, slow)
	if snapshot.CPUInfo.LogicalCPUs != 2 || snapshot.CPUInfo.PhysicalCores != 2 || snapshot.CPUInfo.Sockets != 1 {
		t.Fatalf("CPU topology = %+v", snapshot.CPUInfo)
	}
	if snapshot.CPUInfo.BaseFrequencyHz != 2_000_000_000 || snapshot.CPUInfo.MaxFrequencyHz != 3_800_000_000 ||
		snapshot.CPUInfo.CurrentFrequencyHz != 3_000_000_000 || snapshot.CPUInfo.Governor != "performance" {
		t.Fatalf("CPU frequency metadata = %+v", snapshot.CPUInfo)
	}
	if snapshot.CPUInfo.Virtualization != "VMX" || !snapshot.CPUInfo.IsVirtualMachine ||
		snapshot.CPUInfo.Threads != 9 || snapshot.CPUInfo.ProcessCount != 1 ||
		snapshot.CPUInfo.RunQueue != 2 || snapshot.CPUInfo.Blocked != 1 {
		t.Fatalf("CPU feature and workload readings = %+v", snapshot.CPUInfo)
	}
	if snapshot.CPUInfo.Pressure == nil || snapshot.CPUInfo.Pressure.SomeAvg10 != 1.25 ||
		len(snapshot.CPUInfo.Caches) != 1 || len(snapshot.CPUInfo.IdleStates) != 1 {
		t.Fatalf("CPU PSI/cache/idle-state data = %+v", snapshot.CPUInfo)
	}
	m := snapshot.Memory
	if m == nil || m.CacheBytes != 1_179_648 || m.AnonBytes != 2_097_152 ||
		m.HugePageBytes != 4_194_304 || m.HugePageFree != 0 ||
		m.Pressure == nil || !m.Pressure.HasFull || m.Activity.OOMKills != 0 || !m.Activity.HasCounters ||
		!m.HasZram || m.ZramOriginal != 4096 || m.ZramCompressed != 2048 || m.ZramMemory != 3072 {
		t.Fatalf("extended memory readings = %+v", m)
	}
	if len(snapshot.Devices) != 1 || snapshot.Devices[0].Name != "nvme0n1" ||
		snapshot.Devices[0].Model != "Example NVMe" || len(snapshot.Devices[0].Partitions) != 1 ||
		!snapshot.Devices[0].Counters.HasCounters || snapshot.Devices[0].Counters.SectorsRead != 200 {
		t.Fatalf("block-device inventory = %+v", snapshot.Devices)
	}
	if len(snapshot.ThermalZones) != 1 || len(snapshot.ThermalZones[0].Trips) != 1 ||
		len(snapshot.Cooling) != 1 || snapshot.Throttle == nil ||
		!snapshot.Throttle.HasPackageCount || !snapshot.Throttle.HasPackageTime {
		t.Fatalf("thermal and cooling metadata = zones %+v cooling %+v throttle %+v",
			snapshot.ThermalZones, snapshot.Cooling, snapshot.Throttle)
	}
}

func TestCPUUsageBreakdown(t *testing.T) {
	previous := CPUStat{Name: "cpu", User: 100, Nice: 10, System: 50, Idle: 800, IOWait: 20, IRQ: 5, SoftIRQ: 10, Steal: 5}
	current := CPUStat{Name: "cpu", User: 120, Nice: 10, System: 60, Idle: 860, IOWait: 25, IRQ: 6, SoftIRQ: 12, Steal: 7}
	got, ok := CPUUsageBreakdown(previous, current)
	if !ok || math.Abs(got["User"]-20) > 0.001 || math.Abs(got["Idle"]-60) > 0.001 {
		t.Fatalf("CPU mode percentages = %v (ok=%t)", got, ok)
	}
	if _, ok := CPUUsageBreakdown(current, previous); ok {
		t.Fatal("counter reset must not produce CPU mode percentages")
	}
}
