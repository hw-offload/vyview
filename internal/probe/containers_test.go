package probe

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestContainersThroughProbe(t *testing.T) {
	dir := t.TempDir()
	podSock := filepath.Join(dir, "podman.sock")
	ln, err := net.Listen("unix", podSock)
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu      sync.Mutex
		methods []string
	)
	pod := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		if r.URL.RequestURI() == "/v4.0.0/libpod/containers/json?all=true" {
			_, _ = w.Write([]byte(`[{"Id":"3f2a9c1b7d4e8f60","Names":["adguard"],"Image":"adguard/adguardhome","State":"running","Status":"Up 2 days","Networks":["services"]}]`))
			return
		}
		http.NotFound(w, r)
	})}
	go func() { _ = pod.Serve(ln) }()
	defer pod.Close()

	sock := filepath.Join(dir, "probe.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &Server{PodmanSock: podSock}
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
	mu.Lock()
	defer mu.Unlock()
	for _, m := range methods {
		if m != http.MethodGet {
			t.Fatalf("probe sent %s to Podman", m)
		}
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("server exited with error: %v", err)
	}
}

func TestContainersProbeUnavailableAndReadOnly(t *testing.T) {
	h := (&Server{PodmanSock: "/nonexistent/podman.sock"}).Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/containers", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing Podman socket: want 503, got %d", rec.Code)
	}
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
