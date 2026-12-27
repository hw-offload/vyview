package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestParseFDOInfoAcceptsBothKeySpellings(t *testing.T) {
	dashed := []byte(`{"info":{"driver-version":"fdo-1.4","genl-version":1,"ucode-family":1,"ucode-major":2,"ucode-minor":3,"ucode-patch":4,"num-flows":12,"max-flows":4096,"revoke-state":1,"fallback":{"hw-error":3}}}`)
	underscored := []byte(`{"info":{"driver_version":"fdo-1.4","genl_version":1,"ucode_family":1,"ucode_major":2,"ucode_minor":3,"ucode_patch":4,"num_flows":12,"max_flows":4096,"revoke_state":1,"fallback":{"hw_error":3}}}`)
	for name, raw := range map[string][]byte{"dashed": dashed, "underscored": underscored} {
		info := ParseASK2InfoJSON(raw)
		if info == nil || info.GenlVersion != 1 || info.UcodeVersion != "1.2.3.4" || info.NumFlows != 12 ||
			info.RevokeState == nil || *info.RevokeState != 1 || info.Fallbacks.HWError != 3 {
			t.Fatalf("%s: %+v", name, info)
		}
	}
	if tot, free, flow, ok := ParseASK2MURAMJSON([]byte(`{"muram":{"total_bytes":393216,"free_bytes":1000,"flow_table_bytes":2000}}`)); !ok || tot != 393216 || free != 1000 || flow != 2000 {
		t.Fatalf("underscored MURAM not parsed: %d %d %d %v", tot, free, flow, ok)
	}
}

func TestParseFDOPortStatsAndSAs(t *testing.T) {
	ports, err := ParseFDOPortStatsJSON([]byte(`[{"port-stats":{"ifindex":3,"ifname":"eth3","hw-rx-packets":900,"hw-rx-bytes":90000,"cpu-rx-packets":100,"cpu-rx-bytes":10000}},{"ifindex":2,"ifname":"eth1","hw_tx_packets":5}]`))
	if err != nil || len(ports) != 2 || ports[0].Ifname != "eth1" || ports[0].HWTxPackets != 5 || ports[1].HWRxPackets != 900 || ports[1].CPURxBytes != 10000 {
		t.Fatalf("port stats: %+v %v", ports, err)
	}
	if ports, err := ParseFDOPortStatsJSON([]byte("  \n")); err != nil || len(ports) != 0 {
		t.Fatalf("an empty dump is no ports, not an error: %+v %v", ports, err)
	}
	sas, err := ParseFDOSAsJSON([]byte(`[{"sa":{"hw-sa-id":7,"spi":4096,"family":2,"dst":"c0000201","reqid":1,"dir":1,"packets":10,"bytes":1500}},{"hw-sa-id":8,"family":10,"dst":"20010db8000000000000000000000001","dir":0,"bytes":10}]`))
	if err != nil || len(sas) != 2 || sas[0].Dst != "192.0.2.1" || sas[0].Dir != "out" || sas[0].Family != "IPv4" || sas[1].Dst != "2001:db8::1" || sas[1].Dir != "in" {
		t.Fatalf("SAs: %+v %v", sas, err)
	}
}

const fdoFlowsFixture = `[
 {"flow":{"id":1,"l3-proto":2048,"l4-proto":6,"src-ip":"c0a80105","dst-ip":"5db8d822","sport":51000,"dport":443,"iif":2,"oif":3,
  "packets":100,"bytes":150000,"offloaded":1,"port-id":13,"first-seen-ns":5000000000,"last-seen-ns":9000000000,
  "nat-flags":5,"nat-src-ip":"cb007101","nat-sport":40000}},
 {"id":2,"l3_proto":34525,"l4_proto":17,"src_ip":"20010db8000000000000000000000002","dst_ip":"20010db8000000000000000000000003","sport":53,"dport":5353,
  "iif":3,"oif":2,"packets":5,"bytes":500,"offloaded":0,"port_id":16},
 {"id":3,"l3-proto":2048,"l4-proto":6,"src-ip":"c0a80106","dst-ip":"5db8d823","sport":1,"dport":2,"iif":2,"oif":3,"bytes":9,"offloaded":1,"port-id":13}
]`

