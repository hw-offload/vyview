package demo

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mihakralj/vyview/internal/containers"
	"github.com/mihakralj/vyview/internal/vyosconfig"
)

// ContainersPath is the route of the read-only Containers view.
const ContainersPath = "/containers"

// ContainerMap is a server-drawn router → network → container diagram.
type ContainerMap struct {
	Title, Caption, Description string
	Width, Height               int
	Headers                     []MapLabel
	Nodes                       []MapNode
	Edges                       []MapEdge
	Labels                      []MapLabel
}

// MapNode is one box on the container map. ID names a table record when it is a container.
type MapNode struct {
	ID, Title, Detail, Status string // Status: ok, warning, critical, unknown, or "" for structural nodes
	Kind                      string // router, network, container
	X, Y, W, H                int
	Mono                      bool
	Href                      string

	// Text and icon positions, precomputed because templates have no arithmetic.
	IconX, IconY, TitleX, TitleY, TextX, DetailY int
}

// MapEdge is one link drawn between two nodes.
type MapEdge struct {
	Path   string
	Dashed bool
}

// MapLabel is free text placed on the map.
type MapLabel struct {
	X, Y int
	Text string
	Mono bool
}

// ContainersPage builds the Containers view from a Podman snapshot, or from the
// saved `container` configuration when the probe cannot reach Podman (snap nil).
// It reports false when neither source knows of any container or network.
func ContainersPage(snap *containers.Snapshot, cfg *vyosconfig.Node, now time.Time) (Page, bool) {
	list, nets := containerInventory(snap, cfg)
	if len(list) == 0 && len(nets) == 0 {
		return Page{}, false
	}
	source, stats := "config.boot · Podman not answering", false
	if snap != nil {
		source, stats = "vyview-probe · podman.sock", snap.StatsAvailable
		if snap.Version != "" {
			source += " · Podman " + snap.Version
		}
	}
	columns := []string{"Image", "State", "Uptime", "Network", "Ports"}
	if stats {
		columns = []string{"Image", "State", "Uptime", "CPU", "Memory", "Network", "Ports"}
	}
	page := Page{
		Path:        ContainersPath,
		Title:       "Containers",
		Description: "Podman containers from the VyOS container configuration, with their networks and published ports · read-only",
		Source:      source,
		Sections:    []Section{{ID: "containers", Title: "Containers", Columns: columns}},
	}
	for _, c := range list {
		_, label := containerStatus(c, snap != nil)
		values := []string{c.Image, stateText(c, snap != nil, now), uptime(c, now)}
		if stats {
			cpu, mem := "—", "—"
			if c.Stats != nil {
				cpu = fmt.Sprintf("%.1f%%", c.Stats.CPUPercent)
				mem = bytesIEC(c.Stats.MemUsage)
			}
			values = append(values, cpu, mem)
		}
		values = append(values, networksText(c), portsText(c))
		page.Sections[0].Records = append(page.Sections[0].Records, Record{
			ID: "c-" + c.Name, Name: c.Name, Status: label,
			Detail:  containerDetail(c, label),
			Related: ContainerDetailPath(c.Name),
			Values:  values,
		})
	}
	page.Summaries = map[string][]KPI{"containers": containerKPIs(list, snap != nil, stats)}
	page.ContainerMap = layoutContainerMap(list, nets, snap != nil)
	return page, true
}

func containerStatus(c containers.Container, live bool) (status, label string) {
	if !live {
		return "unknown", "Configured"
	}
	switch c.State {
	case "running":
		switch c.Health {
		case "unhealthy":
			return "warning", "Unhealthy"
		case "starting":
			return "unknown", "Starting"
		}
		return "ok", "Running"
	case "paused":
		return "warning", "Paused"
	case "exited", "stopped":
		if c.ExitCode != 0 {
			return "critical", fmt.Sprintf("Exited (%d)", c.ExitCode)
		}
		return "unknown", "Stopped"
	}
	return "unknown", c.State
}

