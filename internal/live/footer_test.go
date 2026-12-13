package live

import (
	"context"
	"testing"

	"github.com/mihakralj/vyview/internal/ring"
	"github.com/mihakralj/vyview/internal/version"
)

func TestFooterShowsVyviewVersion(t *testing.T) {
	old := version.Version
	t.Cleanup(func() { version.Version = old })
	version.Version = "v0.1.8"

	p := NewProvider(ring.NewStore(10))
	if got, want := p.Meta(context.Background()).Footer, "vyview v0.1.8 · Read-only live telemetry on vyos"; got != want {
		t.Fatalf("footer = %q, want %q", got, want)
	}
}
