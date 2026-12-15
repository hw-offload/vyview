package logs

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	vyexec "github.com/mihakralj/vyview/internal/exec"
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
	Name                                  string
	Critical, Error, Warning, Info, Debug int
}

// Total is every counted entry of the source.
func (s SourceCounts) Total() int { return s.Critical + s.Error + s.Warning + s.Info + s.Debug }

// Counts is the per-source summary of one window.
type Counts struct {
	Window  string
	Sources []SourceCounts
	// Partial reports that the scan stopped at its time budget; its counts are lower bounds.
	Partial bool
}

// CountSources counts journal entries per SYSLOG_IDENTIFIER and severity
// band over window, streaming one band at a time.
func CountSources(ctx context.Context, window string) (Counts, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, countBudget, vyexec.ErrJournalCountBudget)
	defer cancel()
	return countSources(ctx, window, vyexec.CountJournal)
}

type countFunc func(ctx context.Context, since, band string, each func([]byte)) error

func countSources(ctx context.Context, window string, count countFunc) (Counts, error) {
	if !slices.Contains(Windows, window) {
		return Counts{}, errors.New("invalid log window")
	}
	out := Counts{Window: window}
	index := map[string]int{}
	for _, band := range vyexec.JournalBands {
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
			s := &out.Sources[i]
			switch band {
			case "0..2":
				s.Critical++
			case "3..3":
				s.Error++
			case "4..4":
				s.Warning++
			case "5..6":
				s.Info++
			default:
				s.Debug++
			}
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
		return cmp.Or(
			cmp.Compare(b.Critical, a.Critical),
			cmp.Compare(b.Error, a.Error),
			cmp.Compare(b.Warning, a.Warning),
			cmp.Compare(b.Total(), a.Total()),
			cmp.Compare(a.Name, b.Name),
		)
	})
}
