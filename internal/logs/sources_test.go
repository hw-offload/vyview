package logs

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	vyexec "github.com/hw-offload/vyview/internal/exec"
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
		"0..0": {"kea-dhcp4"},
		"1..1": {"kea-dhcp4"},
		"2..2": {"kea-dhcp4"},
		"3..3": {"sshd"},
		"4..4": {"kernel", "kernel", "sshd"},
		"5..5": {"kernel"},
		"6..6": {"pdns-recursor", "pdns-recursor"},
		"7..7": {"kernel"},
	}, nil))
	if err != nil {
		t.Fatal(err)
	}
	want := []SourceCounts{
		{Name: "kea-dhcp4", Levels: [8]int{0: 1, 1: 1, 2: 1}},
		{Name: "sshd", Levels: [8]int{3: 1, 4: 1}},
		{Name: "kernel", Levels: [8]int{4: 2, 5: 1, 7: 1}},
		{Name: "pdns-recursor", Levels: [8]int{6: 2}},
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
	got, err := countSources(context.Background(), "24h", fakeBands(map[string][]string{"6..6": ids}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Sources) != MaxSources+1 {
		t.Fatalf("sources = %d, want %d", len(got.Sources), MaxSources+1)
	}
	for _, s := range got.Sources {
		if s.Name == OtherSources && s.Levels[6] != 9 {
			t.Fatalf("other sources = %+v, want 5 over the cap and 4 unsafe", s)
		}
	}
}

func TestCountSourcesMarksBudgetedBandsPartial(t *testing.T) {
	got, err := countSources(context.Background(), "7d", fakeBands(map[string][]string{"4..4": {"kernel"}}, map[string]bool{"4..4": true}))
	if err != nil || !got.Partial || got.Sources[0].Levels[4] != 1 {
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
		if band == "1..1" {
			cancel(vyexec.ErrJournalCountBudget)
			return ctx.Err()
		}
		return nil
	})
	if err != nil || !got.Partial || !reflect.DeepEqual(scanned, []string{"0..0", "1..1"}) {
		t.Fatalf("counts = %+v, scanned = %v, err = %v", got, scanned, err)
	}
	if want := (SourceCounts{Name: "kernel", Levels: [8]int{0: 1, 1: 1}}); len(got.Sources) != 1 || got.Sources[0] != want {
		t.Fatalf("sources = %+v, want [%+v]", got.Sources, want)
	}
}

func TestSplitKernelMovesFirewallLinesToTheirOwnSource(t *testing.T) {
	// The source scan ran earlier, so its kernel totals lag the split scan:
	// both halves come from the messages themselves, not a subtraction.
	in := Counts{Window: "24h", Sources: []SourceCounts{
		{Name: "sshd", Levels: [8]int{4: 2}},
		{Name: "kernel", Levels: [8]int{3: 1, 4: 3, 6: 2}},
	}}
	var scanned []string
	got := splitKernel(context.Background(), in, func(_ context.Context, _, band string, each func([]byte)) error {
		scanned = append(scanned, band)
		for _, m := range map[string][]string{
			"3..3": {"split lock detection"},
			"4..4": {
				"[ipv4-NAM-INT-LOC-99-D]IN=eth1 OUT= SRC=192.168.1.194",
				"[ipv4-NAM-INT-LOC-99-D]IN=eth1",
				"[ipv4-NAM-EXT-LOC-40-A]IN=eth0",
				"[ipv4-NAM-INT-LOC-99-D]IN=eth1",
				"ACPI Warning: SystemIO range",
			},
			"6..6": {"eth0: renamed", "nf_conntrack: default automatic helper assignment"},
		}[band] {
			each([]byte(m))
		}
		return nil
	})
	if !reflect.DeepEqual(scanned, []string{"3..3", "4..4", "6..6"}) {
		t.Fatalf("scanned = %v, want only the bands kernel wrote", scanned)
	}
	want := []SourceCounts{
		{Name: KernelFirewallSource, Levels: [8]int{4: 4}},
		{Name: "sshd", Levels: [8]int{4: 2}},
		{Name: "kernel", Levels: [8]int{3: 1, 4: 1, 6: 2}},
	}
	SortSources(want)
	if !reflect.DeepEqual(got.Sources, want) {
		t.Fatalf("sources = %+v\nwant      %+v", got.Sources, want)
	}

	quiet := splitKernel(context.Background(), in, func(_ context.Context, _, _ string, each func([]byte)) error {
		each([]byte("eth0: renamed"))
		return nil
	})
	for _, src := range quiet.Sources {
		if src.Name == KernelFirewallSource {
			t.Fatalf("no firewall line was logged, yet %+v", src)
		}
	}
}

func TestSplitKernelKeepsSourcesWhenTheScanCannotFinish(t *testing.T) {
	in := Counts{Window: "7d", Sources: []SourceCounts{{Name: "kernel", Levels: [8]int{4: 2}}}}
	failing := func(context.Context, string, string, func([]byte)) error { return vyexec.ErrJournalCountBudget }
	if got := splitKernel(context.Background(), in, failing); !reflect.DeepEqual(got.Sources, in.Sources) || got.KernelSplit {
		t.Fatalf("counts = %+v", got)
	}
	in.Partial = true
	scanned := false
	splitKernel(context.Background(), in, func(context.Context, string, string, func([]byte)) error { scanned = true; return nil })
	if scanned {
		t.Fatal("split a partial count")
	}
}

func TestPageSelectionMapsKernelFirewallToAFilter(t *testing.T) {
	for _, tc := range []struct {
		sources []string
		filter  vyexec.KernelFilter
		ids     []string
	}{
		{nil, vyexec.KernelAll, nil},
		{[]string{"sshd"}, vyexec.KernelAll, []string{"sshd"}},
		{[]string{KernelFirewallSource}, vyexec.KernelFirewallOnly, []string{"kernel"}},
		{[]string{"sshd", "kernel"}, vyexec.KernelNoFirewall, []string{"sshd", "kernel"}},
		{[]string{KernelFirewallSource, "kernel", "sshd"}, vyexec.KernelAll, []string{"kernel", "sshd"}},
	} {
		filter, ids, err := pageSelection(tc.sources)
		if err != nil || filter != tc.filter || !reflect.DeepEqual(ids, tc.ids) {
			t.Errorf("pageSelection(%v) = %v, %v, %v; want %v, %v", tc.sources, filter, ids, err, tc.filter, tc.ids)
		}
	}
	if _, _, err := pageSelection([]string{KernelFirewallSource, "sshd"}); err == nil {
		t.Error("firewall lines combined with a non-kernel source")
	}
}
