package demo

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/containers"
	"github.com/hw-offload/vyview/internal/vyosconfig"
)

// ContainerDetailPath returns the route of one container's detail page.
func ContainerDetailPath(name string) string {
	return ContainersPath + "/" + name
}

// ContainerDetailPage builds the read-only detail page of one container, from
// the Podman snapshot or, when the probe cannot reach Podman (snap nil), from
// the saved configuration. It reports false for an unknown container.
func ContainerDetailPage(snap *containers.Snapshot, cfg *vyosconfig.Node, name string, now time.Time) (Page, bool) {
	list, nets := containerInventory(snap, cfg)
	var c containers.Container
	found := false
	for _, candidate := range list {
		if candidate.Name == name {
			c, found = candidate, true
			break
		}
	}
	if !found {
		return Page{}, false
	}
	live := snap != nil
	_, label := containerStatus(c, live)
	source, stats := "config.boot · Podman not answering", false
	if live {
		source, stats = "vyview-probe · podman.sock", snap.StatsAvailable
		if snap.Version != "" {
			source += " · Podman " + snap.Version
		}
	}
	page := Page{
		Path:        ContainerDetailPath(name),
		Title:       name,
		Description: containerDetail(c, label),
		Source:      source,
		Sections: []Section{
			{ID: "overview", Title: "Overview", Columns: []string{"Value"}, Records: overviewRecords(c, live, stats, now)},
			{ID: "network", Title: "Network", Columns: []string{"Address", "Detail"}, Records: networkRecords(c, nets)},
			{ID: "storage", Title: "Storage", Columns: []string{"Type", "Volume"}, Records: storageRecords(c)},
			{ID: "security", Title: "Security", Columns: []string{"Meaning"}, Records: securityRecords(c)},
			{ID: "config", Title: "Config", Columns: []string{"Value"}, Records: configRecords(cfg, name)},
			{ID: "logs", Title: "Logs", Columns: []string{"Line"}, Records: logRecords(c)},
		},
		Summaries: map[string][]KPI{"overview": detailKPIs(c, live, stats, now)},
	}
	return page, true
}

func detailKPIs(c containers.Container, live, stats bool, now time.Time) []KPI {
	status, label := containerStatus(c, live)
	kpis := []KPI{{Name: "State", Value: label, Detail: stateText(c, live, now), Status: status}}
	if !live {
		return kpis
	}
	health := KPI{Name: "Health check", Value: "None defined", Detail: "the image defines no health check", Status: "unknown"}
	switch c.Health {
	case "healthy":
		health = KPI{Name: "Health check", Value: "Passing", Detail: "last check passed", Status: "ok"}
	case "unhealthy":
		health = KPI{Name: "Health check", Value: "Failing", Detail: fmt.Sprintf("failed %d times in a row", c.FailingCount), Status: "warning"}
	case "starting":
		health = KPI{Name: "Health check", Value: "Starting", Detail: "no result yet", Status: "unknown"}
	}
	restarts := KPI{Name: "Restarts", Value: strconv.Itoa(c.Restarts), Detail: "uptime " + uptime(c, now), Status: "ok"}
	if c.Restarts > 0 {
		restarts.Status = "warning"
	}
	kpis = append(kpis, health, restarts)
	if stats {
		usage := KPI{Name: "CPU · memory", Value: "—", Detail: "not running", Status: "unknown"}
		if c.Stats != nil {
			usage = KPI{Name: "CPU · memory", Value: fmt.Sprintf("%.1f%% · %s", c.Stats.CPUPercent, bytesIEC(c.Stats.MemUsage)), Detail: fmt.Sprintf("%d processes", c.Stats.PIDs), Status: "ok"}
		}
		kpis = append(kpis, usage)
	}
	return kpis
}

