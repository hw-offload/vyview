package speedtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mihakralj/vyview/internal/speedtest/output"
)

func TestSelect(t *testing.T) {
	all, err := Select("")
	if err != nil || len(all) != 6 || all[0].Name != "ookla" || all[5].Name != "waveform" {
		t.Fatalf("default providers = %+v (%v)", all, err)
	}
	for _, p := range all {
		if p.Run == nil || p.Timeout <= 0 {
			t.Fatalf("provider %s is not runnable: %+v", p.Name, p)
		}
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
