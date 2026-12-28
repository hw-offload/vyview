package services

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"strconv"
	"strings"

	"github.com/hw-offload/vyview/internal/clients"
	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/containers"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

// DHCPPool represents one configured DHCPv4 subnet and its live lease occupancy.
type DHCPPool struct {
	Network        string
	Subnet         string
	ActiveLeases   int
	Capacity       int
	UtilizationPct float64
	Status         string // "Healthy", "Warning", "Critical"
}

// ContainerStatus summarizes a Podman container (from podman.sock or VyOS config).
type ContainerStatus struct {
	Name    string
	Image   string
	State   string // "running", "exited", "configured"
	Status  string
	Network string
	Source  string // "podman.sock" or "config.boot"
}

// VRRPGroup represents a VyOS high-availability VRRP group with live VIP ownership.
type VRRPGroup struct {
	Name      string
	VRID      string
	Interface string
	Priority  string
	// AdvertiseInterval is the configured heartbeat interval in seconds; 0 means the default 1 s.
	AdvertiseInterval int
	HelloSource       netip.Addr
	Version           int // VRRP version for IPv4 heartbeats; IPv6 always uses 3
	Addresses         []VRRPAddress
	Peers             []netip.Addr
	Disabled          bool
	State             string // "MASTER", "BACKUP", "Down"
}

type VRRPAddress struct {
	CIDR             string
	IP               netip.Addr
	Interface        string
	InterfacePresent bool
	Bound            bool
}

// IPsecPeer represents a VyOS IPsec site-to-site peer (all secrets omitted).
type IPsecPeer struct {
	Name         string
	LocalAddress string
	AuthMode     string
	BindIface    string
	State        string // "Up", "Down", "Configured"
	Description  string
}

// CollectDHCPPools combines VyOS `service dhcp-server` subnet pool ranges with active
// leases from Kea CSV or ISC dhcpd lease files.
func CollectDHCPPools(root fs.FS, cfgRoot *vyosconfig.Node, nowUnix int64) []DHCPPool {
	type poolSpec struct {
		network string
		prefix  netip.Prefix
		cap     int
		active  int
	}
	var specs []*poolSpec

	if cfgRoot != nil {
		if svc := findCfgChild(cfgRoot, "service"); svc != nil {
			if dhcp := findCfgChild(svc, "dhcp-server"); dhcp != nil {
				for _, sn := range dhcp.Children {
					if !strings.HasPrefix(sn.Name, "shared-network-name ") {
						continue
					}
					netName := strings.TrimPrefix(sn.Name, "shared-network-name ")
					for _, sub := range sn.Children {
						if !strings.HasPrefix(sub.Name, "subnet ") {
							continue
						}
						cidrStr := strings.TrimPrefix(sub.Name, "subnet ")
						pfx, err := netip.ParsePrefix(cidrStr)
						if err != nil {
							continue
						}
						poolCap := 0
						for _, rc := range sub.Children {
							if !strings.HasPrefix(rc.Name, "range ") {
								continue
							}
							var startStr, stopStr string
							for _, leaf := range rc.Children {
								switch leaf.Name {
								case "start":
									startStr = leaf.Value
								case "stop":
									stopStr = leaf.Value
								}
							}
							poolCap += ipv4RangeCount(startStr, stopStr)
						}
						if poolCap == 0 && pfx.Addr().Is4() && pfx.Bits() >= 16 && pfx.Bits() <= 30 {
							poolCap = (1 << (32 - pfx.Bits())) - 2
						}
						specs = append(specs, &poolSpec{
							network: netName,
							prefix:  pfx,
							cap:     poolCap,
						})
					}
				}
			}
		}
	}

	// Count unique active lease IPs per subnet (populated by collectActiveLeaseIPs below).
	// nosemgrep: trailofbits.go.iterate-over-empty-map.iterate-over-empty-map
	activeIPs := make(map[netip.Addr]struct{})
	if root != nil {
		paths := []string{
			"run/kea/dhcp4-leases.csv",
			"var/lib/kea/dhcp4-leases.csv",
			"config/dhcpd.leases",
			"var/lib/dhcp/dhcpd.leases",
		}
		// VyOS writes Kea's memfile to /config/dhcp; replay it after the older paths.
		paths = append(paths, clients.KeaLeaseFiles(root, 4)...)
		for _, path := range paths {
			f, err := root.Open(path)
			if err != nil {
				continue
			}
			collectActiveLeaseIPs(f, path, nowUnix, activeIPs)
			_ = f.Close()
		}
	}

	for ip := range activeIPs {
		for _, sp := range specs {
			if sp.prefix.Contains(ip) {
				sp.active++
				break
			}
		}
	}

	out := make([]DHCPPool, 0, len(specs))
	for _, sp := range specs {
		pct := 0.0
		if sp.cap > 0 {
			pct = 100.0 * float64(sp.active) / float64(sp.cap)
		}
		st := "Healthy"
		if pct >= 95 {
			st = "Critical"
		} else if pct >= 80 {
			st = "Warning"
		}
		out = append(out, DHCPPool{
			Network:        sp.network,
			Subnet:         sp.prefix.String(),
			ActiveLeases:   sp.active,
			Capacity:       sp.cap,
			UtilizationPct: pct,
			Status:         st,
		})
	}
	return out
}

