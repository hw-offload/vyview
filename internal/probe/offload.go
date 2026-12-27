package probe

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	vyexec "github.com/hw-offload/vyview/internal/exec"
	"golang.org/x/sys/unix"
)

// OffloadSnapshot is everything vyview-probe can read, without writing, about
// FMan DPAA1 Offload (FDO, formerly ASK2) and the hardware around it: the FDO
// engine, its MURAM, ports and flows, the DPAA QMan/BMan/FMan driver counters,
// CAAM, the WireGuard fast path, softnet backlog and NIC offload features.
// Each part is omitted when its source is absent on this router.
type OffloadSnapshot struct {
	CollectedAt time.Time           `json:"collected_at"`
	Family      string              `json:"family,omitempty"` // ynl family that answered: "fdo", or "ask" before the rename
	Engine      *ASK2Info           `json:"engine,omitempty"`
	Params      []FDOParam          `json:"params,omitempty"`
	ArmedKnown  bool                `json:"armed_known,omitempty"` // fman_pcd fe_port debugfs node was readable
	ArmedPorts  []FDOArmedPort      `json:"armed_ports,omitempty"`
	PortStats   []FDOPortStats      `json:"port_stats,omitempty"`
	Flows       *FDOFlowSummary     `json:"flows,omitempty"`
	FlowsAt     time.Time           `json:"flows_at,omitzero"`
	SAs         []FDOSA             `json:"sas,omitempty"`
	SAsTotal    int                 `json:"sas_total,omitempty"`
	PuntStats   []map[string]string `json:"punt_stats,omitempty"`
	ClassStats  []map[string]string `json:"class_stats,omitempty"`
	DPAAPorts   []DPAAPortDetail    `json:"dpaa_ports,omitempty"`
	IRQs        []IRQLine           `json:"irqs,omitempty"`
	CAAM        *CAAMDetail         `json:"caam,omitempty"`
	WGFP        *WGFPStats          `json:"wgfp,omitempty"`
	Softnet     []SoftnetCPU        `json:"softnet,omitempty"`
	NICs        []NICFeatures       `json:"nics,omitempty"`
	FlowsError  string              `json:"flows_error,omitempty"`
}

type FDOParam struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// FDOArmedPort is one RX port armed for FDO in fman_pcd's fe_port node.
type FDOArmedPort struct {
	PortID    int    `json:"port_id"`
	Iface     string `json:"iface,omitempty"` // from the device tree; empty when it names no interface
	PoolBytes uint64 `json:"pool_bytes,omitempty"`
	MgmtBytes uint64 `json:"mgmt_bytes,omitempty"`
}

// FDOPortStats splits one port's traffic into what FMan forwarded in hardware
// and what reached or left the CPU.
type FDOPortStats struct {
	Ifindex      uint32 `json:"ifindex"`
	Ifname       string `json:"ifname"`
	HWRxPackets  uint64 `json:"hw_rx_packets"`
	HWRxBytes    uint64 `json:"hw_rx_bytes"`
	HWTxPackets  uint64 `json:"hw_tx_packets"`
	HWTxBytes    uint64 `json:"hw_tx_bytes"`
	CPURxPackets uint64 `json:"cpu_rx_packets"`
	CPURxBytes   uint64 `json:"cpu_rx_bytes"`
	CPUTxPackets uint64 `json:"cpu_tx_packets"`
	CPUTxBytes   uint64 `json:"cpu_tx_bytes"`
}

type FDOFlowSummary struct {
	Total     int            `json:"total"`
	Offloaded int            `json:"offloaded"`
	IPv4      int            `json:"ipv4"`
	IPv6      int            `json:"ipv6"`
	NAT       int            `json:"nat"`
	Packets   uint64         `json:"packets"`
	Bytes     uint64         `json:"bytes"`
	ByProto   map[string]int `json:"by_proto,omitempty"`
	ByPort    []FDOPortFlows `json:"by_port,omitempty"`
	Top       []FDOFlow      `json:"top,omitempty"`
	Truncated bool           `json:"truncated,omitempty"` // the dump exceeded the output cap; only the engine's num-flows is exact
}

type FDOPortFlows struct {
	PortID int    `json:"port_id"`
	Iface  string `json:"iface,omitempty"` // most common ingress interface of the port's flows
	Flows  int    `json:"flows"`
	Bytes  uint64 `json:"bytes"`
}

type FDOFlow struct {
	ID        uint64 `json:"id"`
	Family    string `json:"family"`
	Proto     string `json:"proto"`
	Src       string `json:"src"`
	Dst       string `json:"dst"`
	NAT       string `json:"nat,omitempty"`
	In        string `json:"in,omitempty"`
	Out       string `json:"out,omitempty"`
	PortID    int    `json:"port_id"`
	Packets   uint64 `json:"packets"`
	Bytes     uint64 `json:"bytes"`
	Offloaded bool   `json:"offloaded"`
	AgeSec    int64  `json:"age_sec"`  // -1 when unknown
	IdleSec   int64  `json:"idle_sec"` // -1 when unknown
}

