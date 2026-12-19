package probe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/containers"
)

func TestContainersThroughProbe(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	if err := containers.WriteState(state, containers.Snapshot{
		CollectedAt: time.Now().UTC(),
		Containers:  []containers.Container{{ID: "3f2a9c1b7d4e", Name: "adguard", Image: "adguard/adguardhome", State: "running"}},
	}); err != nil {
		t.Fatal(err)
	}

	sock := filepath.Join(dir, "probe.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &Server{PodmanState: state}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe(ctx, sock) }()
	waitForSocket(t, sock)

	snap, err := NewClient(sock).Containers(ctx)
	if err != nil {
		t.Fatalf("client.Containers failed: %v", err)
	}
	if len(snap.Containers) != 1 || snap.Containers[0].Name != "adguard" || snap.Containers[0].State != "running" {
		t.Fatalf("unexpected containers: %+v", snap.Containers)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("server exited with error: %v", err)
	}
}

func TestContainersProbeUnavailableAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "stale.json")
	if err := containers.WriteState(stale, containers.Snapshot{CollectedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"missing": filepath.Join(dir, "none.json"), "stale": stale} {
		rec := httptest.NewRecorder()
		(&Server{PodmanState: path}).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/containers", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s snapshot: want 503, got %d", name, rec.Code)
		}
	}

	h := (&Server{PodmanState: stale}).Handler()
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(m, "/v1/containers", strings.NewReader("{}")))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /v1/containers: want 405, got %d", m, rec.Code)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := NewClient(filepath.Join(t.TempDir(), "none.sock")).Containers(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable from missing probe, got %v", err)
	}
}

// The probe must never open the Podman API socket itself; only vyview-podman does.
func TestProbeDoesNotDialPodman(t *testing.T) {
	src, err := os.ReadFile("probe.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"containers.Source", "podman.sock", "PodmanSock"} {
		if strings.Contains(string(src), banned) {
			t.Fatalf("probe.go references %q", banned)
		}
	}
}

func waitForSocket(t *testing.T, sock string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := net.Dial("unix", sock); err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("probe socket %s did not appear", sock)
}
