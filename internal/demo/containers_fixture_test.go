package demo

import (
	"fmt"
	"time"

	"github.com/hw-offload/vyview/internal/containers"
)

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