// FDOSA is an IPsec SA installed in hardware. FDO never exports key material.
type FDOSA struct {
	ID      uint32 `json:"id"`
	SPI     uint32 `json:"spi"`
	Family  string `json:"family"`
	Dst     string `json:"dst"`
	ReqID   uint32 `json:"reqid"`
	Dir     string `json:"dir"`
	Packets uint64 `json:"packets"`
	Bytes   uint64 `json:"bytes"`
}

// DPAAPortDetail is the full dpaa_eth ethtool -S counter set of one port plus
// its frame queue and buffer pool IDs.
type DPAAPortDetail struct {
	Port     string              `json:"port"`
	Driver   string              `json:"driver,omitempty"`
	Totals   map[string]uint64   `json:"totals,omitempty"`  // "<stat> [TOTAL]"
	PerCPU   map[string][]uint64 `json:"per_cpu,omitempty"` // "<stat> [CPU n]"
	Counters map[string]uint64   `json:"counters,omitempty"`
	FQIDs    []FQRange           `json:"fqids,omitempty"`
	BPID     string              `json:"bpid,omitempty"`
}

type FQRange struct {
	Type  string `json:"type"`
	First uint32 `json:"first"`
	Last  uint32 `json:"last"`
}

type IRQLine struct {
	Name   string   `json:"name"`
	PerCPU []uint64 `json:"per_cpu"`
	Total  uint64   `json:"total"`
}

type CAAMDetail struct {
	Algorithms  []CAAMAlgorithm  `json:"algorithms,omitempty"`
	Controllers []CAAMController `json:"controllers,omitempty"`
}

type CAAMAlgorithm struct {
	Name     string `json:"name"`
	Driver   string `json:"driver"`
	Type     string `json:"type"`
	Priority int    `json:"priority"`
}

type CAAMController struct {
	Name     string            `json:"name"`
	Counters map[string]uint64 `json:"counters"`
}

type SoftnetCPU struct {
	CPU         int    `json:"cpu"`
	Processed   uint64 `json:"processed"`
	Dropped     uint64 `json:"dropped"`
	TimeSqueeze uint64 `json:"time_squeeze"`
	ReceivedRPS uint64 `json:"received_rps"`
	FlowLimit   uint64 `json:"flow_limit"`
}

type NICFeatures struct {
	Iface    string       `json:"iface"`
	Driver   string       `json:"driver,omitempty"`
	Features []NICFeature `json:"features"`
}

type NICFeature struct {
	Name  string `json:"name"`
	On    bool   `json:"on"`
	Fixed bool   `json:"fixed,omitempty"`
}

// FDOParamNames are the fdo.ko module parameters shown read-only. The fault_*
// injection knobs and the write-only probes (fq_probe, cgr_probe) are excluded.
var FDOParamNames = []string{
	"max_flows", "offload_delay_ms", "offload_min_packets", "offload_min_bytes", "offload_flood_rate",
	"nat44_offload", "nat66_offload", "vlan_offload", "vlan_push_only", "qinq_offload", "dscp_pcp_offload",
	"bridge_offload", "pppoe_offload", "bridge_pppoe_session", "ipv6_hw_frag", "align_adaptive", "align_ports",
	"g4_udp_class", "irb_mixed_profile", "egress_fqs", "egress_fq_min_mtu", "egress_fq_ics",
	"tcp_ctl_punt", "ttl_punt", "punt_rate_enable", "punt_rate_cir", "punt_rate_pir", "punt_rate_cbs", "punt_rate_pbs",
	"sec_rate", "sec_rate_cir", "sec_rate_pir", "sec_rate_cbs", "sec_rate_pbs",
	"ipsec", "ipsec_ports", "ipsec_steer", "ipsec_steer_errors",
}

// caamCounterFiles are the only CAAM debugfs files read. The same directory
// holds the kek, tkek and tdsk key blobs, which are never opened.
var caamCounterFiles = []string{
	"rq_dequeued", "ob_rq_encrypted", "ib_rq_decrypted", "ob_bytes_encrypted", "ob_bytes_protected",
	"ib_bytes_decrypted", "ib_bytes_validated", "qi_congested", "fault_addr", "fault_detail", "fault_status",
}

// nicOffloadFeatures are the ethtool -k features that describe hardware offload.
var nicOffloadFeatures = map[string]bool{
	"rx-checksumming": true, "tx-checksumming": true, "scatter-gather": true,
	"tcp-segmentation-offload": true, "generic-segmentation-offload": true, "generic-receive-offload": true,
	"large-receive-offload": true, "rx-vlan-offload": true, "tx-vlan-offload": true, "rx-vlan-filter": true,
	"ntuple-filters": true, "receive-hashing": true, "hw-tc-offload": true, "rx-gro-hw": true,
	"rx-gro-list": true, "rx-udp-gro-forwarding": true, "tx-udp-segmentation": true,
	"esp-hw-offload": true, "esp-tx-csum-hw-offload": true, "tls-hw-tx-offload": true, "tls-hw-rx-offload": true,
	"tls-hw-record": true, "macsec-hw-offload": true, "l2-fwd-offload": true, "rx-all": true, "rx-fcs": true,
	"hsr-fwd-offload": true, "hsr-tag-ins-offload": true, "hsr-tag-rm-offload": true, "hsr-dup-offload": true,
}

