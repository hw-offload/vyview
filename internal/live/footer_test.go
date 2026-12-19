package live

import (
	"context"
	"testing"

	"github.com/hw-offload/vyview/internal/release"
	"github.com/hw-offload/vyview/internal/ring"
)

func TestFooterShowsVyviewVersion(t *testing.T) {
	old := release.Version
	t.Cleanup(func() { release.Version = old })
	release.Version = "v0.1.8"

	p := NewProvider(ring.NewStore(10))
	if got, want := p.Meta(context.Background()).Footer, "vyview v0.1.8 · Read-only live telemetry on vyos"; got != want {
		t.Fatalf("footer = %q, want %q", got, want)
	}
}