func overviewRecords(c containers.Container, live, stats bool, now time.Time) []Record {
	_, label := containerStatus(c, live)
	recs := []Record{
		row("ov-state", "State", label, "Container state as Podman reports it.", "", stateText(c, live, now)),
		row("ov-image", "Image", "—", "Image the container runs.", "", orDash(c.Image)),
	}
	if !live {
		return append(recs, row("ov-runtime", "Runtime", "Unknown", "Podman is not answering, so only the saved configuration is shown.", "", "—"))
	}
	health, detail := "No health check", "—"
	switch c.Health {
	case "healthy":
		health, detail = "Healthy", "last check passed"
	case "unhealthy":
		health, detail = "Unhealthy", fmt.Sprintf("failed %d times in a row", c.FailingCount)
	case "starting":
		health, detail = "Starting", "no result yet"
	}
	recs = append(recs, row("ov-health", "Health", health, "Result of the image's health check.", "", detail))
	if !c.StartedAt.IsZero() {
		recs = append(recs, row("ov-started", "Started", "—", "When the container last started.", "", c.StartedAt.UTC().Format("2006-01-02 15:04 UTC")))
	}
	recs = append(recs, row("ov-uptime", "Uptime", "—", "Time since the container started.", "", uptime(c, now)))
	if c.State == "exited" || c.State == "stopped" {
		recs = append(recs, row("ov-exit", "Exit code", "—", "Exit code of the last run; 0 means a clean stop.", "", strconv.Itoa(c.ExitCode)))
		if !c.ExitedAt.IsZero() {
			recs = append(recs, row("ov-exited", "Exited", "—", "When the container stopped.", "", c.ExitedAt.UTC().Format("2006-01-02 15:04 UTC")))
		}
	}
	recs = append(recs, row("ov-restarts", "Restarts", "—", "How often Podman restarted the container.", "", strconv.Itoa(c.Restarts)))
	if stats && c.Stats != nil {
		mem := bytesIEC(c.Stats.MemUsage)
		if c.Stats.MemLimit > 0 {
			mem += " of " + bytesIEC(c.Stats.MemLimit)
		}
		recs = append(recs,
			row("ov-cpu", "CPU", "—", "CPU use in the last sample.", "", fmt.Sprintf("%.1f%%", c.Stats.CPUPercent)),
			row("ov-memory", "Memory", "—", "Memory in use, and the limit when one is set.", "", mem),
			row("ov-pids", "Processes", "—", "Processes running in the container.", "", strconv.FormatUint(c.Stats.PIDs, 10)))
	}
	if c.ID != "" {
		recs = append(recs, row("ov-id", "Container ID", "—", "Short Podman container ID.", "", c.ID))
	}
	return recs
}

func networkRecords(c containers.Container, nets []containers.Network) []Record {
	byName := map[string]containers.Network{}
	for _, n := range nets {
		byName[n.Name] = n
	}
	var recs []Record
	for i, a := range c.Networks {
		addr := orDash(a.IPv4)
		if a.IPv6 != "" {
			addr += " · " + a.IPv6
		}
		var parts []string
		if a.MAC != "" {
			parts = append(parts, "MAC "+a.MAC)
		}
		if n, ok := byName[a.Network]; ok {
			switch {
			case n.Driver == "macvlan" && n.Interface != "":
				parts = append(parts, "macvlan on "+n.Interface)
			case n.Interface != "":
				parts = append(parts, n.Driver+" "+n.Interface)
			case n.Driver != "":
				parts = append(parts, n.Driver)
			}
		}
		recs = append(recs, row(fmt.Sprintf("net-%d", i), a.Network, "Attached", "Container network this container is attached to.", "", addr, orDash(strings.Join(parts, " · "))))
	}
	if c.HostNetwork {
		recs = append(recs, row("net-host", "host", "Host network", "The container shares the router's network stack: it is not isolated from the router's interfaces.", "", "router addresses", "no network isolation"))
	}
	for i, p := range c.Ports {
		host := p.HostIP
		if host == "" || host == "0.0.0.0" {
			host = "all addresses"
		}
		hostPort := strconv.Itoa(p.HostPort)
		if p.Range > 1 {
			hostPort += "-" + strconv.Itoa(p.HostPort+p.Range-1)
		}
		recs = append(recs, row(fmt.Sprintf("port-%d", i), hostPort+"/"+p.Protocol, "Published", "Router port forwarded into the container.", "",
			host+" :"+hostPort, "→ container port "+strconv.Itoa(p.ContainerPort)))
	}
	return recs
}