type ynlFunc func(ctx context.Context, family, op string) ([]byte, error)

type offloadEnv struct {
	sys, proc, debug string
	ynl              ynlFunc
	ethtoolStats     func(ctx context.Context, iface string) ([]byte, error)
	ethtoolFeatures  func(ctx context.Context, iface string) ([]byte, error)
	mono             func() uint64 // CLOCK_MONOTONIC ns, the clock of FDO flow timestamps
	now              func() time.Time
}

func defaultOffloadEnv() offloadEnv {
	return offloadEnv{
		sys: "/sys", proc: "/proc", debug: "/sys/kernel/debug",
		ynl:             vyexec.RunYnl,
		ethtoolStats:    vyexec.RunEthtoolStats,
		ethtoolFeatures: vyexec.RunEthtoolFeatures,
		mono: func() uint64 {
			var ts unix.Timespec
			if unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts) != nil {
				return 0
			}
			return uint64(ts.Nano()) //nolint:gosec // G115: monotonic clock is non-negative
		},
		now: time.Now,
	}
}

const (
	offloadMinInterval   = 2 * time.Second  // FDO refreshes its silicon counters about every 2.3 s
	offloadDumpInterval  = 15 * time.Second // flow and SA dumps start a Python ynl child; keep them rare
	offloadCollectBudget = 10 * time.Second
	offloadTopFlows      = 20
	offloadMaxSAs        = 64
	sysfsReadLimit       = 4096
)

// offloadCollector serializes collection so concurrent dashboard requests never
// stack ynl children against the probe's memory limit.
type offloadCollector struct {
	env     offloadEnv
	family  atomic.Value // string
	mu      sync.Mutex
	last    OffloadSnapshot
	lastAt  time.Time
	flows   *FDOFlowSummary
	flowErr string
	sas     []FDOSA
	sasN    int
	dumpsAt time.Time
}

var sharedYnlFamily atomic.Value // the family CollectDataplane last saw answer

// queryFDO tries the cached family first and then the other name, so images
// from before and after the ASK2 to FDO rename both work.
func queryFDO(ctx context.Context, run ynlFunc, cached *atomic.Value, op string) ([]byte, string, error) {
	first, _ := cached.Load().(string)
	if first == "" {
		first = "fdo"
	}
	second := "ask"
	if first == "ask" {
		second = "fdo"
	}
	raw, err := run(ctx, first, op)
	if err == nil || errors.Is(err, vyexec.ErrOutputTruncated) {
		return raw, first, err
	}
	raw, err2 := run(ctx, second, op)
	if err2 == nil || errors.Is(err2, vyexec.ErrOutputTruncated) {
		cached.Store(second)
		return raw, second, err2
	}
	return nil, "", err
}

func (c *offloadCollector) Snapshot(ctx context.Context) OffloadSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.env.now()
	if !c.lastAt.IsZero() && now.Sub(c.lastAt) < offloadMinInterval {
		return c.last
	}
	snap := c.collect(ctx, now)
	c.last, c.lastAt = snap, now
	return snap
}

