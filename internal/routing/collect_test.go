package routing

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	vyexec "github.com/hw-offload/vyview/internal/exec"
)

// A full BGP table is far larger than the exec output cap. The full-table
// query then fails as truncated; Collect falls back to the protocols the
// dashboard can show and marks the snapshot so the page can say BGP routes
// are not listed.
func TestCollectFallsBackWhenTheRouteTableIsTooLarge(t *testing.T) {
	route := func(prefix, proto, iface string) string {
		return fmt.Sprintf(`{%q: [{"protocol": %q, "selected": true, "installed": true, "prefix": %q, "nexthops": [{"interfaceName": %q, "directlyConnected": true, "active": true}]}]}`, prefix, proto, prefix, iface)
	}
	answers := map[string]string{
		"ip-route-connected": route("10.10.0.0/24", "connected", "eth1"),
		"ip-route-static":    route("10.40.0.0/24", "static", "wg0"),
		"ip-route-ospf":      route("10.21.0.0/24", "ospf", "eth2"),
		"ip-route-kernel":    `{}`,
		"ipv6-route":         route("2001:db8::/64", "connected", "eth1"),
		"bgp-summary":        `{"ipv4Unicast": {"peers": {"198.51.100.1": {"remoteAs": 64496, "state": "Established", "pfxRcd": 1000000}}}}`,
	}
	var (
		mu    sync.Mutex
		asked []string
	)
	stub := func(_ context.Context, query string) ([]byte, error) {
		mu.Lock()
		asked = append(asked, query)
		mu.Unlock()
		if query == "ip-route" {
			return []byte(`{"0.0.0.0/0": [{"prot`), vyexec.ErrOutputTruncated
		}
		if a, ok := answers[query]; ok {
			return []byte(a), nil
		}
		return nil, fmt.Errorf("no answer for %s", query)
	}
	old := runVtysh
	runVtysh = stub
	t.Cleanup(func() { runVtysh = old })

	snap, err := Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var prefixes []string
	for _, r := range snap.Routes {
		prefixes = append(prefixes, r.Prefix)
	}
	slices.Sort(prefixes)
	if want := []string{"10.10.0.0/24", "10.21.0.0/24", "10.40.0.0/24", "2001:db8::/64"}; !slices.Equal(prefixes, want) {
		t.Fatalf("routes = %v, want %v", prefixes, want)
	}
	if !slices.Equal(snap.TooLarge, []int{4}) {
		t.Fatalf("TooLarge = %v, want [4]", snap.TooLarge)
	}
	if len(snap.Neighbors) != 1 || snap.Neighbors[0].Prefixes != 1000000 {
		t.Fatalf("BGP peers = %+v", snap.Neighbors)
	}
	if slices.Contains(asked, "ipv6-route-connected") {
		t.Fatalf("IPv6 fit in one query and must not fall back: %v", strings.Join(asked, " "))
	}
}

// Each vtysh takes about 8 MB on the router, inside vyview's 64 MB memory
// limit; five at once had the OOM killer stop vyview. Collect runs them one by one.
func TestCollectRunsOneVtyshAtATime(t *testing.T) {
	var mu sync.Mutex
	running, most := 0, 0
	stub := func(_ context.Context, _ string) ([]byte, error) {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return []byte(`{}`), nil
	}
	old := runVtysh
	runVtysh = stub
	t.Cleanup(func() { runVtysh = old })
	if _, err := Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if most != 1 {
		t.Fatalf("%d vtysh ran at once, want 1", most)
	}
}