func ipv4RangeCount(startStr, stopStr string) int {
	a, err1 := netip.ParseAddr(startStr)
	b, err2 := netip.ParseAddr(stopStr)
	if err1 != nil || err2 != nil || !a.Is4() || !b.Is4() {
		return 0
	}
	a4, b4 := a.As4(), b.As4()
	au := binary.BigEndian.Uint32(a4[:])
	bu := binary.BigEndian.Uint32(b4[:])
	if bu < au {
		return 0
	}
	return int(bu-au) + 1
}

func collectActiveLeaseIPs(r io.Reader, path string, nowUnix int64, dst map[netip.Addr]struct{}) {
	br := bufio.NewReader(r)
	peek, _ := br.Peek(64)
	first := strings.TrimSpace(string(peek))
	if strings.HasPrefix(first, "address,hwaddr,") || strings.HasSuffix(path, ".csv") {
		cr := csv.NewReader(br)
		cr.FieldsPerRecord = -1
		header, err := cr.Read()
		if err != nil {
			return
		}
		idxAddr, idxExp, idxState := -1, -1, -1
		for i, col := range header {
			switch strings.TrimSpace(col) {
			case "address":
				idxAddr = i
			case "expire":
				idxExp = i
			case "state":
				idxState = i
			}
		}
		if idxAddr < 0 {
			return
		}
		for {
			rec, err := cr.Read()
			if err != nil {
				break
			}
			if idxAddr >= len(rec) {
				continue
			}
			addr, err := netip.ParseAddr(strings.TrimSpace(rec[idxAddr]))
			if err != nil {
				continue
			}
			// Kea memfile CSV is append-only: later rows for the same IP supersede
			// earlier grants, so released/expired rows (state != 0 or expire <= now)
			// must remove any earlier active grant.
			active := true
			if idxState >= 0 && idxState < len(rec) && rec[idxState] != "" && rec[idxState] != "0" {
				active = false
			}
			if active && idxExp >= 0 && idxExp < len(rec) && rec[idxExp] != "" {
				if exp, err := strconv.ParseInt(rec[idxExp], 10, 64); err == nil && (exp <= 0 || exp < nowUnix) {
					active = false
				}
			}
			if active {
				dst[addr] = struct{}{}
			} else {
				delete(dst, addr)
			}
		}
		return
	}
	sc := bufio.NewScanner(br)
	var curIP string
	active := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "lease ") && strings.HasSuffix(line, "{"):
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				curIP = fields[1]
				active = true
			}
		case curIP != "" && strings.HasPrefix(line, "binding state "):
			active = strings.Contains(line, "active")
		case curIP != "" && line == "}":
			if addr, err := netip.ParseAddr(curIP); err == nil {
				if active {
					dst[addr] = struct{}{}
				} else {
					delete(dst, addr)
				}
			}
			curIP = ""
		}
	}
}

// ContainerFetcher returns the read-only Podman snapshot collected by vyview-probe.
type ContainerFetcher func(ctx context.Context) (containers.Snapshot, error)