func (c *offloadCollector) collect(ctx context.Context, now time.Time) OffloadSnapshot {
	env := c.env
	// One bound for every source, independent of the caller, keeps the
	// snapshot shared by later requests complete and inside the client's deadline.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), offloadCollectBudget)
	defer cancel()
	snap := OffloadSnapshot{CollectedAt: now.UTC()}
	names := ifindexNames(env.sys)
	var wg sync.WaitGroup

	wg.Go(func() {
		raw, family, err := queryFDO(ctx, env.ynl, &c.family, "get-info")
		if err != nil {
			return
		}
		info := ParseASK2InfoJSON(raw)
		if info == nil {
			return
		}
		snap.Family = family
		if raw, err := env.ynl(ctx, family, "get-muram"); err == nil {
			if tot, free, flowB, ok := ParseASK2MURAMJSON(raw); ok {
				info.MURAMTotal, info.MURAMFree, info.MURAMFlowBytes = tot, free, flowB
			}
		}
		snap.Engine = info
		if raw, err := env.ynl(ctx, family, "get-port-stats"); err == nil {
			snap.PortStats, _ = ParseFDOPortStatsJSON(raw)
		}
		if c.dumpsAt.IsZero() || now.Sub(c.dumpsAt) >= offloadDumpInterval {
			c.dumpsAt = now
			c.flows, c.flowErr = nil, ""
			raw, err := env.ynl(ctx, family, "dump-flows")
			switch {
			case errors.Is(err, vyexec.ErrOutputTruncated):
				c.flows = &FDOFlowSummary{Total: int(min(info.NumFlows, uint64(1<<31-1))), Truncated: true} //nolint:gosec // G115: clamped
			case err != nil:
				c.flowErr = "flow dump failed"
			default:
				if flows, err := ParseFDOFlowsJSON(raw, names, env.mono()); err == nil {
					c.flows = &flows
				} else {
					c.flowErr = "flow dump unreadable"
				}
			}
			c.sas, c.sasN = nil, 0
			if raw, err := env.ynl(ctx, family, "dump-sas"); err == nil {
				if sas, err := ParseFDOSAsJSON(raw); err == nil {
					c.sasN = len(sas)
					c.sas = sas[:min(len(sas), offloadMaxSAs)]
				}
			}
		}
		snap.Flows, snap.FlowsError, snap.FlowsAt = c.flows, c.flowErr, c.dumpsAt.UTC()
		snap.SAs, snap.SAsTotal = c.sas, c.sasN
	})

	wg.Go(func() {
		snap.Params = readFDOParams(env.sys)
		paramDir := fdoParamDir(env.sys)
		if paramDir != "" {
			if raw, ok := readSmall(filepath.Join(paramDir, "punt_rate_stats")); ok {
				snap.PuntStats = ParseKVLines(raw)
			}
			if raw, ok := readSmall(filepath.Join(paramDir, "g4_stats")); ok {
				snap.ClassStats = ParseKVLines(raw)
			}
		}
		if raw, err := readLimited(filepath.Join(env.debug, "fman_pcd", "0", "fe_port"), 64<<10); err == nil {
			snap.ArmedKnown = true
			snap.ArmedPorts = ParseFEPort(raw)
			if len(snap.ArmedPorts) > 0 {
				ifaces := fmanRXPorts(env.sys)
				for i := range snap.ArmedPorts {
					snap.ArmedPorts[i].Iface = ifaces[snap.ArmedPorts[i].PortID]
				}
			}
		}
	})

	wg.Go(func() {
		for _, port := range discoverDPAAPortsIn(env.sys) {
			d := DPAAPortDetail{Port: port, Driver: netDriver(env.sys, port)}
			if raw, err := env.ethtoolStats(ctx, port); err == nil {
				d.Totals, d.PerCPU, d.Counters = ParseEthtoolStatsDetail(string(raw))
			}
			if raw, ok := readSmall(filepath.Join(env.sys, "class", "net", port, "fqids")); ok {
				d.FQIDs = ParseFQIDs(raw)
			}
			if raw, ok := readSmall(filepath.Join(env.sys, "class", "net", port, "bpids")); ok {
				d.BPID = strings.TrimSpace(raw)
			}
			snap.DPAAPorts = append(snap.DPAAPorts, d)
		}
	})

	wg.Go(func() {
		if raw, err := readLimited(filepath.Join(env.proc, "interrupts"), 1<<20); err == nil {
			snap.IRQs = ParseOffloadIRQs(raw)
		}
		if raw, err := readLimited(filepath.Join(env.proc, "net", "softnet_stat"), 64<<10); err == nil {
			snap.Softnet = ParseSoftnetStat(raw)
		}
		caam := &CAAMDetail{Controllers: readCAAMControllers(env.debug)}
		if raw, err := readLimited(filepath.Join(env.proc, "crypto"), 1<<20); err == nil {
			caam.Algorithms = ParseCAAMAlgorithms(raw)
		}
		if len(caam.Algorithms) > 0 || len(caam.Controllers) > 0 {
			snap.CAAM = caam
		}
		if raw, ok := readSmall(filepath.Join(env.debug, "dpaa_wgfp", "stats")); ok {
			snap.WGFP = ParseWGFPStats(raw)
		}
	})

	wg.Go(func() {
		for _, iface := range physicalInterfaces(env.sys) {
			raw, err := env.ethtoolFeatures(ctx, iface)
			if err != nil {
				continue
			}
			if feats := ParseEthtoolFeatures(string(raw)); len(feats) > 0 {
				snap.NICs = append(snap.NICs, NICFeatures{Iface: iface, Driver: netDriver(env.sys, iface), Features: feats})
			}
		}
	})

	wg.Wait()
	return snap
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func readLimited(path string, limit int64) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: fixed sysfs/procfs/debugfs paths built from allowlists
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, limit))
	return string(raw), err
}

func readSmall(path string) (string, bool) {
	raw, err := readLimited(path, sysfsReadLimit)
	return raw, err == nil
}

func fdoParamDir(sys string) string {
	for _, mod := range []string{"fdo", "ask"} {
		dir := filepath.Join(sys, "module", mod, "parameters")
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return dir
		}
	}
	return ""
}

func readFDOParams(sys string) []FDOParam {
	dir := fdoParamDir(sys)
	if dir == "" {
		return nil
	}
	var out []FDOParam
	for _, name := range FDOParamNames {
		raw, ok := readSmall(filepath.Join(dir, name))
		if !ok {
			continue
		}
		val := strings.TrimSpace(raw)
		if len(val) > 256 {
			val = val[:256]
		}
		out = append(out, FDOParam{Name: name, Value: val})
	}
	return out
}

