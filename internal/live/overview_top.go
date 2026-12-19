package live

import (
	"fmt"
	"strings"

	"github.com/hw-offload/vyview/internal/collect"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
)

// overviewTop moves the health cards above the clusters and adds the port strip.
// A stale sample gets no strip: its link states are no longer current.
func overviewTop(o *demo.Overview, snap ring.Snapshot, live bool) {
	o.Health, o.Clusters = demo.LiftVitals(o.Clusters, "CPU", "Temperature", "Fans", "Power")
	if live {
		o.Ports = portTiles(snap)
	}
}

// fansVital shows the first fan's speed; a fitted fan that stands still is a warning.
func fansVital(fans []system.FanSensor) (demo.Vital, bool) {
	if len(fans) == 0 {
		return demo.Vital{}, false
	}
	// Sensor names carry their chip, which adds nothing on a card titled Fans.
	channel := func(f system.FanSensor) string {
		parts := strings.Split(f.Name, " · ")
		return parts[len(parts)-1]
	}
	v := demo.Vital{ID: demo.CardFans, Title: "Fans", Icon: "icon-system", Path: "/system", Status: "ok", Value: fmt.Sprintf("%d\u00a0rpm", fans[0].RPM)}
	detail := []string{channel(fans[0])}
	for i, f := range fans {
		if f.RPM == 0 {
			v.Status = "warning"
		}
		if i > 0 {
			detail = append(detail, fmt.Sprintf("%s %d\u00a0rpm", channel(f), f.RPM))
		}
	}
	v.Detail = strings.Join(detail, " · ")
	return v, true
}

// portTiles lists the physical Ethernet ports with the interfaces stacked on them.
func portTiles(snap ring.Snapshot) []demo.PhysicalPort {
	ifaces := snap.Interfaces.Interfaces
	parents := make(map[string]string, len(ifaces))
	for _, iface := range ifaces {
		parents[iface.Name] = iface.Parent
	}
	childrenOf := map[string][]string{}
	for _, iface := range ifaces {
		if iface.KernelInternal || iface.Parent == "" {
			continue
		}
		root := iface.Parent
		if up := parents[root]; up != "" {
			root = up
		}
		childrenOf[root] = append(childrenOf[root], iface.Name)
	}
	var out []demo.PhysicalPort
	for _, iface := range physicalPorts(ifaces) {
		if iface.Depth != 0 {
			continue
		}
		desc := iface.Description
		if desc == "" && iface.AltName != "" {
			desc = "altname " + iface.AltName
		}
		port := demo.PhysicalPort{
			Name: iface.Name, Speed: formatSpeedShort(iface.SpeedMbps), Status: iface.State, SL: iface.SL,
			Description: desc, Href: "/interfaces/" + iface.Name, Children: childrenOf[iface.Name],
		}
		if iface.HasStats {
			// Errors are faults. Drops are often frames the router has no use for, so they are
			// only listed, and not on a port without a link, where nothing can be sent.
			rates := snap.Rates[iface.Name]
			errors, drops := rates, ring.InterfaceRates{RxDropWin: rates.RxDropWin, TxDropWin: rates.TxDropWin}
			errors.RxDropWin, errors.TxDropWin = 0, 0
			port.Fault, _, _ = buildErrorNote(iface.Counters, errors)
			if iface.LinkUp {
				port.Drops, _, _ = buildErrorNote(collect.Counters{}, drops)
			}
		}
		if iface.LinkUp && strings.EqualFold(iface.Duplex, "half") {
			port.Fault = strings.TrimPrefix(port.Fault+" · half duplex", " · ")
		}
		out = append(out, port)
	}
	return out
}