// CollectContainers summarizes live Podman containers from vyview-probe and falls
// back to VyOS `container` stanzas in config.boot. The web process never opens
// the Podman socket itself.
func CollectContainers(ctx context.Context, fetch ContainerFetcher, cfgRoot *vyosconfig.Node) []ContainerStatus {
	if fetch != nil {
		if snap, err := fetch(ctx); err == nil {
			return FromSnapshot(snap)
		}
	}
	return extractConfiguredContainers(cfgRoot)
}

// FromSnapshot converts a probe snapshot into Services-page container rows.
func FromSnapshot(snap containers.Snapshot) []ContainerStatus {
	out := make([]ContainerStatus, 0, len(snap.Containers))
	for _, c := range snap.Containers {
		var nets []string
		for _, a := range c.Networks {
			nets = append(nets, a.Network)
		}
		if c.HostNetwork {
			nets = append(nets, "host")
		}
		netStr := strings.Join(nets, ", ")
		if netStr == "" {
			netStr = "none"
		}
		status := c.Status
		if status == "" {
			status = c.State
		}
		out = append(out, ContainerStatus{
			Name:    c.Name,
			Image:   c.Image,
			State:   c.State,
			Status:  status,
			Network: netStr,
			Source:  "podman.sock",
		})
	}
	return out
}

func extractConfiguredContainers(cfgRoot *vyosconfig.Node) []ContainerStatus {
	if cfgRoot == nil {
		return nil
	}
	cont := findCfgChild(cfgRoot, "container")
	if cont == nil {
		return nil
	}
	var out []ContainerStatus
	for _, ch := range cont.Children {
		if !strings.HasPrefix(ch.Name, "name ") {
			continue
		}
		cs := ContainerStatus{
			Name:    strings.TrimPrefix(ch.Name, "name "),
			State:   "configured",
			Status:  "Configured (podman.sock not readable)",
			Network: "host",
			Source:  "config.boot",
		}
		var nets []string
		for _, sub := range ch.Children {
			switch {
			case sub.Name == "image":
				cs.Image = sub.Value
			case sub.Name == "network" && sub.Value != "":
				nets = append(nets, sub.Value)
			case strings.HasPrefix(sub.Name, "network "):
				nets = append(nets, strings.TrimPrefix(sub.Name, "network "))
			case sub.Name == "allow-host-networks":
				nets = append(nets, "host")
			}
		}
		if len(nets) > 0 {
			cs.Network = strings.Join(nets, ", ")
		}
		out = append(out, cs)
	}
	return out
}

// CollectVRRP extracts configured VyOS VRRP groups and detects live ACTIVE vs BACKUP
// state by checking whether each group's virtual IP is currently present on the interface.
func CollectVRRP(cfgRoot *vyosconfig.Node, ifaces []collect.Interface) []VRRPGroup {
	if cfgRoot == nil {
		return nil
	}
	ha := findCfgChild(cfgRoot, "high-availability")
	if ha == nil {
		return nil
	}
	vrrp := findCfgChild(ha, "vrrp")
	if vrrp == nil {
		return nil
	}

	ifaceByName := make(map[string]collect.Interface, len(ifaces))
	for _, it := range ifaces {
		ifaceByName[it.Name] = it
	}

	version := 2 // Keepalived's default
	if global := findCfgChild(vrrp, "global-parameters"); global != nil {
		if v := findCfgChild(global, "version"); v != nil && v.Value == "3" {
			version = 3
		}
	}

	var out []VRRPGroup
	for _, grp := range vrrp.Children {
		if !strings.HasPrefix(grp.Name, "group ") {
			continue
		}
		vg := VRRPGroup{
			Name:    strings.TrimPrefix(grp.Name, "group "),
			State:   "BACKUP",
			Version: version,
		}
		for _, sub := range grp.Children {
			switch sub.Name {
			case "interface":
				vg.Interface = sub.Value
			case "vrid":
				vg.VRID = sub.Value
			case "priority":
				vg.Priority = sub.Value
			case "advertise-interval":
				vg.AdvertiseInterval, _ = strconv.Atoi(sub.Value)
			case "hello-source-address":
				vg.HelloSource, _ = netip.ParseAddr(sub.Value)
			case "peer-address":
				if peer, err := netip.ParseAddr(sub.Value); err == nil {
					vg.Peers = append(vg.Peers, peer)
				}
			case "disable":
				vg.Disabled = true
			}
		}
		if iface, ok := ifaceByName[vg.Interface]; ok {
			if !iface.LinkUp {
				vg.State = "Down"
			}
		}
		for _, sub := range grp.Children {
			raw := sub.Value
			switch {
			case sub.Name == "address":
			case sub.Block && strings.HasPrefix(sub.Name, "address "):
				raw = strings.Trim(strings.TrimPrefix(sub.Name, "address "), `"'`)
			default:
				continue
			}
			vip := VRRPAddress{CIDR: raw, IP: addressHost(raw), Interface: vg.Interface}
			if !vip.IP.IsValid() {
				continue
			}
			if bind := findCfgChild(sub, "interface"); bind != nil && bind.Value != "" {
				vip.Interface = bind.Value
			}
			if iface, ok := ifaceByName[vip.Interface]; ok {
				vip.InterfacePresent = true
				for _, a := range iface.Addresses {
					if addressHost(a.CIDR) == vip.IP {
						vip.Bound = true
						if vg.State != "Down" {
							vg.State = "ACTIVE"
						}
						break
					}
				}
			}
			vg.Addresses = append(vg.Addresses, vip)
		}
		out = append(out, vg)
	}
	return out
}