func ifindexNames(sys string) map[uint32]string {
	names := map[uint32]string{}
	entries, err := os.ReadDir(filepath.Join(sys, "class", "net"))
	if err != nil {
		return names
	}
	for _, e := range entries {
		raw, ok := readSmall(filepath.Join(sys, "class", "net", e.Name(), "ifindex"))
		if !ok {
			continue
		}
		if idx, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32); err == nil {
			names[uint32(idx)] = e.Name()
		}
	}
	return names
}

func netDriver(sys, iface string) string {
	link, err := os.Readlink(filepath.Join(sys, "class", "net", iface, "device", "driver"))
	if err != nil {
		return ""
	}
	return filepath.Base(link)
}

func discoverDPAAPortsIn(sys string) []string {
	entries, err := os.ReadDir(filepath.Join(sys, "class", "net"))
	if err != nil {
		return nil
	}
	var ports []string
	for _, e := range entries {
		drv := netDriver(sys, e.Name())
		if strings.Contains(drv, "dpaa") || strings.Contains(drv, "fman") {
			ports = append(ports, e.Name())
		}
	}
	slices.Sort(ports)
	return ports
}

// fmanRXPorts maps FMan RX port IDs to interface names from the device tree the
// kernel bound them with: an interface's device is its MAC node, the first
// fsl,fman-ports phandle of that node is its RX port (drivers/net/ethernet/
// freescale/fman/mac.c), and the port's cell-index is its ID (fman_port.c).
func fmanRXPorts(sys string) map[int]string {
	ifaces := map[int]string{}
	for _, iface := range discoverDPAAPortsIn(sys) {
		mac, err := filepath.EvalSymlinks(filepath.Join(sys, "class", "net", iface, "device", "of_node"))
		if err != nil {
			continue
		}
		rx, ok := readCell(filepath.Join(mac, "fsl,fman-ports"))
		if !ok {
			continue
		}
		ports, _ := filepath.Glob(filepath.Join(filepath.Dir(mac), "port@*"))
		for _, port := range ports {
			if phandle, ok := readCell(filepath.Join(port, "phandle")); !ok || phandle != rx {
				continue
			}
			if id, ok := readCell(filepath.Join(port, "cell-index")); ok {
				ifaces[int(id)] = iface
			}
			break
		}
	}
	return ifaces
}

// readCell reads the first 32-bit big-endian cell of a device tree property.
func readCell(path string) (uint32, bool) {
	raw, ok := readSmall(path)
	if !ok || len(raw) < 4 {
		return 0, false
	}
	return binary.BigEndian.Uint32([]byte(raw[:4])), true
}

func physicalInterfaces(sys string) []string {
	entries, err := os.ReadDir(filepath.Join(sys, "class", "net"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if fileExists(filepath.Join(sys, "class", "net", e.Name(), "device")) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}

func readCAAMControllers(debug string) []CAAMController {
	entries, err := os.ReadDir(debug)
	if err != nil {
		return nil
	}
	var out []CAAMController
	for _, e := range entries {
		ctl := filepath.Join(debug, e.Name(), "ctl")
		if !fileExists(filepath.Join(ctl, "rq_dequeued")) {
			continue
		}
		c := CAAMController{Name: e.Name(), Counters: map[string]uint64{}}
		for _, name := range caamCounterFiles {
			raw, ok := readSmall(filepath.Join(ctl, name))
			if !ok {
				continue
			}
			if v, err := strconv.ParseUint(strings.TrimSpace(raw), 0, 64); err == nil {
				c.Counters[name] = v
			}
		}
		out = append(out, c)
	}
	return out
}

// ynl prints attribute names with dashes, or with underscores on some
// versions; normalize both to the dashed spec names before decoding.
func decodeYnl(raw []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return err
	}
	norm, err := json.Marshal(dashKeys(v))
	if err != nil {
		return err
	}
	return json.Unmarshal(norm, out)
}

func dashKeys(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[strings.ReplaceAll(k, "_", "-")] = dashKeys(val)
		}
		return out
	case []any:
		for i := range t {
			t[i] = dashKeys(t[i])
		}
		return t
	}
	return v
}

