package probe

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	vyexec "github.com/hw-offload/vyview/internal/exec"
)

type ASK2Fallbacks struct {
	AdmissionGate     uint64 `json:"admission_gate"`
	PolicyFenced      uint64 `json:"policy_fenced"`
	UnsupportedProto  uint64 `json:"unsupported_proto"`
	UnsupportedAction uint64 `json:"unsupported_action"`
	NeighUnresolved   uint64 `json:"neigh_unresolved"`
	PortUnengaged     uint64 `json:"port_unengaged"`
	MaxFlows          uint64 `json:"max_flows"`
	HWError           uint64 `json:"hw_error"`
}

type ASK2Info struct {
	DriverVersion   string        `json:"driver_version"`
	GenlVersion     uint32        `json:"genl_version,omitempty"`
	UcodeVersion    string        `json:"ucode_version"`
	Capabilities    uint64        `json:"capabilities"`
	NumFMan         int           `json:"num_fman"`
	NumFlows        uint64        `json:"num_flows"`
	MaxFlows        uint64        `json:"max_flows"`
	PolicyEpoch     uint64        `json:"policy_epoch"`
	UnresolvedFlows uint64        `json:"unresolved_flows"`
	RevokeState     *int          `json:"revoke_state,omitempty"` // enum fdo_revoke_state; absent on ASK2
	Fallbacks       ASK2Fallbacks `json:"fallbacks"`
	MURAMTotal      uint64        `json:"muram_total"`
	MURAMFree       uint64        `json:"muram_free"`
	MURAMFlowBytes  uint64        `json:"muram_flow_bytes"`
}

type DPAAPortStats struct {
	Port              string   `json:"port"`
	BPoolTotal        uint64   `json:"bpool_total"`
	BPoolPerCPU       []uint64 `json:"bpool_per_cpu,omitempty"`
	CongestionMS      uint64   `json:"congestion_ms"`
	EnteredCongestion uint64   `json:"entered_congestion"`
	Congested         bool     `json:"congested"`
	RxDMAErr          uint64   `json:"rx_dma_err"`
	RxPhysErr         uint64   `json:"rx_phys_err"`
	RxSizeErr         uint64   `json:"rx_size_err"`
	RxHdrErr          uint64   `json:"rx_hdr_err"`
}

type WGFPStats struct {
	XmitOK     uint64 `json:"xmit_ok"`
	XmitFail   uint64 `json:"xmit_fail"`
	PoolFailed uint64 `json:"pool_failed"`
	RxERN      uint64 `json:"rx_ern"`
	Threaded   bool   `json:"threaded"`
	TxBatch    uint64 `json:"tx_batch"`
}

type CAAMInfo struct {
	Available   bool `json:"available"`
	DriverCount int  `json:"driver_count"`
	QICount     int  `json:"qi_count"`
}

// DataplaneSnapshot holds capability-detected LS1046A ASK2 / FMan / BMan / WGFP / CAAM hardware telemetry.
type DataplaneSnapshot struct {
	ASK2  *ASK2Info       `json:"ask2,omitempty"`
	Ports []DPAAPortStats `json:"ports,omitempty"`
	WGFP  *WGFPStats      `json:"wgfp,omitempty"`
	CAAM  *CAAMInfo       `json:"caam,omitempty"`
}

// CollectDataplane runs strictly read-only hardware capability detection and telemetry queries.
// Every probe degrades gracefully on non-LS1046A / x86_64 hosts. Independent
// commands run concurrently so the total round-trip stays well under the client timeout.
func CollectDataplane(ctx context.Context) DataplaneSnapshot {
	var snap DataplaneSnapshot
	ports := discoverDPAAPorts()
	portStats := make([]*DPAAPortStats, len(ports))

	var wg sync.WaitGroup
	wg.Add(3 + len(ports))

	go func() {
		defer wg.Done()
		if rawInfo, family, err := queryFDO(ctx, vyexec.RunYnl, &sharedYnlFamily, "get-info"); err == nil {
			if info := ParseASK2InfoJSON(rawInfo); info != nil {
				if rawMuram, err := vyexec.RunYnl(ctx, family, "get-muram"); err == nil {
					if tot, free, flowB, ok := ParseASK2MURAMJSON(rawMuram); ok {
						info.MURAMTotal = tot
						info.MURAMFree = free
						info.MURAMFlowBytes = flowB
					}
				}
				snap.ASK2 = info
			}
		}
	}()

	for i, port := range ports {
		go func(idx int, p string) {
			defer wg.Done()
			if raw, err := vyexec.RunEthtoolStats(ctx, p); err == nil {
				if ps, ok := ParseEthtoolDPAAStats(p, string(raw)); ok {
					portStats[idx] = &ps
				}
			}
		}(i, port)
	}

	go func() {
		defer wg.Done()
		if raw, err := os.ReadFile("/sys/kernel/debug/dpaa_wgfp/stats"); err == nil {
			snap.WGFP = ParseWGFPStats(string(raw))
		}
	}()

	go func() {
		defer wg.Done()
		if raw, err := os.ReadFile("/proc/crypto"); err == nil {
			if ci := ParseProcCryptoCAAM(string(raw)); ci != nil && ci.Available {
				snap.CAAM = ci
			}
		}
	}()

	wg.Wait()
	for _, ps := range portStats {
		if ps != nil {
			snap.Ports = append(snap.Ports, *ps)
		}
	}
	return snap
}

func discoverDPAAPorts() []string { return discoverDPAAPortsIn("/sys") }