// stateText prefers Podman's own status text and derives it from the
// timestamps when Podman leaves it empty, as Podman 5.8 does.
func stateText(c containers.Container, live bool, now time.Time) string {
	switch {
	case !live:
		return "configured"
	case c.Status != "":
		return c.Status
	case c.State == "running" && !c.StartedAt.IsZero() && !now.Before(c.StartedAt):
		return "Up " + shortDuration(now.Sub(c.StartedAt))
	case (c.State == "exited" || c.State == "stopped") && !c.ExitedAt.IsZero() && !now.Before(c.ExitedAt):
		return fmt.Sprintf("Exited (%d) %s ago", c.ExitCode, shortDuration(now.Sub(c.ExitedAt)))
	}
	return c.State
}

func uptime(c containers.Container, now time.Time) string {
	if c.State != "running" || c.StartedAt.IsZero() || now.Before(c.StartedAt) {
		return "—"
	}
	return shortDuration(now.Sub(c.StartedAt))
}

func shortDuration(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + " d"
	case d >= time.Hour:
		return strconv.Itoa(int(d.Hours())) + " h"
	case d >= time.Minute:
		return strconv.Itoa(int(d.Minutes())) + " min"
	}
	return strconv.Itoa(int(d.Seconds())) + " s"
}

func bytesIEC(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.0f %ciB", float64(b)/float64(div), "KMGTP"[exp])
}

func networksText(c containers.Container) string {
	var parts []string
	for _, a := range c.Networks {
		p := a.Network
		if a.IPv4 != "" {
			p += " · " + a.IPv4
		}
		parts = append(parts, p)
	}
	if c.HostNetwork {
		parts = append(parts, "host")
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, ", ")
}