// decodeYnlList decodes a dump: a JSON list, a single object, or nothing, with
// each entry optionally wrapped as {"<wrapper>": {...}}.
func decodeYnlList[T any](raw []byte, wrapper string) ([]T, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var v any
	if err := decodeYnl(raw, &v); err != nil {
		return nil, err
	}
	items, ok := v.([]any)
	if !ok {
		items = []any{v}
	}
	out := make([]T, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			if inner, ok := m[wrapper].(map[string]any); ok {
				item = inner
			}
		}
		b, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		var t T
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func ParseFDOPortStatsJSON(raw []byte) ([]FDOPortStats, error) {
	type wire struct {
		Ifindex      uint32 `json:"ifindex"`
		Ifname       string `json:"ifname"`
		HWRxPackets  uint64 `json:"hw-rx-packets"`
		HWRxBytes    uint64 `json:"hw-rx-bytes"`
		HWTxPackets  uint64 `json:"hw-tx-packets"`
		HWTxBytes    uint64 `json:"hw-tx-bytes"`
		CPURxPackets uint64 `json:"cpu-rx-packets"`
		CPURxBytes   uint64 `json:"cpu-rx-bytes"`
		CPUTxPackets uint64 `json:"cpu-tx-packets"`
		CPUTxBytes   uint64 `json:"cpu-tx-bytes"`
	}
	items, err := decodeYnlList[wire](raw, "port-stats")
	if err != nil {
		return nil, err
	}
	out := make([]FDOPortStats, 0, len(items))
	for _, w := range items {
		if w.Ifname == "" && w.Ifindex == 0 {
			continue
		}
		out = append(out, FDOPortStats(w))
	}
	slices.SortFunc(out, func(a, b FDOPortStats) int { return strings.Compare(a.Ifname, b.Ifname) })
	return out, nil
}

var l4Names = map[int]string{1: "ICMP", 6: "TCP", 17: "UDP", 47: "GRE", 50: "ESP", 58: "ICMPv6", 132: "SCTP"}

func l4Name(proto int) string {
	if n, ok := l4Names[proto]; ok {
		return n
	}
	return "proto " + strconv.Itoa(proto)
}

// ynlIP renders a binary address attribute, which ynl prints as hex.
func ynlIP(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil || s == "" {
		return ""
	}
	b, err := hex.DecodeString(strings.TrimPrefix(s, "0x"))
	if err != nil {
		return s
	}
	if addr, ok := netip.AddrFromSlice(b); ok {
		return addr.Unmap().String()
	}
	return s
}

func endpoint(ip string, port int) string {
	if ip == "" {
		ip = "?"
	}
	if strings.Contains(ip, ":") {
		ip = "[" + ip + "]"
	}
	if port == 0 {
		return ip
	}
	return ip + ":" + strconv.Itoa(port)
}

// ParseFDOFlowsJSON summarizes a dump-flows reply. names resolves ifindexes;
// monoNow is CLOCK_MONOTONIC in ns, the clock of first-seen-ns and last-seen-ns.
func ParseFDOFlowsJSON(raw []byte, names map[uint32]string, monoNow uint64) (FDOFlowSummary, error) {
	type wire struct {
		ID          uint64          `json:"id"`
		L3Proto     int             `json:"l3-proto"`
		L4Proto     int             `json:"l4-proto"`
		SrcIP       json.RawMessage `json:"src-ip"`
		DstIP       json.RawMessage `json:"dst-ip"`
		Sport       int             `json:"sport"`
		Dport       int             `json:"dport"`
		IIf         uint32          `json:"iif"`
		OIf         uint32          `json:"oif"`
		Packets     uint64          `json:"packets"`
		Bytes       uint64          `json:"bytes"`
		LastSeenNS  uint64          `json:"last-seen-ns"`
		Offloaded   int             `json:"offloaded"`
		PortID      int             `json:"port-id"`
		FirstSeenNS uint64          `json:"first-seen-ns"`
		NATFlags    int             `json:"nat-flags"`
		NATSrcIP    json.RawMessage `json:"nat-src-ip"`
		NATDstIP    json.RawMessage `json:"nat-dst-ip"`
		NATSport    int             `json:"nat-sport"`
		NATDport    int             `json:"nat-dport"`
	}
	items, err := decodeYnlList[wire](raw, "flow")
	if err != nil {
		return FDOFlowSummary{}, err
	}
	sum := FDOFlowSummary{ByProto: map[string]int{}}
	type portAgg struct {
		flows int
		bytes uint64
		iifs  map[string]int
	}
	ports := map[int]*portAgg{}
	flows := make([]FDOFlow, 0, len(items))
	ago := func(ns uint64) int64 {
		if ns == 0 || monoNow == 0 || ns > monoNow {
			return -1
		}
		return int64((monoNow - ns) / uint64(time.Second)) //nolint:gosec // G115: bounded by monoNow
	}
	for _, w := range items {
		sum.Total++
		f := FDOFlow{
			ID: w.ID, Proto: l4Name(w.L4Proto), PortID: w.PortID, Packets: w.Packets, Bytes: w.Bytes,
			Offloaded: w.Offloaded != 0, In: names[w.IIf], Out: names[w.OIf],
			AgeSec: ago(w.FirstSeenNS), IdleSec: ago(w.LastSeenNS),
			Src: endpoint(ynlIP(w.SrcIP), w.Sport), Dst: endpoint(ynlIP(w.DstIP), w.Dport),
		}
		switch w.L3Proto {
		case 0x0800:
			f.Family = "IPv4"
			sum.IPv4++
		case 0x86dd:
			f.Family = "IPv6"
			sum.IPv6++
		default:
			f.Family = fmt.Sprintf("0x%04x", w.L3Proto)
		}
		if f.In == "" && w.IIf != 0 {
			f.In = "ifindex " + strconv.FormatUint(uint64(w.IIf), 10)
		}
		if f.Out == "" && w.OIf != 0 {
			f.Out = "ifindex " + strconv.FormatUint(uint64(w.OIf), 10)
		}
		if w.NATFlags != 0 {
			sum.NAT++
			var parts []string
			if w.NATFlags&(1|4) != 0 {
				parts = append(parts, "src → "+endpoint(ynlIP(w.NATSrcIP), w.NATSport))
			}
			if w.NATFlags&(2|8) != 0 {
				parts = append(parts, "dst → "+endpoint(ynlIP(w.NATDstIP), w.NATDport))
			}
			f.NAT = strings.Join(parts, ", ")
		}
		if f.Offloaded {
			sum.Offloaded++
		}
		sum.Packets += w.Packets
		sum.Bytes += w.Bytes
		sum.ByProto[f.Proto]++
		pa := ports[w.PortID]
		if pa == nil {
			pa = &portAgg{iifs: map[string]int{}}
			ports[w.PortID] = pa
		}
		pa.flows++
		pa.bytes += w.Bytes
		if f.In != "" {
			pa.iifs[f.In]++
		}
		flows = append(flows, f)
	}
	for id, pa := range ports {
		pf := FDOPortFlows{PortID: id, Flows: pa.flows, Bytes: pa.bytes}
		best := 0
		for name, n := range pa.iifs {
			if n > best || (n == best && name < pf.Iface) {
				pf.Iface, best = name, n
			}
		}
		sum.ByPort = append(sum.ByPort, pf)
	}
	slices.SortFunc(sum.ByPort, func(a, b FDOPortFlows) int { return cmp.Compare(a.PortID, b.PortID) })
	slices.SortFunc(flows, func(a, b FDOFlow) int {
		if c := cmp.Compare(b.Bytes, a.Bytes); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	sum.Top = flows[:min(len(flows), offloadTopFlows)]
	return sum, nil
}

func ParseFDOSAsJSON(raw []byte) ([]FDOSA, error) {
	type wire struct {
		HWSAID  uint32          `json:"hw-sa-id"`
		SPI     uint32          `json:"spi"`
		Family  int             `json:"family"`
		Dst     json.RawMessage `json:"dst"`
		ReqID   uint32          `json:"reqid"`
		Dir     int             `json:"dir"`
		Packets uint64          `json:"packets"`
		Bytes   uint64          `json:"bytes"`
	}
	items, err := decodeYnlList[wire](raw, "sa")
	if err != nil {
		return nil, err
	}
	out := make([]FDOSA, 0, len(items))
	for _, w := range items {
		sa := FDOSA{ID: w.HWSAID, SPI: w.SPI, Dst: ynlIP(w.Dst), ReqID: w.ReqID, Packets: w.Packets, Bytes: w.Bytes, Dir: "in"}
		if w.Dir == 1 {
			sa.Dir = "out"
		}
		switch w.Family {
		case unix.AF_INET:
			sa.Family = "IPv4"
		case unix.AF_INET6:
			sa.Family = "IPv6"
		default:
			sa.Family = strconv.Itoa(w.Family)
		}
		out = append(out, sa)
	}
	slices.SortFunc(out, func(a, b FDOSA) int { return cmp.Compare(b.Bytes, a.Bytes) })
	return out, nil
}

// ParseFEPort reads fman_pcd's fe_port node, one armed RX port per line:
// "port 0x10 pool 0x57000/8448 B mgmt 0x59100/21 B v4_table ...".
func ParseFEPort(raw string) []FDOArmedPort {
	var out []FDOArmedPort
	for line := range strings.Lines(raw) {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "port" {
			continue
		}
		id, err := strconv.ParseUint(f[1], 0, 8)
		if err != nil {
			continue
		}
		p := FDOArmedPort{PortID: int(id)}
		for i := 2; i+1 < len(f); i++ {
			_, size, ok := strings.Cut(f[i+1], "/")
			if !ok {
				continue
			}
			n, err := strconv.ParseUint(size, 10, 64)
			if err != nil {
				continue
			}
			switch f[i] {
			case "pool":
				p.PoolBytes = n
			case "mgmt":
				p.MgmtBytes = n
			}
		}
		out = append(out, p)
	}
	return out
}

// ParseKVLines parses lines of space-separated key=value tokens, as written by
// fdo's punt_rate_stats and g4_stats parameters.
func ParseKVLines(raw string) []map[string]string {
	var out []map[string]string
	for line := range strings.Lines(raw) {
		m := map[string]string{}
		for _, tok := range strings.Fields(line) {
			if k, v, ok := strings.Cut(tok, "="); ok && k != "" {
				m[k] = v
			}
		}
		if len(m) > 0 {
			out = append(out, m)
		}
	}
	return out
}

var perCPUStat = regexp.MustCompile(`^(.+?) \[CPU (\d+)\]$`)

// ParseEthtoolStatsDetail splits dpaa_eth ethtool -S output into per-statistic
// totals, per-CPU values and the remaining port-wide counters.
func ParseEthtoolStatsDetail(raw string) (totals map[string]uint64, perCPU map[string][]uint64, counters map[string]uint64) {
	totals, perCPU, counters = map[string]uint64{}, map[string][]uint64{}, map[string]uint64{}
	for line := range strings.Lines(raw) {
		k, vStr, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v, err := strconv.ParseUint(strings.TrimSpace(vStr), 10, 64)
		if err != nil {
			continue
		}
		if stat, ok := strings.CutSuffix(k, " [TOTAL]"); ok {
			totals[stat] = v
			continue
		}
		if m := perCPUStat.FindStringSubmatch(k); m != nil {
			cpu, _ := strconv.Atoi(m[2])
			vals := perCPU[m[1]]
			for len(vals) <= cpu {
				vals = append(vals, 0)
			}
			vals[cpu] = v
			perCPU[m[1]] = vals
			continue
		}
		counters[k] = v
	}
	return totals, perCPU, counters
}

// ParseFQIDs reads dpaa_eth's fqids sysfs node: "<type>: N" or "<type>: A - B" lines.
func ParseFQIDs(raw string) []FQRange {
	var out []FQRange
	for line := range strings.Lines(raw) {
		typ, ids, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		a, b, isRange := strings.Cut(ids, "-")
		first, err := strconv.ParseUint(strings.TrimSpace(a), 10, 32)
		if err != nil {
			continue
		}
		last := first
		if isRange {
			if last, err = strconv.ParseUint(strings.TrimSpace(b), 10, 32); err != nil {
				continue
			}
		}
		out = append(out, FQRange{Type: strings.TrimSpace(typ), First: uint32(first), Last: uint32(last)})
	}
	return out
}

var offloadIRQName = regexp.MustCompile(`\s((?:QMan|BMan) portal \d+|fman(?:-err)?|qman-err|bman-err|[0-9a-f]+\.jr\d*|caam[\w.-]*)$`)

// ParseOffloadIRQs keeps the /proc/interrupts lines of the DPAA portals, the
// FMan/QMan/BMan error interrupts and CAAM job rings.
func ParseOffloadIRQs(raw string) []IRQLine {
	var cpus int
	var out []IRQLine
	for i, line := range slices.Collect(strings.Lines(raw)) {
		line = strings.TrimRight(line, "\n")
		if i == 0 {
			cpus = len(strings.Fields(line))
			continue
		}
		m := offloadIRQName.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		_, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		irq := IRQLine{Name: m[1]}
		for j := 0; j < cpus && j < len(fields); j++ {
			v, err := strconv.ParseUint(fields[j], 10, 64)
			if err != nil {
				break
			}
			irq.PerCPU = append(irq.PerCPU, v)
			irq.Total += v
		}
		if len(irq.PerCPU) > 0 {
			out = append(out, irq)
		}
	}
	return out
}

// ParseSoftnetStat reads /proc/net/softnet_stat: hex columns per CPU line.
func ParseSoftnetStat(raw string) []SoftnetCPU {
	var out []SoftnetCPU
	row := 0
	for line := range strings.Lines(raw) {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		col := func(i int) uint64 {
			if i >= len(f) {
				return 0
			}
			v, _ := strconv.ParseUint(f[i], 16, 64)
			return v
		}
		cpu := row
		row++
		if len(f) >= 13 {
			index, err := strconv.ParseInt(f[12], 16, strconv.IntSize)
			if err != nil || index < 0 {
				continue
			}
			cpu = int(index)
		}
		out = append(out, SoftnetCPU{CPU: cpu, Processed: col(0), Dropped: col(1), TimeSqueeze: col(2), ReceivedRPS: col(9), FlowLimit: col(10)})
	}
	return out
}

// ParseCAAMAlgorithms lists the /proc/crypto algorithms that CAAM drivers serve.
func ParseCAAMAlgorithms(raw string) []CAAMAlgorithm {
	var out []CAAMAlgorithm
	var cur CAAMAlgorithm
	flush := func() {
		if strings.Contains(strings.ToLower(cur.Driver), "caam") {
			out = append(out, cur)
		}
		cur = CAAMAlgorithm{}
	}
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			if strings.TrimSpace(sc.Text()) == "" {
				flush()
			}
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "name":
			cur.Name = v
		case "driver":
			cur.Driver = v
		case "type":
			cur.Type = v
		case "priority":
			cur.Priority, _ = strconv.Atoi(v)
		}
	}
	flush()
	return out
}

// ParseEthtoolFeatures reads ethtool -k output, keeping offload features only.
func ParseEthtoolFeatures(raw string) []NICFeature {
	var out []NICFeature
	for line := range strings.Lines(raw) {
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, " ") {
			continue // sub-features of a group such as tx-checksum-ipv4
		}
		name, val, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || !nicOffloadFeatures[name] {
			continue
		}
		val = strings.TrimSpace(val)
		out = append(out, NICFeature{Name: name, On: strings.HasPrefix(val, "on"), Fixed: strings.Contains(val, "[fixed]")})
	}
	return out
}