func TestParseFDOFlowsSummarizesAndRanks(t *testing.T) {
	sum, err := ParseFDOFlowsJSON([]byte(fdoFlowsFixture), map[uint32]string{2: "eth1", 3: "eth3"}, 10_000_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Total != 3 || sum.Offloaded != 2 || sum.IPv4 != 2 || sum.IPv6 != 1 || sum.NAT != 1 || sum.Bytes != 150509 || sum.ByProto["TCP"] != 2 || sum.ByProto["UDP"] != 1 {
		t.Fatalf("summary: %+v", sum)
	}
	if len(sum.ByPort) != 2 || sum.ByPort[0].PortID != 13 || sum.ByPort[0].Iface != "eth1" || sum.ByPort[0].Flows != 2 || sum.ByPort[1].PortID != 16 || sum.ByPort[1].Iface != "eth3" {
		t.Fatalf("per-port: %+v", sum.ByPort)
	}
	top := sum.Top[0]
	if top.ID != 1 || top.Src != "192.168.1.5:51000" || top.Dst != "93.184.216.34:443" || top.NAT != "src → 203.0.113.1:40000" ||
		top.In != "eth1" || top.Out != "eth3" || top.AgeSec != 5 || top.IdleSec != 1 || !top.Offloaded {
		t.Fatalf("top flow: %+v", top)
	}
	if v6 := sum.Top[1]; v6.Family != "IPv6" || v6.Src != "[2001:db8::2]:53" || v6.AgeSec != -1 || v6.Offloaded {
		t.Fatalf("IPv6 flow: %+v", v6)
	}
}

func TestParseFEPortAndKVLines(t *testing.T) {
	armed := ParseFEPort("port 0x10 pool 0x57000/8448 B mgmt 0x59100/21 B v4_table ffff\nport 0x0c pool 0x50000/4096 B\ngarbage\n")
	if len(armed) != 2 || armed[0].PortID != 0x10 || armed[0].PoolBytes != 8448 || armed[0].MgmtBytes != 21 || armed[1].PortID != 0x0c {
		t.Fatalf("fe_port: %+v", armed)
	}
	kv := ParseKVLines("port=0x10 profile=3 green=10 yellow=2 red=1 red_total=7\ninactive\n")
	if len(kv) != 1 || kv[0]["red_total"] != "7" || kv[0]["port"] != "0x10" {
		t.Fatalf("kv: %+v", kv)
	}
}

const dpaaEthtoolFixture = `NIC statistics:
     interrupts [CPU 0]: 10
     interrupts [CPU 1]: 20
     interrupts [TOTAL]: 30
     rx packets [CPU 0]: 5
     rx packets [CPU 1]: 7
     rx packets [TOTAL]: 12
     bpool [CPU 0]: 64
     bpool [CPU 1]: 32
     bpool [TOTAL]: 96
     rx dma error: 1
     qman cg_tdrop: 4
     congested (0/1): 0
     hw_offload_unavailable: 2
`

func TestParseEthtoolStatsDetailAndFQIDs(t *testing.T) {
	totals, perCPU, counters := ParseEthtoolStatsDetail(dpaaEthtoolFixture)
	if totals["interrupts"] != 30 || totals["bpool"] != 96 || !slices.Equal(perCPU["rx packets"], []uint64{5, 7}) ||
		counters["qman cg_tdrop"] != 4 || counters["hw_offload_unavailable"] != 2 || counters["rx dma error"] != 1 {
		t.Fatalf("ethtool detail: %v %v %v", totals, perCPU, counters)
	}
	fq := ParseFQIDs("Rx error: 257\nRx default: 258\nRx PCD: 4096 - 4223\nbogus\n")
	if len(fq) != 3 || fq[2].Type != "Rx PCD" || fq[2].First != 4096 || fq[2].Last != 4223 || fq[0].Last != 257 {
		t.Fatalf("fqids: %+v", fq)
	}
}

func TestParseOffloadIRQsKeepsOnlyDPAAAndCAAM(t *testing.T) {
	raw := `           CPU0       CPU1       CPU2       CPU3
 11:      12345      23456      34567      45678     GICv2  30 Level     arch_timer
 45:        100          0          0          0     GICv2 205 Level     QMan portal 0
 46:          0        200          0          0     GICv2 207 Level     QMan portal 1
 52:          1          0          0          0     GICv2 209 Level     BMan portal 0
 60:          3          0          0          0     GICv2 76 Level     fman
 61:          0          0          0          0     GICv2 77 Level     fman-err
 62:          0          0          0          0     GICv2 77 Level     qman-err
 70:          9          8          7          6     GICv2 103 Level     1710000.jr
 80:         50         50          0          0   IR-PCI-MSI 524288-edge      eth0-TxRx-0
IPI0:        10         20         30         40       Rescheduling interrupts
`
	irqs := ParseOffloadIRQs(raw)
	var names []string
	for _, irq := range irqs {
		names = append(names, irq.Name)
	}
	if want := []string{"QMan portal 0", "QMan portal 1", "BMan portal 0", "fman", "fman-err", "qman-err", "1710000.jr"}; !slices.Equal(names, want) {
		t.Fatalf("irq names: %v", names)
	}
	if irqs[1].Total != 200 || len(irqs[1].PerCPU) != 4 || irqs[6].Total != 30 {
		t.Fatalf("irq counts: %+v", irqs)
	}
}

func TestParseSoftnetCryptoAndFeatures(t *testing.T) {
	sn := ParseSoftnetStat("0000a000 00000001 00000002 00000000 00000000 00000000 00000000 00000000 00000000 00000003 00000004 00000000 00000000\n0000000f 00000000 00000000 00000000 00000000 00000000 00000000 00000000 00000000 00000000 00000000 00000000 00000002\n")
	if len(sn) != 2 || sn[0].Processed != 0xa000 || sn[0].Dropped != 1 || sn[0].TimeSqueeze != 2 || sn[0].ReceivedRPS != 3 || sn[0].FlowLimit != 4 || sn[1].CPU != 2 {
		t.Fatalf("softnet: %+v", sn)
	}
	algs := ParseCAAMAlgorithms("name         : gcm(aes)\ndriver       : gcm-aes-caam-qi\ntype         : aead\npriority     : 2000\n\nname         : sha256\ndriver       : sha256-generic\ntype         : shash\n\n")
	if len(algs) != 1 || algs[0].Driver != "gcm-aes-caam-qi" || algs[0].Priority != 2000 {
		t.Fatalf("crypto: %+v", algs)
	}
	feats := ParseEthtoolFeatures("Features for eth0:\nrx-checksumming: on\ntx-checksumming: on\n\ttx-checksum-ipv4: on\nhw-tc-offload: off [fixed]\nhighdma: on [fixed]\n")
	if len(feats) != 3 || !feats[0].On || feats[2].Name != "hw-tc-offload" || feats[2].On || !feats[2].Fixed {
		t.Fatalf("features: %+v", feats)
	}
}

func TestParseSoftnetStatSkipsInvalidCPUIndex(t *testing.T) {
	const counters = "00000010 00000000 00000001 00000000 00000000 00000000 00000000 00000000 00000000 00000000 00000000 00000000 "
	got := ParseSoftnetStat(counters + "00000002\n" + counters + "ffffffffffffffff\n" + counters + "bad-index\n" + "00000008 00000000 00000000\n")
	want := []SoftnetCPU{{CPU: 2, Processed: 16, TimeSqueeze: 1}, {CPU: 3, Processed: 8}}
	if !slices.Equal(got, want) {
		t.Fatalf("softnet = %+v, want %+v", got, want)
	}
}

func TestOffloadCollectorReadsOnlyAllowlistedSources(t *testing.T) {
	root := t.TempDir()
	sys, proc, debug := filepath.Join(root, "sys"), filepath.Join(root, "proc"), filepath.Join(root, "debug")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	net := filepath.Join(sys, "class", "net")
	for i, port := range []string{"eth1", "eth3"} {
		write(filepath.Join(net, port, "ifindex"), []string{"2\n", "3\n"}[i])
		write(filepath.Join(net, port, "fqids"), "Rx default: 258\n")
		write(filepath.Join(net, port, "bpids"), "12\n")
		drv := filepath.Join(sys, "bus", "platform", "drivers", "fsl_dpaa_mac")
		if err := os.MkdirAll(drv, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(net, port, "device"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(drv, filepath.Join(net, port, "device", "driver")); err != nil {
			t.Fatal(err)
		}
	}
	// Phandles and port numbers as in the compiled Mono Gateway device tree.
	fman := filepath.Join(sys, "firmware", "devicetree", "base", "soc", "fman@1a00000")
	for _, p := range []struct{ node, phandle, cell string }{
		{"port@8d000", "\x00\x00\x00\x30", "\x00\x00\x00\x0d"},
		{"port@ad000", "\x00\x00\x00\x31", "\x00\x00\x00\x2d"},
		{"port@90000", "\x00\x00\x00\x34", "\x00\x00\x00\x10"},
		{"port@91000", "\x00\x00\x00\x38", "\x00\x00\x00\x11"},
	} {
		write(filepath.Join(fman, p.node, "phandle"), p.phandle)
		write(filepath.Join(fman, p.node, "cell-index"), p.cell)
	}
	write(filepath.Join(fman, "ethernet@ea000", "fsl,fman-ports"), "\x00\x00\x00\x30\x00\x00\x00\x31")
	write(filepath.Join(fman, "ethernet@f0000", "fsl,fman-ports"), "\x00\x00") // cut short: names nothing
	for port, mac := range map[string]string{"eth1": "ethernet@ea000", "eth3": "ethernet@f0000"} {
		if err := os.Symlink(filepath.Join(fman, mac), filepath.Join(net, port, "device", "of_node")); err != nil {
			t.Fatal(err)
		}
	}
	params :=filepath.Join(sys, "module", "fdo", "parameters")
	write(filepath.Join(params, "max_flows"), "4096\n")
	write(filepath.Join(params, "nat44_offload"), "Y\n")
	write(filepath.Join(params, "punt_rate_stats"), "port=0x10 profile=1 green=1 yellow=0 red=0 red_total=0\n")
	write(filepath.Join(params, "fault_fe_add_tcp"), "1\n")
	write(filepath.Join(debug, "fman_pcd", "0", "fe_port"), "port 0x0d pool 0x1/512 B\nport 0x10 pool 0x2/512 B\n")
	ctl := filepath.Join(debug, "1700000.crypto", "ctl")
	write(filepath.Join(ctl, "rq_dequeued"), "42\n")
	write(filepath.Join(ctl, "ob_bytes_encrypted"), "1000\n")
	for _, key := range []string{"kek", "tkek", "tdsk"} {
		// Opening a FIFO with no writer blocks, so reading a key blob hangs the test.
		if err := syscall.Mkfifo(filepath.Join(ctl, key), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(proc, "interrupts"), "  CPU0 CPU1\n 45: 7 8 GICv2 205 Level QMan portal 0\n")
	write(filepath.Join(proc, "net", "softnet_stat"), "00000010 00000000 00000001\n")

	var mu sync.Mutex
	var calls []string
	env := offloadEnv{
		sys: sys, proc: proc, debug: debug,
		ynl: func(_ context.Context, family, op string) ([]byte, error) {
			mu.Lock()
			calls = append(calls, family+" "+op)
			mu.Unlock()
			if family == "fdo" {
				return nil, errors.New("unknown family")
			}
			switch op {
			case "get-info":
				return []byte(`{"info":{"driver-version":"ask2-0.9","num-flows":3,"max-flows":4096}}`), nil
			case "get-muram":
				return []byte(`{"muram":{"total-bytes":1000,"free-bytes":400,"flow-table-bytes":300}}`), nil
			case "get-port-stats":
				return []byte(`[{"ifindex":3,"ifname":"eth3","hw-rx-packets":90,"cpu-rx-packets":10}]`), nil
			case "dump-flows":
				return []byte(fdoFlowsFixture), nil
			case "dump-sas":
				return nil, nil
			}
			return nil, errors.New("unexpected op " + op)
		},
		ethtoolStats:    func(context.Context, string) ([]byte, error) { return []byte(dpaaEthtoolFixture), nil },
		ethtoolFeatures: func(context.Context, string) ([]byte, error) { return []byte("rx-checksumming: on\n"), nil },
		mono:            func() uint64 { return 10_000_000_000 },
	}
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	env.now = func() time.Time { return now }
	c := &offloadCollector{env: env}

	done := make(chan OffloadSnapshot, 1)
	go func() { done <- c.Snapshot(context.Background()) }()
	var snap OffloadSnapshot
	select {
	case snap = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("collection blocked: a CAAM key blob was opened")
	}

	if snap.Family != "ask" || snap.Engine == nil || snap.Engine.MURAMFree != 400 || len(snap.PortStats) != 1 ||
		snap.Flows == nil || snap.Flows.Total != 3 || snap.Flows.Top[0].In != "eth1" {
		t.Fatalf("engine/flows: %+v", snap)
	}
	for _, p := range snap.Params {
		if strings.HasPrefix(p.Name, "fault_") {
			t.Fatalf("fault injection parameter exported: %+v", p)
		}
	}
	if len(snap.Params) != 2 || len(snap.PuntStats) != 1 || !snap.ArmedKnown || len(snap.ArmedPorts) != 2 ||
		snap.ArmedPorts[0].PortID != 0x0d || snap.ArmedPorts[0].Iface != "eth1" || snap.ArmedPorts[1].PortID != 0x10 || snap.ArmedPorts[1].Iface != "" {
		t.Fatalf("params/armed: %+v %+v %+v", snap.Params, snap.PuntStats, snap.ArmedPorts)
	}
	if len(snap.DPAAPorts) != 2 || snap.DPAAPorts[0].BPID != "12" || snap.DPAAPorts[0].Totals["bpool"] != 96 || snap.DPAAPorts[0].Driver != "fsl_dpaa_mac" {
		t.Fatalf("dpaa ports: %+v", snap.DPAAPorts)
	}
	if snap.CAAM == nil || len(snap.CAAM.Controllers) != 1 || snap.CAAM.Controllers[0].Counters["rq_dequeued"] != 42 || len(snap.CAAM.Controllers[0].Counters) != 2 {
		t.Fatalf("caam: %+v", snap.CAAM)
	}
	if len(snap.IRQs) != 1 || snap.IRQs[0].Total != 15 || len(snap.Softnet) != 1 || len(snap.NICs) != 2 {
		t.Fatalf("irq/softnet/nics: %+v %+v %+v", snap.IRQs, snap.Softnet, snap.NICs)
	}

	mu.Lock()
	first := slices.Clone(calls)
	mu.Unlock()
	for _, call := range first {
		op := strings.Fields(call)[1]
		if !slices.Contains([]string{"get-info", "get-muram", "get-port-stats", "dump-flows", "dump-sas"}, op) {
			t.Fatalf("non-read ynl operation issued: %s", call)
		}
	}

	// Within the minimum interval the cached snapshot is served without new queries;
	// afterwards the remembered family is asked first and the dumps wait for their own interval.
	c.Snapshot(context.Background())
	now = now.Add(3 * time.Second)
	c.Snapshot(context.Background())
	mu.Lock()
	second := slices.Clone(calls[len(first):])
	mu.Unlock()
	if want := []string{"ask get-info", "ask get-muram", "ask get-port-stats"}; !slices.Equal(second, want) {
		t.Fatalf("refresh queries = %v, want %v", second, want)
	}
}
