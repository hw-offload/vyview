package live

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hw-offload/vyview/internal/containers"
	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
)

const containerConfig = `container {
  name adguard {
    image "docker.io/adguard/adguardhome:v0.107.55"
    network services {
      address "172.16.10.2"
    }
  }
  network services {
    prefix "172.16.10.0/24"
  }
}
`

// fakeProbe serves a fixed /v1/containers snapshot on a UNIX socket.
func fakeProbe(t *testing.T, snap containers.Snapshot) *probe.Client {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "probe.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/containers" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(snap)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return probe.NewClient(sock)
}

func TestLiveContainersPage(t *testing.T) {
	ctx := context.Background()

	// No probe and no container configuration: the view does not exist.
	p := NewProvider(ring.NewStore(10))
	p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte("system {\n  host-name r1\n}\n")}}
	if _, err := p.Page(ctx, demo.ContainersPath, "live", ""); !errors.Is(err, demo.ErrNotFound) {
		t.Fatalf("want ErrNotFound without containers, got %v", err)
	}

	// Saved configuration only: configured containers, runtime unknown.
	p = NewProvider(ring.NewStore(10))
	p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte(containerConfig)}}
	page, err := p.Page(ctx, demo.ContainersPath, "live", "")
	if err != nil {
		t.Fatal(err)
	}
	if page.Source != "config.boot · Podman not answering" || len(page.Sections[0].Records) != 1 || page.Sections[0].Records[0].Status != "Configured" {
		t.Fatalf("unexpected config fallback: source=%q records=%+v", page.Source, page.Sections[0].Records)
	}
	if p.Meta(ctx).RuntimeRoots["container"] {
		t.Fatal("container root must come from config, not runtime, when Podman is not answering")
	}

	// Live Podman snapshot through vyview-probe.
	p = NewProvider(ring.NewStore(10))
	p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte(containerConfig)}}
	p.Probe = fakeProbe(t, containers.Snapshot{Version: "5.4.0", CollectedAt: time.Now(), Containers: []containers.Container{
		{ID: "3f2a9c1b7d4e", Name: "adguard", Image: "docker.io/adguard/adguardhome:v0.107.55", State: "running", Status: "Up 2 days",
			StartedAt: time.Now().Add(-49 * time.Hour), Networks: []containers.Attachment{{Network: "services", IPv4: "172.16.10.2"}}},
	}, Networks: []containers.Network{{Name: "services", Driver: "bridge", Interface: "pod-services",
		Subnets: []containers.Subnet{{Subnet: "172.16.10.0/24", Gateway: "172.16.10.1"}}}}})
	page, err = p.Page(ctx, demo.ContainersPath, "live", "")
	if err != nil {
		t.Fatal(err)
	}
	rec := page.Sections[0].Records[0]
	if page.Source != "vyview-probe · podman.sock · Podman 5.4.0" || rec.Status != "Running" || rec.Values[2] != "2 d" || page.ContainerMap == nil {
		t.Fatalf("unexpected live page: source=%q record=%+v", page.Source, rec)
	}
	if !p.Meta(ctx).RuntimeRoots["container"] {
		t.Fatal("container root must be available while Podman reports containers")
	}

	detail, err := p.Page(ctx, demo.ContainerDetailPath("adguard"), "live", "")
	if err != nil {
		t.Fatalf("container detail page: %v", err)
	}
	if detail.Title != "adguard" || len(detail.Sections) != 6 || detail.Source != page.Source {
		t.Fatalf("unexpected detail page: %+v", detail)
	}
	if _, err := p.Page(ctx, demo.ContainerDetailPath("missing"), "live", ""); !errors.Is(err, demo.ErrNotFound) {
		t.Fatalf("unknown container: want ErrNotFound, got %v", err)
	}

	services, err := p.Page(ctx, "/services", "live", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range services.Sections {
		if s.ID != "containers" {
			continue
		}
		if len(s.Records) != 1 || s.Records[0].Related != demo.ContainersPath || s.Records[0].Values[3] != "podman.sock" {
			t.Fatalf("Services containers must come from the probe and link to %s: %+v", demo.ContainersPath, s.Records)
		}
	}
}

func TestLiveContainerRootNeedsContainers(t *testing.T) {
	p := NewProvider(ring.NewStore(10))
	p.ConfigRoot = fstest.MapFS{"config/config.boot": {Data: []byte("system {\n  host-name r1\n}\n")}}
	p.Probe = fakeProbe(t, containers.Snapshot{Version: "5.8.8", Networks: []containers.Network{
		{Name: "podman", Driver: "bridge", Interface: "podman0", Subnets: []containers.Subnet{{Subnet: "10.88.0.0/16", Gateway: "10.88.0.1"}}},
	}})
	ctx := context.Background()
	meta := p.Meta(ctx)
	if meta.RuntimeRoots["container"] || !meta.HiddenPaths[demo.ContainersPath] {
		t.Fatalf("Podman's default network alone must not show the container root: roots=%v hidden=%v", meta.RuntimeRoots["container"], meta.HiddenPaths[demo.ContainersPath])
	}
	if _, err := p.Page(ctx, demo.ContainersPath, "live", ""); !errors.Is(err, demo.ErrNotFound) {
		t.Fatalf("want ErrNotFound without containers, got %v", err)
	}
	if _, err := p.Page(ctx, demo.ContainerDetailPath("podman"), "live", ""); !errors.Is(err, demo.ErrNotFound) {
		t.Fatalf("want ErrNotFound for a detail page without containers, got %v", err)
	}
}