func portsText(c containers.Container) string {
	var parts []string
	for _, p := range c.Ports {
		s := strconv.Itoa(p.HostPort)
		if p.Range > 1 {
			s += "-" + strconv.Itoa(p.HostPort+p.Range-1)
		}
		s += "/" + p.Protocol
		if p.ContainerPort != p.HostPort {
			s += " → " + strconv.Itoa(p.ContainerPort)
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, ", ")
}

func containerDetail(c containers.Container, label string) string {
	where := networksText(c)
	if where == "—" {
		where = "no network"
	}
	d := fmt.Sprintf("%s: %s, image %s, on %s.", c.Name, label, c.Image, where)
	if c.Health == "unhealthy" && c.FailingCount > 0 {
		d += fmt.Sprintf(" Health check failed %d times in a row.", c.FailingCount)
	}
	if c.Restarts > 0 {
		d += fmt.Sprintf(" Restarted %d times.", c.Restarts)
	}
	return d + " Read-only view: vyview cannot start, stop or change containers."
}

// HasContainers reports whether ContainersPage has anything to show, without
// building the page. Navigation calls it on every render.
func HasContainers(snap *containers.Snapshot, cfg *vyosconfig.Node) bool {
	list, nets := containerInventory(snap, cfg)
	return len(list) > 0 || len(nets) > 0
}

// containerInventory returns live Podman state, or the saved configuration
// when the probe cannot reach Podman (snap nil), keeping only used networks.
func containerInventory(snap *containers.Snapshot, cfg *vyosconfig.Node) ([]containers.Container, []containers.Network) {
	var (
		list []containers.Container
		nets []containers.Network
	)
	if snap != nil {
		list, nets = snap.Containers, snap.Networks
	} else {
		list, nets = configuredContainers(cfg)
	}
	return list, usedNetworks(list, nets, cfg)
}

// usedNetworks drops Podman networks that no container uses and the saved
// configuration does not define, such as Podman's own default network.
func usedNetworks(list []containers.Container, nets []containers.Network, cfg *vyosconfig.Node) []containers.Network {
	keep := map[string]bool{}
	for _, c := range list {
		for _, a := range c.Networks {
			keep[a.Network] = true
		}
	}
	if root := childNode(cfg, "container"); root != nil {
		for _, n := range root.Children {
			if name, ok := strings.CutPrefix(n.Name, "network "); ok {
				keep[name] = true
			}
		}
	}
	out := make([]containers.Network, 0, len(nets))
	for _, n := range nets {
		if keep[n.Name] {
			out = append(out, n)
		}
	}
	return out
}

func containerKPIs(list []containers.Container, live, stats bool) []KPI {
	if len(list) == 0 {
		return nil
	}
	if !live {
		return []KPI{{Name: "Configured", Value: strconv.Itoa(len(list)), Detail: "Podman is not answering; runtime state unknown", Status: "unknown"}}
	}
	running, checked, unhealthy, failed := 0, 0, 0, 0
	var cpu float64
	var mem uint64
	var failedName, unhealthyName string
	for _, c := range list {
		if c.State == "running" {
			running++
		}
		if c.Health != "" {
			checked++
		}
		if c.Health == "unhealthy" {
			unhealthy++
			unhealthyName = c.Name
		}
		if (c.State == "exited" || c.State == "stopped") && c.ExitCode != 0 {
			failed++
			failedName = c.Name
		}
		if c.Stats != nil {
			cpu += c.Stats.CPUPercent
			mem += c.Stats.MemUsage
		}
	}
	kpis := []KPI{{Name: "Running", Value: fmt.Sprintf("%d / %d", running, len(list)), Detail: "containers running", Status: "ok"}}
	if running < len(list) {
		kpis[0].Status = "warning"
	}
	health := KPI{Name: "Health checks", Value: "Passing", Detail: fmt.Sprintf("%d of %d passing", checked, checked), Status: "ok"}
	switch {
	case checked == 0:
		health = KPI{Name: "Health checks", Value: "None defined", Detail: "no container defines a health check", Status: "unknown"}
	case unhealthy > 0:
		health.Value = fmt.Sprintf("%d failing", unhealthy)
		health.Detail = unhealthyName
		if unhealthy > 1 {
			health.Detail += fmt.Sprintf(" and %d more", unhealthy-1)
		}
		health.Status = "warning"
	}
	exited := KPI{Name: "Exited with error", Value: strconv.Itoa(failed), Detail: "no failed containers", Status: "ok"}
	if failed > 0 {
		exited.Detail, exited.Status = failedName, "critical"
		if failed > 1 {
			exited.Detail += fmt.Sprintf(" and %d more", failed-1)
		}
	}
	kpis = append(kpis, health, exited)
	if stats && running > 0 {
		kpis = append(kpis, KPI{Name: "CPU · memory", Value: fmt.Sprintf("%.1f%% · %s", cpu, bytesIEC(mem)), Detail: "all running containers", Status: "ok"})
	}
	return kpis
}

// configuredContainers reads `container name …` and `container network …` from the
// saved configuration. Only names, images and network wiring are read.
func configuredContainers(cfg *vyosconfig.Node) ([]containers.Container, []containers.Network) {
	root := childNode(cfg, "container")
	if root == nil {
		return nil, nil
	}
	var list []containers.Container
	var nets []containers.Network
	for _, n := range root.Children {
		switch {
		case strings.HasPrefix(n.Name, "name "):
			c := containers.Container{Name: strings.TrimPrefix(n.Name, "name "), State: "configured"}
			for _, sub := range n.Children {
				switch {
				case sub.Name == "image":
					c.Image = sub.Value
				case sub.Name == "allow-host-networks":
					c.HostNetwork = true
				case strings.HasPrefix(sub.Name, "network "):
					a := containers.Attachment{Network: strings.TrimPrefix(sub.Name, "network ")}
					if addr := childNode(sub, "address"); addr != nil {
						a.IPv4 = addr.Value
					}
					c.Networks = append(c.Networks, a)
				}
			}
			list = append(list, c)
		case strings.HasPrefix(n.Name, "network "):
			name := strings.TrimPrefix(n.Name, "network ")
			nw := containers.Network{Name: name, Driver: "bridge", Interface: "pod-" + name}
			for _, sub := range n.Children {
				switch {
				case sub.Name == "prefix" && sub.Value != "":
					nw.Subnets = append(nw.Subnets, containers.Subnet{Subnet: sub.Value})
				case strings.HasPrefix(sub.Name, "prefix "):
					nw.Subnets = append(nw.Subnets, containers.Subnet{Subnet: strings.TrimPrefix(sub.Name, "prefix ")})
				case sub.Name == "type":
					if mv := childNode(sub, "macvlan"); mv != nil {
						nw.Driver, nw.Interface = "macvlan", ""
						if parent := childNode(mv, "parent"); parent != nil {
							nw.Interface = parent.Value
						}
					}
				}
			}
			nets = append(nets, nw)
		}
	}
	slices.SortFunc(list, func(a, b containers.Container) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(nets, func(a, b containers.Network) int { return strings.Compare(a.Name, b.Name) })
	return list, nets
}

func childNode(n *vyosconfig.Node, name string) *vyosconfig.Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

const (
	mapRouterX, mapRouterW       = 10, 210
	mapNetworkX, mapNetworkW     = 320, 230
	mapContainerX, mapContainerW = 650, 240
	mapNodeH, mapNetworkH        = 56, 70
	mapRowGap, mapGroupGap       = 14, 28
	mapTop                       = 34
)

// layoutContainerMap places router interfaces, networks and containers in three
// fixed columns. Each network is vertically centred on its containers.
func layoutContainerMap(list []containers.Container, nets []containers.Network, live bool) *ContainerMap {
	m := &ContainerMap{Title: "Container map", Caption: "router → network → container",
		Description: "Router interfaces on the left, container networks in the middle and containers on the right. The records list below shows the same containers.",
		Width:       mapContainerX + mapContainerW + 10, Headers: []MapLabel{
			{X: mapRouterX, Y: 16, Text: "Router"}, {X: mapNetworkX, Y: 16, Text: "Container network"}, {X: mapContainerX, Y: 16, Text: "Container"},
		}}
	byNet := map[string][]int{}
	known := map[string]bool{}
	for _, n := range nets {
		known[n.Name] = true
	}
	var hostOnly, detached []int
	for i, c := range list {
		switch {
		case len(c.Networks) > 0:
			first := c.Networks[0].Network
			byNet[first] = append(byNet[first], i)
			if !known[first] {
				known[first] = true
				nets = append(nets, containers.Network{Name: first})
			}
		case c.HostNetwork:
			hostOnly = append(hostOnly, i)
		default:
			detached = append(detached, i)
		}
	}
	containerY := map[int]int{}
	networkY := map[string]int{}
	y := mapTop
	addContainers := func(idx []int, top int) {
		for k, i := range idx {
			c := list[i]
			status, label := containerStatus(c, live)
			detail := strings.ToLower(label)
			if ip := firstIPv4(c); ip != "" {
				detail += " · " + ip
			}
			if p := portsText(c); p != "—" {
				detail += " · " + p
			}
			cy := top + k*(mapNodeH+mapRowGap)
			containerY[i] = cy
			m.Nodes = append(m.Nodes, MapNode{ID: "c-" + c.Name, Kind: "container", Title: c.Name, Detail: detail, Status: status,
				X: mapContainerX, Y: cy, W: mapContainerW, H: mapNodeH})
		}
	}
	groupHeight := func(n int) int {
		return max(n*(mapNodeH+mapRowGap)-mapRowGap, mapNetworkH)
	}
	for _, n := range nets {
		idx := byNet[n.Name]
		gh := groupHeight(len(idx))
		ny := y + (gh-mapNetworkH)/2
		networkY[n.Name] = ny
		detail := n.Driver
		if len(n.Subnets) > 0 {
			detail = n.Subnets[0].Subnet + " · " + n.Driver
		}
		if detail == "" {
			detail = "not reported"
		}
		m.Nodes = append(m.Nodes, MapNode{ID: "n-" + n.Name, Kind: "network", Title: n.Name, Detail: detail, Mono: true,
			X: mapNetworkX, Y: ny, W: mapNetworkW, H: mapNetworkH})
		if n.Interface != "" {
			ry := ny + (mapNetworkH-mapNodeH)/2
			rdetail := n.Driver + " parent"
			if n.Driver == "bridge" || n.Driver == "" {
				rdetail = "bridge"
				if len(n.Subnets) > 0 && n.Subnets[0].Gateway != "" {
					rdetail += " · " + n.Subnets[0].Gateway
				}
			}
			m.Nodes = append(m.Nodes, MapNode{ID: "r-" + n.Interface, Kind: "router", Title: n.Interface, Detail: rdetail, Mono: true,
				X: mapRouterX, Y: ry, W: mapRouterW, H: mapNodeH})
			m.Edges = append(m.Edges, MapEdge{Path: fmt.Sprintf("M%d %d H%d", mapRouterX+mapRouterW, ny+mapNetworkH/2, mapNetworkX)})
		}
		addContainers(idx, y+(gh-groupHeight(len(idx)))/2)
		y += gh + mapGroupGap
	}
	// Containers attached to several networks get an extra link from each one.
	for i, c := range list {
		for _, a := range c.Networks {
			ny, ok := networkY[a.Network]
			cy, placed := containerY[i]
			if ok && placed {
				m.Edges = append(m.Edges, MapEdge{Path: curve(mapNetworkX+mapNetworkW, ny+mapNetworkH/2, mapContainerX, cy+mapNodeH/2)})
			}
		}
	}
	if len(hostOnly) > 0 {
		gh := groupHeight(len(hostOnly))
		ry := y + (gh-mapNodeH)/2
		m.Nodes = append(m.Nodes, MapNode{ID: "r-host", Kind: "router", Title: "host network", Detail: "shares the router's stack",
			X: mapRouterX, Y: ry, W: mapRouterW, H: mapNodeH})
		addContainers(hostOnly, y)
		for _, i := range hostOnly {
			cy := containerY[i] + mapNodeH/2
			m.Edges = append(m.Edges, MapEdge{Dashed: true, Path: curve(mapRouterX+mapRouterW, ry+mapNodeH/2, mapContainerX, cy)})
		}
		m.Labels = append(m.Labels, MapLabel{X: mapNetworkX + 10, Y: ry + mapNodeH/2 - 12, Text: "host network · no isolation", Mono: true})
		y += gh + mapGroupGap
	}
	if len(detached) > 0 {
		addContainers(detached, y)
		y += groupHeight(len(detached)) + mapGroupGap
	}
	m.Height = y - mapGroupGap + 10
	for i := range m.Nodes {
		n := &m.Nodes[i]
		n.TitleX, n.TitleY, n.TextX = n.X+12, n.Y+n.H/2-5, n.X+12
		n.IconX, n.IconY = n.X+10, n.TitleY-13
		if n.Status != "" {
			n.TitleX = n.X + 32
		}
		n.DetailY = n.Y + n.H/2 + 15
	}
	return m
}

func firstIPv4(c containers.Container) string {
	for _, a := range c.Networks {
		if a.IPv4 != "" {
			return a.IPv4
		}
	}
	return ""
}

func curve(x1, y1, x2, y2 int) string {
	if y1 == y2 {
		return fmt.Sprintf("M%d %d H%d", x1, y1, x2)
	}
	mid := (x1 + x2) / 2
	return fmt.Sprintf("M%d %d C%d %d %d %d %d %d", x1, y1, mid, y1, mid, y2, x2, y2)
}

// fixtureNow is the demo clock shared with the fixture journal.
var fixtureNow = time.Date(2026, 1, 15, 18, 0, 0, 0, time.UTC)

// fixtureContainers is the demo Podman snapshot. The warning scenario adds one
// failing health check and one container that exited with an error.
func fixtureContainers(scenario string) *containers.Snapshot {
	ago := func(d time.Duration) time.Time { return fixtureNow.Add(-d) }
	day := 24 * time.Hour
	running := func(name, image, network, ip string, started time.Duration, cpu float64, mem uint64, ports ...containers.Port) containers.Container {
		c := containers.Container{Name: name, Image: image, State: "running", Status: "Up " + shortDuration(started),
			StartedAt: ago(started), Ports: ports, Stats: &containers.Stats{CPUPercent: cpu, MemUsage: mem, MemLimit: 8 << 30, PIDs: 4 + uint64(mem>>24)}}
		if network == "host" {
			c.HostNetwork = true
		} else {
			c.Networks = []containers.Attachment{{Network: network, IPv4: ip}}
		}
		return c
	}
	snap := &containers.Snapshot{Version: "5.4.0", CollectedAt: fixtureNow, StatsAvailable: true,
		Containers: []containers.Container{
			running("adguard", "docker.io/adguard/adguardhome:v0.107.55", "services", "172.16.10.2", 2*day, 0.4, 61<<20,
				containers.Port{HostPort: 53, ContainerPort: 53, Protocol: "udp"}),
			running("homeassistant", "ghcr.io/home-assistant/home-assistant:2026.1", "iot", "192.168.50.20", 6*time.Hour, 1.9, 287<<20),
			running("node-exporter", "quay.io/prometheus/node-exporter:v1.9.1", "host", "", 9*day, 0.2, 18<<20),
			running("speedtest", "docker.io/openspeedtest/latest:2.0", "services", "172.16.10.4", 5*time.Hour, 0.1, 12<<20),
			running("unifi", "docker.io/jacobalberty/unifi:v9.0", "services", "172.16.10.3", 2*day, 0.6, 46<<20,
				containers.Port{HostPort: 8443, ContainerPort: 8443, Protocol: "tcp"}),
		},
		Networks: []containers.Network{
			{Name: "iot", Driver: "macvlan", Interface: "eth3", Subnets: []containers.Subnet{{Subnet: "192.168.50.0/24", Gateway: "192.168.50.1"}}},
			{Name: "services", Driver: "bridge", Interface: "pod-services", Subnets: []containers.Subnet{{Subnet: "172.16.10.0/24", Gateway: "172.16.10.1"}}},
		},
	}
	snap.Containers[0].Health, snap.Containers[0].Status = "healthy", "Up 2 d (healthy)"
	snap.Containers[1].Health, snap.Containers[1].Status = "healthy", "Up 6 h (healthy)"
	logAt := func(d time.Duration, stream, text string) containers.LogLine {
		return containers.LogLine{Time: ago(d), Stream: stream, Text: text}
	}
	for i := range snap.Containers {
		c := &snap.Containers[i]
		c.ID = fmt.Sprintf("%012x", 0x3f2a9c1b0000+i)
		c.Security = &containers.Security{Seccomp: "default"}
		c.LogsAvailable = true
	}
	snap.Containers[0].Mounts = []containers.Mount{{Type: "volume", Name: "adguard-work", Destination: "/opt/adguardhome/work"}, {Type: "volume", Name: "adguard-conf", Destination: "/opt/adguardhome/conf"}}
	snap.Containers[0].Logs = []containers.LogLine{logAt(2*day, "stdout", "AdGuard Home is available at http://172.16.10.2:3000"), logAt(time.Hour, "stdout", "dnsproxy: upstream 9.9.9.9:53 is healthy")}
	ha := &snap.Containers[1]
	ha.Mounts = []containers.Mount{{Type: "bind", Destination: "/config"}, {Type: "volume", Name: "ha-media", Destination: "/media", ReadOnly: true}}
	ha.Security.CapAdd = []string{"CAP_NET_RAW"}
	ha.Logs = []containers.LogLine{logAt(6*time.Hour, "stdout", "Home Assistant initialized in 41.2s"), logAt(30*time.Minute, "stdout", "Connected to MQTT broker 172.16.10.5:1883")}
	ne := &snap.Containers[2]
	ne.Security.ReadOnlyRootfs, ne.Security.User = true, "nobody"
	ne.Mounts = []containers.Mount{{Type: "bind", Destination: "/host", ReadOnly: true}}
	ne.Logs = []containers.LogLine{logAt(9*day, "stderr", "msg=\"Listening on\" address=[::]:9100")}
	if scenario == "warning" {
		ha := &snap.Containers[1]
		ha.Health, ha.FailingCount, ha.Status, ha.Restarts = "unhealthy", 3, "Up 6 h (unhealthy)", 2
		ha.Logs = append(ha.Logs, logAt(2*time.Minute, "stderr", "health check: http://127.0.0.1:8123 timed out after 10s"))
		st := &snap.Containers[3]
		st.State, st.Status, st.ExitCode, st.Stats = "exited", "Exited (1) 3 h ago", 1, nil
		st.ExitedAt = ago(3 * time.Hour)
		st.Logs = []containers.LogLine{logAt(3*time.Hour, "stderr", "nginx: [emerg] bind() to 0.0.0.0:3000 failed (98: Address in use)")}
		st.Networks[0].IPv4 = ""
	}
	return snap
}
