package speedtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

func TestSelect(t *testing.T) {
	defaults, err := Select("")
	var names []string
	for _, p := range defaults {
		names = append(names, p.Name)
	}
	if err != nil || strings.Join(names, ",") != "ookla,fast,fastly,apple,mlab,cloudflare" {
		t.Fatalf("default providers = %+v (%v)", defaults, err)
	}
	for _, p := range All() {
		if p.Run == nil || p.Timeout <= 0 {
			t.Fatalf("provider %s is not runnable: %+v", p.Name, p)
		}
	}
	// Waveform shares speed.cloudflare.com with cloudflare and trips its
	// per-IP rate limit at multi-gigabit rates, so it runs only when named.
	if opt, err := Select("waveform"); err != nil || len(opt) != 1 || opt[0].Name != "waveform" {
		t.Fatalf("waveform selection = %+v (%v)", opt, err)
	}
	two, err := Select("fastly, ookla, fastly")
	if err != nil || len(two) != 2 || two[0].Name != "fastly" || two[1].Name != "ookla" {
		t.Fatalf("selection = %+v (%v)", two, err)
	}
	if _, err := Select("ookla,--help"); err == nil {
		t.Fatal("unknown provider accepted")
	}
}

func TestProviderMeasureReturnsFinalSnapshot(t *testing.T) {
	down := 5e8
	p := Provider{Name: "fake", Run: func(_ context.Context, sink output.Sink) error {
		sink.Snapshot(output.Instrumentation{Phase: output.PhaseDownload, Status: output.StatusRunning})
		sink.Snapshot(output.Instrumentation{Phase: output.PhaseComplete, Status: output.StatusComplete, DownloadBPS: &down})
		return nil
	}}
	final, ok, err := p.Measure(context.Background())
	if err != nil || !ok || final.Provider != "fake" || final.Status != output.StatusComplete || final.DownloadBPS == nil || *final.DownloadBPS != down {
		t.Fatalf("final = %+v ok=%v err=%v", final, ok, err)
	}
}

func TestProviderMeasureRecoversPanic(t *testing.T) {
	p := Provider{Name: "fake", Run: func(_ context.Context, sink output.Sink) error {
		sink.Snapshot(output.Instrumentation{Phase: output.PhaseDownload, Status: output.StatusRunning})
		panic(errors.New("boom"))
	}}
	final, ok, err := p.Measure(context.Background())
	if err == nil || !strings.Contains(err.Error(), "boom") || !ok || final.Status != output.StatusRunning {
		t.Fatalf("final = %+v ok=%v err=%v", final, ok, err)
	}
}
