package live

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/routing"
)

// Pages that ask for routing at the same moment share one refresh, so a busy
// moment starts one set of vtysh queries, not one per page.
func TestRoutingRefreshIsSharedByConcurrentPages(t *testing.T) {
	var calls atomic.Int32
	p := NewProvider(ring.NewStore(4))
	p.RoutingFn = func(context.Context) (routing.Snapshot, error) {
		calls.Add(1)
		time.Sleep(50 * time.Millisecond)
		return routing.Snapshot{Routes: []routing.Route{{Prefix: "192.0.2.0/24"}}}, nil
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if snap, ok := p.loadRoutingCached(context.Background()); !ok || len(snap.Routes) != 1 {
				t.Errorf("routing = %+v, %v", snap, ok)
			}
		})
	}
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d routing refreshes for 6 concurrent pages, want 1", n)
	}
}
