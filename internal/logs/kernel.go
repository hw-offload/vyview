package logs

import (
	"context"
	"errors"
	"slices"

	vyexec "github.com/hw-offload/vyview/internal/exec"
)

// KernelFirewallSource names the kernel lines VyOS firewall rules log. It is
// a card of its own, so the kernel source counts only the remaining messages.
const KernelFirewallSource = "kernel-firewall"

// splitKernel moves firewall log lines out of the kernel source into
// KernelFirewallSource. Both halves are counted from one message scan per
// band the kernel wrote; a partial count or a failed scan leaves the kernel
// source whole.
func splitKernel(ctx context.Context, out Counts, scan countFunc) Counts {
	i := slices.IndexFunc(out.Sources, func(s SourceCounts) bool { return s.Name == vyexec.KernelIdentifier })
	if out.Partial || i < 0 {
		return out
	}
	kernel := SourceCounts{Name: vyexec.KernelIdentifier}
	firewall := SourceCounts{Name: KernelFirewallSource}
	for priority, band := range vyexec.JournalBands {
		if out.Sources[i].Levels[priority] == 0 {
			continue
		}
		err := scan(ctx, out.Window, band, func(message []byte) {
			if vyexec.KernelFirewallMessage(message) {
				firewall.Levels[priority]++
			} else {
				kernel.Levels[priority]++
			}
		})
		if err != nil {
			return out
		}
	}
	sources := slices.Clone(out.Sources)
	sources[i] = kernel
	if kernel.Total() == 0 {
		sources = slices.Delete(sources, i, i+1)
	}
	if firewall.Total() > 0 {
		sources = append(sources, firewall)
	}
	SortSources(sources)
	out.Sources, out.KernelSplit = sources, true
	return out
}

// pageSelection maps the selected sources onto journalctl matches and a kernel
// filter: kernel alone drops firewall lines, kernel-firewall alone keeps only
// them, and both together are the whole kernel source.
func pageSelection(sources []string) (vyexec.KernelFilter, []string, error) {
	kernel := slices.Contains(sources, vyexec.KernelIdentifier)
	firewall := slices.Contains(sources, KernelFirewallSource)
	ids := slices.DeleteFunc(slices.Clone(sources), func(s string) bool { return s == KernelFirewallSource })
	switch {
	case firewall && !kernel && len(ids) > 0:
		return 0, nil, errors.New("kernel-firewall combines only with kernel")
	case firewall && !kernel:
		return vyexec.KernelFirewallOnly, []string{vyexec.KernelIdentifier}, nil
	case kernel && !firewall:
		return vyexec.KernelNoFirewall, ids, nil
	}
	if len(ids) == 0 {
		ids = nil
	}
	return vyexec.KernelAll, ids, nil
}
