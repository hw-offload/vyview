package containers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	want := Snapshot{
		Version:     "5.8.8",
		CollectedAt: now,
		Containers:  []Container{{ID: "3f2a9c1b7d4e", Name: "adguard", State: "running"}},
	}
	if err := WriteState(path, want); err != nil {
		t.Fatalf("WriteState: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o640 {
		t.Fatalf("state file mode %o, want 640", perm)
	}
	got, err := ReadState(path, now.Add(10*time.Second))
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	if got.Version != want.Version || len(got.Containers) != 1 || got.Containers[0].Name != "adguard" {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestReadStateUnavailable(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	cases := map[string]func() string{
		"missing": func() string { return filepath.Join(dir, "none.json") },
		"invalid": func() string {
			p := filepath.Join(dir, "invalid.json")
			_ = os.WriteFile(p, []byte("{"), 0o640)
			return p
		},
		"stale": func() string {
			p := filepath.Join(dir, "stale.json")
			_ = WriteState(p, Snapshot{CollectedAt: now.Add(-MaxStateAge - time.Second)})
			return p
		},
		"future": func() string {
			p := filepath.Join(dir, "future.json")
			_ = WriteState(p, Snapshot{CollectedAt: now.Add(MaxStateAge + time.Second)})
			return p
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadState(mk(), now); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("want ErrUnavailable, got %v", err)
			}
		})
	}
}

func TestExportWritesThenRemovesWhenPodmanStops(t *testing.T) {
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
		if r.URL.RequestURI() == apiPrefix+"/containers/json?all=true" {
			_, _ = w.Write([]byte(`[{"Id":"3f2a9c1b7d4e8f60","Names":["adguard"],"Image":"adguard/adguardhome","State":"running"}]`))
			return
		}
		http.NotFound(w, r)
	})}
	go func() { _ = pod.Serve(ln) }()

	state := filepath.Join(dir, "out", "state.json")
	if err := os.MkdirAll(filepath.Dir(state), 0o750); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	src := &Source{SocketPath: podSock, Timeout: 200 * time.Millisecond}
	done := make(chan error, 1)
	go func() { done <- Export(ctx, src, state, 20*time.Millisecond, t.Logf) }()

	waitFor(t, func() bool {
		snap, err := ReadState(state, time.Now())
		return err == nil && len(snap.Containers) == 1 && snap.Containers[0].Name == "adguard"
	}, "snapshot written")

	_ = pod.Close()
	waitFor(t, func() bool {
		_, err := os.Stat(state)
		return errors.Is(err, os.ErrNotExist)
	}, "snapshot removed after Podman stopped")

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Export returned %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, m := range methods {
		if m != http.MethodGet {
			t.Fatalf("Export sent %s to Podman", m)
		}
	}
}

// VyOS starts podman.service before it writes storage.conf, and Podman reads
// that file only at startup. The service exits when no client is connected, so a
// connection kept across a change would keep the outdated process alive.
func TestCollectReconnectsWhenStorageConfChanges(t *testing.T) {
	dir := t.TempDir()
	podSock := filepath.Join(dir, "podman.sock")
	ln, err := net.Listen("unix", podSock)
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu           sync.Mutex
		opened, open int
	)
	pod := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`[]`)) }),
		ConnState: func(_ net.Conn, s http.ConnState) {
			mu.Lock()
			defer mu.Unlock()
			switch s {
			case http.StateNew:
				opened++
				open++
			case http.StateClosed:
				open--
			}
		},
	}
	go func() { _ = pod.Serve(ln) }()
	defer pod.Close()

	conf := filepath.Join(dir, "storage.conf")
	src := &Source{SocketPath: podSock, StorageConf: conf}
	collect := func(step string, wantOpened, wantOpen int) {
		t.Helper()
		if _, err := src.Collect(context.Background()); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		waitFor(t, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return opened == wantOpened && open == wantOpen
		}, fmt.Sprintf("%s: %d connections opened, %d still open", step, wantOpened, wantOpen))
	}
	writeConf := func(mod time.Time) {
		t.Helper()
		if err := os.WriteFile(conf, []byte("[storage]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(conf, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()

	collect("first collection, no storage.conf", 1, 0)
	collect("still no storage.conf", 2, 1)
	writeConf(now)
	collect("storage.conf written", 2, 0)
	collect("unchanged", 3, 1)
	collect("unchanged again", 3, 1)
	writeConf(now.Add(-time.Hour)) // the clock may step back during boot
	collect("storage.conf rewritten", 3, 0)
	collect("unchanged after rewrite", 4, 1)
	if err := os.Remove(conf); err != nil {
		t.Fatal(err)
	}
	collect("storage.conf removed", 4, 0)
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}