func addressHost(s string) netip.Addr {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Addr()
	}
	addr, _ := netip.ParseAddr(s)
	return addr
}

// CollectIPsec extracts configured VyOS IPsec site-to-site peers (omitting all secrets)
// and correlates them with live VTI/XFRM tunnel interface link states.
func CollectIPsec(cfgRoot *vyosconfig.Node, ifaces []collect.Interface) []IPsecPeer {
	if cfgRoot == nil {
		return nil
	}
	vpn := findCfgChild(cfgRoot, "vpn")
	if vpn == nil {
		return nil
	}
	ipsec := findCfgChild(vpn, "ipsec")
	if ipsec == nil {
		return nil
	}
	s2s := findCfgChild(ipsec, "site-to-site")
	if s2s == nil {
		return nil
	}

	ifaceByName := make(map[string]collect.Interface, len(ifaces))
	for _, it := range ifaces {
		ifaceByName[it.Name] = it
	}

	var out []IPsecPeer
	for _, p := range s2s.Children {
		if !strings.HasPrefix(p.Name, "peer ") {
			continue
		}
		peer := IPsecPeer{
			Name:  strings.TrimPrefix(p.Name, "peer "),
			State: "Configured",
		}
		for _, sub := range p.Children {
			switch sub.Name {
			case "local-address":
				peer.LocalAddress = sub.Value
			case "description":
				peer.Description = sub.Value
			case "authentication":
				if m := findCfgChild(sub, "mode"); m != nil {
					peer.AuthMode = m.Value
				}
			case "vti":
				if b := findCfgChild(sub, "bind"); b != nil {
					peer.BindIface = b.Value
				}
			}
		}
		if peer.BindIface != "" {
			if iface, ok := ifaceByName[peer.BindIface]; ok {
				if iface.LinkUp {
					peer.State = "Up"
				} else {
					peer.State = "Down"
				}
			}
		}
		out = append(out, peer)
	}

	// Also surface live XFRM/VTI interfaces even if configured outside site-to-site.
	seenBind := make(map[string]bool, len(out))
	for _, p := range out {
		if p.BindIface != "" {
			seenBind[p.BindIface] = true
		}
	}
	for _, it := range ifaces {
		if it.Kind == "IPsec" && !seenBind[it.Name] {
			st := "Down"
			if it.LinkUp {
				st = "Up"
			}
			out = append(out, IPsecPeer{
				Name:        it.Name,
				BindIface:   it.Name,
				State:       st,
				Description: fmt.Sprintf("Kernel IPsec tunnel (%s, MTU %d)", it.Kind, it.MTU),
			})
		}
	}
	return out
}

func findCfgChild(n *vyosconfig.Node, name string) *vyosconfig.Node {
	if n == nil {
		return nil
	}
	for _, ch := range n.Children {
		if ch.Name == name {
			return ch
		}
	}
	return nil
}
