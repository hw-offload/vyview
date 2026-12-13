package containers

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseList(t *testing.T) {
	got, err := ParseList(fixture(t, "list.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("want 4 containers (infra skipped), got %d: %+v", len(got), got)
	}
	byName := map[string]Container{}
	for _, c := range got {
		byName[c.Name] = c
	}
	ad := byName["adguard"]
	if ad.ID != "3f2a9c1b7d4e" || ad.State != "running" || ad.Health != "" || !ad.ExitedAt.IsZero() {
		t.Fatalf("unexpected adguard: %+v", ad)
	}
	if len(ad.Ports) != 1 || ad.Ports[0] != (Port{HostPort: 53, ContainerPort: 53, Range: 1, Protocol: "udp"}) {
		t.Fatalf("unexpected adguard ports: %+v", ad.Ports)
	}
	if len(ad.Networks) != 1 || ad.Networks[0].Network != "services" {
		t.Fatalf("unexpected adguard networks: %+v", ad.Networks)
	}
	if ha := byName["homeassistant"]; ha.Health != "unhealthy" || ha.Restarts != 2 {
		t.Fatalf("unexpected homeassistant: %+v", ha)
	}
	if st := byName["speedtest"]; st.State != "exited" || st.ExitCode != 1 || st.ExitedAt.IsZero() {
		t.Fatalf("unexpected speedtest: %+v", st)
	}
	if ne := byName["node-exporter"]; !ne.HostNetwork || len(ne.Networks) != 0 {
		t.Fatalf("host-network container should have no bridge attachment: %+v", ne)
	}
	if got[0].Name != "adguard" || got[3].Name != "speedtest" {
		t.Fatalf("containers not sorted by name: %s … %s", got[0].Name, got[3].Name)
	}
}

func TestHealthFromStatus(t *testing.T) {
	for status, want := range map[string]string{
		"Up 2 days":                "",
		"Up 6 hours (unhealthy)":   "unhealthy",
		"Up 3 minutes (healthy)":   "healthy",
		"Up 10 seconds (starting)": "starting",
		"Exited (1) 3 hours ago":   "",
		"UP 1 HOUR (HEALTHY)":      "healthy",
	} {
		if got := healthFromStatus(status); got != want {
			t.Errorf("healthFromStatus(%q) = %q, want %q", status, got, want)
		}
	}
}

func TestParseInspect(t *testing.T) {
	in, err := ParseInspect(fixture(t, "inspect-homeassistant.json"))
	if err != nil {
		t.Fatal(err)
	}
	if in.ID != "7c1d2e3f4a5b" || in.Health != "unhealthy" || in.FailingCount != 3 || in.Restarts != 2 || in.HostNetwork {
		t.Fatalf("unexpected inspect: %+v", in)
	}
	want := Attachment{Network: "iot", IPv4: "192.168.50.20", MAC: "02:42:c0:a8:32:14"}
	if len(in.Networks) != 1 || in.Networks[0] != want {
		t.Fatalf("unexpected attachments: %+v", in.Networks)
	}
}

func TestParseNetworks(t *testing.T) {
	nets, err := ParseNetworks(fixture(t, "networks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(nets) != 2 || nets[0].Name != "iot" || nets[1].Name != "services" {
		t.Fatalf("unexpected networks: %+v", nets)
	}
	if nets[0].Driver != "macvlan" || nets[0].Interface != "eth2" {
		t.Fatalf("unexpected macvlan network: %+v", nets[0])
	}
	if s := nets[1].Subnets; len(s) != 1 || s[0] != (Subnet{Subnet: "172.16.10.0/24", Gateway: "172.16.10.1"}) {
		t.Fatalf("unexpected bridge subnets: %+v", s)
	}
}

func TestParseStatsPodman4And5(t *testing.T) {
	stats, err := ParseStats(fixture(t, "stats.json"))
	if err != nil {
		t.Fatal(err)
	}
	if ad := stats["3f2a9c1b7d4e"]; ad.NetRX == nil || *ad.NetRX != 1005 || ad.NetTX == nil || *ad.NetTX != 2007 || ad.PIDs != 12 || ad.MemUsage != 63963136 {
		t.Fatalf("unexpected Podman 5 stats: %+v", ad)
	}
	if ha := stats["7c1d2e3f4a5b"]; ha.NetRX == nil || *ha.NetRX != 4000 || ha.NetTX == nil || *ha.NetTX != 3000 || ha.CPUPercent != 1.9 {
		t.Fatalf("unexpected Podman 4 stats: %+v", ha)
	}
}

func TestAllowlist(t *testing.T) {
	ok := []string{
		"/info",
		"/containers/json?all=true",
		"/networks/json",
		"/containers/stats?stream=false&all=true",
		"/containers/3f2a9c1b7d4e/json",
		"/containers/3f2a9c1b7d4e8f60a1b2c3d4e5f60718293a4b5c6d7e8f9012345678abcdef01/json",
		"/containers/3f2a9c1b7d4e/logs?stdout=true&stderr=true&tail=100&timestamps=true",
	}
	for _, p := range ok {
		if !allowed(p) {
			t.Errorf("allowed(%q) = false", p)
		}
	}
	bad := []string{
		"/containers/3f2a9c1b7d4e/start",
		"/containers/3f2a9c1b7d4e/exec",
		"/containers/3f2a9c1b7d4e/logs",
		"/containers/3f2a9c1b7d4e/logs?stdout=true&stderr=true&tail=100&timestamps=true&follow=true",
		"/containers/3f2a9c1b7d4e/logs?stdout=true&stderr=true&tail=all&timestamps=true",
		"/containers/adguard/logs?stdout=true&stderr=true&tail=100&timestamps=true",
		"/containers/adguard/json",
		"/containers/../json",
		"/containers/3f2a9c1b7d4e/json?size=true",
		"/containers/json",
		"/images/json",
		"/containers/stats?stream=true",
		"/containers/prune",
		"",
	}
	for _, p := range bad {
		if allowed(p) {
			t.Errorf("allowed(%q) = true", p)
		}
	}
	var s Source
	if _, _, err := s.get(context.Background(), "/containers/3f2a9c1b7d4e/start"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("get outside allowlist: want ErrNotAllowed, got %v", err)
	}
}

func TestConcurrentCollection(t *testing.T) {
	src := &Source{SocketPath: (&fakePodman{}).start(t)}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			<-start
			if _, err := src.Collect(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
}

func TestStatsAvailability(t *testing.T) {
	if _, err := ParseStats([]byte(`{"Error":"stats unavailable","Stats":[]}`)); err == nil {
		t.Fatal("expected an in-band Podman error to mark stats unavailable")
	}
	stats, err := ParseStats([]byte(`{"Stats":[
		{"ContainerID":"000000000001","MemUsage":123,"Network":null},
		{"ContainerID":"000000000002","NetInput":0,"NetOutput":0}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	for id, sample := range stats {
		raw, err := json.Marshal(sample)
		if err != nil {
			t.Fatal(err)
		}
		want := id == "000000000002"
		for _, counter := range []string{`"netRX":0`, `"netTX":0`} {
			if strings.Contains(string(raw), counter) != want {
				t.Errorf("container %s: unexpected traffic counters in %s", id, raw)
			}
		}
	}
}

// fakePodman serves fixtures on a UNIX socket and records every request.
type fakePodman struct {
	mu       sync.Mutex
	requests []string
	stats    int // status for the stats endpoint
}

func (f *fakePodman) start(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "vypod-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "podman.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"/v4.0.0/libpod/containers/json?all=true":               "list.json",
		"/v4.0.0/libpod/networks/json":                          "networks.json",
		"/v4.0.0/libpod/containers/stats?stream=false&all=true": "stats.json",
		"/v4.0.0/libpod/containers/7c1d2e3f4a5b/json":           "inspect-homeassistant.json",
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
		f.mu.Unlock()
		uri := r.URL.RequestURI()
		switch {
		case uri == "/v4.0.0/libpod/info":
			_, _ = w.Write([]byte(`{"version":{"Version":"5.4.0"}}`))
			return
		case uri == "/v4.0.0/libpod/containers/7c1d2e3f4a5b/logs?stdout=true&stderr=true&tail=100&timestamps=true":
			_, _ = w.Write(append(frame(1, "2026-12-13T10:00:01Z Starting Home Assistant\n"), frame(2, "2026-12-13T10:00:05Z Home Assistant started\n")...))
			return
		case strings.Contains(uri, "/stats") && f.stats != 0 && f.stats != http.StatusOK:
			http.Error(w, "container stats resource only available for cgroup v2", f.stats)
			return
		}
		name, ok := files[uri]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(fixture(t, name))
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock
}

func TestCollectReadOnlyAndRedacted(t *testing.T) {
	fake := &fakePodman{}
	src := &Source{SocketPath: fake.start(t), Timeout: time.Second}
	snap, err := src.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Version != "5.4.0" || !snap.StatsAvailable || len(snap.Containers) != 4 || len(snap.Networks) != 2 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	var ha Container
	for _, c := range snap.Containers {
		if c.Name == "homeassistant" {
			ha = c
		}
	}
	if ha.FailingCount != 3 || len(ha.Networks) != 1 || ha.Networks[0].IPv4 != "192.168.50.20" || ha.Stats == nil || ha.Stats.PIDs != 40 {
		t.Fatalf("inspect or stats not merged: %+v", ha)
	}
	for _, req := range fake.requests {
		method, path, _ := strings.Cut(req, " ")
		if method != http.MethodGet {
			t.Fatalf("non-GET request sent to Podman: %s", req)
		}
		if !allowed(strings.TrimPrefix(path, apiPrefix)) {
			t.Fatalf("request outside allowlist sent to Podman: %s", req)
		}
	}
	wire, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), "SUPER-SECRET") {
		t.Fatalf("secret leaked into snapshot: %s", wire)
	}
}

func TestCollectStatsUnavailableIsNotZero(t *testing.T) {
	fake := &fakePodman{stats: http.StatusConflict}
	src := &Source{SocketPath: fake.start(t), Timeout: time.Second}
	snap, err := src.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.StatsAvailable {
		t.Fatal("StatsAvailable must be false when Podman refuses stats")
	}
	for _, c := range snap.Containers {
		if c.Stats != nil {
			t.Fatalf("container %s has stats although none were available: %+v", c.Name, c.Stats)
		}
	}
}

func TestCollectSocketMissing(t *testing.T) {
	src := &Source{SocketPath: "/nonexistent/podman.sock", Timeout: 200 * time.Millisecond}
	if _, err := src.Collect(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
}