func storageRecords(c containers.Container) []Record {
	var recs []Record
	for i, m := range c.Mounts {
		mode := "Read-write"
		if m.ReadOnly {
			mode = "Read-only"
		}
		recs = append(recs, row(fmt.Sprintf("mnt-%d", i), m.Destination, mode,
			"Mounted at "+m.Destination+" inside the container. The host path is not shown because it can point at secrets.", "",
			orDash(m.Type), orDash(m.Name)))
	}
	return recs
}

func securityRecords(c containers.Container) []Record {
	s := c.Security
	if s == nil {
		return nil
	}
	onOff := func(b bool, on, off string) string {
		if b {
			return on
		}
		return off
	}
	user := s.User
	if user == "" {
		user = "Image default"
	}
	caps := func(list []string) (string, string) {
		if len(list) == 0 {
			return "None", "—"
		}
		return strconv.Itoa(len(list)), strings.Join(list, ", ")
	}
	added, addedList := caps(s.CapAdd)
	dropped, droppedList := caps(s.CapDrop)
	seccomp := map[string]string{"default": "Default", "unconfined": "Unconfined", "custom": "Custom profile"}[s.Seccomp]
	return []Record{
		row("sec-privileged", "Privileged mode", onOff(s.Privileged, "On", "Off"), "Privileged containers can reach the router's devices and kernel settings.", "",
			onOff(s.Privileged, "full access to the router's devices and kernel settings", "normal container isolation")),
		row("sec-rootfs", "Root filesystem", onOff(s.ReadOnlyRootfs, "Read-only", "Writable"), "Whether the container can change its own image files.", "",
			onOff(s.ReadOnlyRootfs, "the container cannot change its image files", "the container can change its image files")),
		row("sec-user", "User", user, "User the container's main process runs as.", "", onOff(s.User == "", "as set in the image, often root", "set in the container configuration")),
		row("sec-capadd", "Added capabilities", added, "Linux capabilities granted beyond Podman's default set.", "", addedList),
		row("sec-capdrop", "Dropped capabilities", dropped, "Linux capabilities removed from Podman's default set.", "", droppedList),
		row("sec-seccomp", "Seccomp", orDash(seccomp), "System-call filter applied to the container.", "",
			map[string]string{"Default": "Podman's default system-call filter", "Unconfined": "no system-call filter", "Custom profile": "a custom system-call filter"}[seccomp]),
	}
}

// configRecords lists the saved `container name <name>` settings. Secret
// values are already redacted when the configuration is parsed.
func configRecords(cfg *vyosconfig.Node, name string) []Record {
	node := childNode(childNode(cfg, "container"), "name "+name)
	if node == nil {
		return nil
	}
	lines, _ := vyosconfig.Flatten(&vyosconfig.Node{Children: node.Children})
	recs := make([]Record, 0, len(lines))
	for i, l := range lines {
		status, value := "Set", orDash(l.Value)
		if l.Redacted {
			status, value = "Redacted", vyosconfig.RedactedValue
		}
		recs = append(recs, row(fmt.Sprintf("cfg-%d", i), l.Path, status, "set container name "+name+" "+l.Path, "", value))
	}
	return recs
}

func logRecords(c containers.Container) []Record {
	recs := make([]Record, 0, len(c.Logs))
	for i, l := range c.Logs {
		when := "—"
		if !l.Time.IsZero() {
			when = l.Time.UTC().Format("2006-01-02 15:04:05")
		}
		recs = append(recs, row(fmt.Sprintf("log-%d", i), when, orDash(l.Stream), "Container output line. Logs are shown as the container printed them and can contain sensitive data.", "", l.Text))
	}
	return recs
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
