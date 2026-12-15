package logs

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	vyexec "github.com/mihakralj/vyview/internal/exec"
)

func fakeBands(out map[string][]string, budget map[string]bool) countFunc {
	return func(_ context.Context, _, band string, each func([]byte)) error {
		for _, id := range out[band] {
			each([]byte(id))
		}
		if budget[band] {
			return vyexec.ErrJournalCountBudget
		}
		return nil
	}
}

func TestCountSourcesTalliesEachBandPerSource(t *testing.T) {
	got, err := countSources(context.Background(), "1h", fakeBands(map[string][]string{
		"0..2": {"kea-dhcp4"},
		"3..3": {"sshd"},
		"4..4": {"kernel", "kernel", "sshd"},
		"5..6": {"kernel", "pdns-recursor", "pdns-recursor"},
		"7..7": {"kernel"},
	}, nil))
	if err != nil {
		t.Fatal(err)
	}
	want := []SourceCounts{
		{Name: "kea-dhcp4", Critical: 1},
		{Name: "sshd", Error: 1, Warning: 1},
		{Name: "kernel", Warning: 2, Info: 1, Debug: 1},
		{Name: "pdns-recursor", Info: 2},
	}
	if !reflect.DeepEqual(got.Sources, want) || got.Partial || got.Window != "1h" {
		t.Fatalf("counts = %+v", got)
	}
}

func TestCountSourcesBoundsDistinctAndUnsafeSources(t *testing.T) {
	var ids []string
	for i := range MaxSources + 5 {
		ids = append(ids, fmt.Sprintf("unit-%03d", i))
	}
	ids = append(ids, "", "+", "-n", "a b")
	got, err := countSources(context.Background(), "24h", fakeBands(map[string][]string{"5..6": ids}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Sources) != MaxSources+1 {
		t.Fatalf("sources = %d, want %d", len(got.Sources), MaxSources+1)
	}
	for _, s := range got.Sources {
		if s.Name == OtherSources && s.Info != 9 {
			t.Fatalf("other sources = %+v, want 5 over the cap and 4 unsafe", s)
		}
	}
}

func TestCountSourcesMarksBudgetedBandsPartial(t *testing.T) {
	got, err := countSources(context.Background(), "7d", fakeBands(map[string][]string{"4..4": {"kernel"}}, map[string]bool{"4..4": true}))
	if err != nil || !got.Partial || got.Sources[0].Warning != 1 {
		t.Fatalf("counts = %+v, err = %v", got, err)
	}

	if _, err := countSources(context.Background(), "30d", fakeBands(nil, nil)); err == nil {
		t.Fatal("30d window accepted")
	}
}

func TestCountSourcesStopsAfterOverallBudget(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	var scanned []string
	got, err := countSources(ctx, "7d", func(ctx context.Context, _, band string, each func([]byte)) error {
		scanned = append(scanned, band)
		each([]byte("kernel"))
		if band == "3..3" {
			cancel(vyexec.ErrJournalCountBudget)
			return ctx.Err()
		}
		return nil
	})
	if err != nil || !got.Partial || !reflect.DeepEqual(scanned, []string{"0..2", "3..3"}) {
		t.Fatalf("counts = %+v, scanned = %v, err = %v", got, scanned, err)
	}
	if want := (SourceCounts{Name: "kernel", Critical: 1, Error: 1}); len(got.Sources) != 1 || got.Sources[0] != want {
		t.Fatalf("sources = %+v, want [%+v]", got.Sources, want)
	}
}
