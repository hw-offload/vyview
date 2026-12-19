package logs

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	vyexec "github.com/hw-offload/vyview/internal/exec"
)

// Windows are the journal windows the logs page counts over, shortest first.
var Windows = []string{"1m", "10m", "1h", "24h", "7d"}

// MaxSources bounds distinct SYSLOG_IDENTIFIER values tracked per count; the
// remainder is folded into OtherSources so a noisy journal cannot grow memory.
const MaxSources = 128

// OtherSources names the folded remainder. It is not a valid identifier, so it
// can never be passed to journalctl as a match.
const OtherSources = "(other sources)"

const countBudget = 20 * time.Second

// SourceCounts are the entries one SYSLOG_IDENTIFIER wrote in a window, by severity.
type SourceCounts struct {
	Name   string
	Levels [8]int
}

// Total is every counted entry of the source.
func (s SourceCounts) Total() int {
	var total int
	for _, n := range s.Levels {
		total += n
	}
	return total
}

// Counts is the per-source summary of one window.
type Counts struct {
	Window  string
	Sources []SourceCounts
	// Partial reports that the scan stopped at its time budget; its counts are lower bounds.
	Partial bool
	// KernelSplit reports that firewall log lines were moved out of the kernel
	// source into KernelFirewallSource.
	KernelSplit bool
}

// CountSources counts journal entries per SYSLOG_IDENTIFIER and severity
// band over window of the running or an archived image's journal, streaming
// one band at a time.
func CountSources(ctx context.Context, image, window string) (Counts, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, countBudget, vyexec.ErrJournalCountBudget)
	defer cancel()
	scope, err := ImageScope(ctx, image)
	if err != nil {
		return Counts{}, err
	}
	out, err := countSources(ctx, window, func(ctx context.Context, since, band string, each func([]byte)) error {
		return vyexec.CountJournal(ctx, scope, since, band, each)
	})
	if err != nil {
		return out, err
	}
	return splitKernel(ctx, out, func(ctx context.Context, since, band string, each func([]byte)) error {
		return vyexec.CountKernelMessages(ctx, scope, since, band, each)
	}), nil
}

type countFunc func(ctx context.Context, since, band string, each func([]byte)) error

func countSources(ctx context.Context, window string, count countFunc) (Counts, error) {
	if !slices.Contains(Windows, window) {
		return Counts{}, errors.New("invalid log window")
	}
	out := Counts{Window: window}
	index := map[string]int{}
	for priority, band := range vyexec.JournalBands {
		err := count(ctx, window, band, func(id []byte) {
			i, ok := index[string(id)]
			if !ok {
				name := string(id)
				if len(index) >= MaxSources || !vyexec.IsSafeJournalIdentifier(name) {
					name = OtherSources
				}
				if i, ok = index[name]; !ok {
					i = len(out.Sources)
					index[name] = i
					out.Sources = append(out.Sources, SourceCounts{Name: name})
				}
				if name != OtherSources {
					index[string(id)] = i
				}
			}
			out.Sources[i].Levels[priority]++
		})
		if errors.Is(context.Cause(ctx), vyexec.ErrJournalCountBudget) {
			out.Partial = true
			break
		}
		if errors.Is(err, vyexec.ErrJournalCountBudget) {
			out.Partial = true
			continue
		}
		if err != nil {
			return Counts{}, err
		}
	}
	SortSources(out.Sources)
	return out, nil
}

// SortSources orders the most severe sources first, then the busiest, then by name.
func SortSources(s []SourceCounts) {
	slices.SortFunc(s, func(a, b SourceCounts) int {
		for priority := range 5 {
			if order := cmp.Compare(b.Levels[priority], a.Levels[priority]); order != 0 {
				return order
			}
		}
		return cmp.Or(
			cmp.Compare(b.Total(), a.Total()),
			cmp.Compare(a.Name, b.Name),
		)
	})
}