func ParseASK2InfoJSON(raw []byte) *ASK2Info {
	var doc struct {
		Info struct {
			DriverVersion   string `json:"driver-version"`
			GenlVersion     uint32 `json:"genl-version"`
			UcodeFamily     int    `json:"ucode-family"`
			UcodeMajor      int    `json:"ucode-major"`
			UcodeMinor      int    `json:"ucode-minor"`
			UcodePatch      int    `json:"ucode-patch"`
			Capabilities    uint64 `json:"capabilities"`
			NumFMan         int    `json:"num-fman"`
			NumFlows        uint64 `json:"num-flows"`
			MaxFlows        uint64 `json:"max-flows"`
			PolicyEpoch     uint64 `json:"policy-epoch"`
			UnresolvedFlows uint64 `json:"unresolved-flows"`
			RevokeState     *int   `json:"revoke-state"`
			Fallback        struct {
				AdmissionGate     uint64 `json:"admission-gate"`
				PolicyFenced      uint64 `json:"policy-fenced"`
				UnsupportedProto  uint64 `json:"unsupported-proto"`
				UnsupportedAction uint64 `json:"unsupported-action"`
				NeighUnresolved   uint64 `json:"neigh-unresolved"`
				PortUnengaged     uint64 `json:"port-unengaged"`
				MaxFlows          uint64 `json:"max-flows"`
				HWError           uint64 `json:"hw-error"`
			} `json:"fallback"`
		} `json:"info"`
	}
	if err := decodeYnl(raw, &doc); err != nil || doc.Info.DriverVersion == "" {
		return nil
	}
	in := doc.Info
	return &ASK2Info{
		DriverVersion:   in.DriverVersion,
		GenlVersion:     in.GenlVersion,
		UcodeVersion:    fmt.Sprintf("%d.%d.%d.%d", in.UcodeFamily, in.UcodeMajor, in.UcodeMinor, in.UcodePatch),
		Capabilities:    in.Capabilities,
		NumFMan:         in.NumFMan,
		NumFlows:        in.NumFlows,
		MaxFlows:        in.MaxFlows,
		PolicyEpoch:     in.PolicyEpoch,
		UnresolvedFlows: in.UnresolvedFlows,
		RevokeState:     in.RevokeState,
		Fallbacks: ASK2Fallbacks{
			AdmissionGate:     in.Fallback.AdmissionGate,
			PolicyFenced:      in.Fallback.PolicyFenced,
			UnsupportedProto:  in.Fallback.UnsupportedProto,
			UnsupportedAction: in.Fallback.UnsupportedAction,
			NeighUnresolved:   in.Fallback.NeighUnresolved,
			PortUnengaged:     in.Fallback.PortUnengaged,
			MaxFlows:          in.Fallback.MaxFlows,
			HWError:           in.Fallback.HWError,
		},
	}
}

func ParseASK2MURAMJSON(raw []byte) (total, free, flowBytes uint64, ok bool) {
	var doc struct {
		MURAM struct {
			TotalBytes     uint64 `json:"total-bytes"`
			FreeBytes      uint64 `json:"free-bytes"`
			FlowTableBytes uint64 `json:"flow-table-bytes"`
		} `json:"muram"`
	}
	if err := decodeYnl(raw, &doc); err != nil || doc.MURAM.TotalBytes == 0 {
		return 0, 0, 0, false
	}
	return doc.MURAM.TotalBytes, doc.MURAM.FreeBytes, doc.MURAM.FlowTableBytes, true
}

func ParseEthtoolDPAAStats(port, raw string) (DPAAPortStats, bool) {
	ps := DPAAPortStats{Port: port}
	var found bool
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		k, vStr, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v, err := strconv.ParseUint(strings.TrimSpace(vStr), 10, 64)
		if err != nil {
			continue
		}
		switch {
		case k == "bpool [TOTAL]":
			ps.BPoolTotal = v
			found = true
		case strings.HasPrefix(k, "bpool [CPU "):
			ps.BPoolPerCPU = append(ps.BPoolPerCPU, v)
			found = true
		case k == "congestion time (ms)":
			ps.CongestionMS = v
		case k == "entered congestion":
			ps.EnteredCongestion = v
		case k == "congested (0/1)":
			ps.Congested = v != 0
		case k == "rx dma error":
			ps.RxDMAErr = v
			found = true
		case k == "rx frame physical error":
			ps.RxPhysErr = v
		case k == "rx frame size error":
			ps.RxSizeErr = v
		case k == "rx header error":
			ps.RxHdrErr = v
		}
	}
	return ps, found
}

func ParseWGFPStats(raw string) *WGFPStats {
	ws := &WGFPStats{}
	var found bool
	for _, tok := range strings.Fields(raw) {
		k, vStr, ok := strings.Cut(tok, "=")
		if !ok {
			continue
		}
		v, err := strconv.ParseUint(vStr, 10, 64)
		if err != nil {
			continue
		}
		found = true
		switch k {
		case "xmit_ok":
			ws.XmitOK = v
		case "xmit_fail":
			ws.XmitFail = v
		case "pool_failed":
			ws.PoolFailed = v
		case "rx_ern":
			ws.RxERN = v
		case "threaded":
			ws.Threaded = v != 0
		case "tx_batch":
			ws.TxBatch = v
		}
	}
	if !found {
		return nil
	}
	return ws
}

func ParseProcCryptoCAAM(raw string) *CAAMInfo {
	ci := &CAAMInfo{}
	sc := bufio.NewScanner(strings.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "driver") {
			continue
		}
		_, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.ToLower(strings.TrimSpace(val))
		if strings.Contains(val, "caam") {
			ci.Available = true
			ci.DriverCount++
			if strings.Contains(val, "caam-qi") {
				ci.QICount++
			}
		}
	}
	return ci
}
