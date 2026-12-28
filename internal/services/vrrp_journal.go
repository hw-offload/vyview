package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"time"

	vyexec "github.com/hw-offload/vyview/internal/exec"
)

// VRRP state names follow RFC 9568 (ACTIVE, BACKUP); FAULT and STOPPED are
// Keepalived states outside the RFC.
const (
	VRRPActive  = "ACTIVE"
	VRRPBackup  = "BACKUP"
	VRRPFault   = "FAULT"
	VRRPStopped = "STOPPED"
)

type VRRPPeerObservation struct {
	Priority int
	SeenAt   time.Time
}

// VRRPJournalSnapshot is the Keepalived evidence for every VRRP group.
// Running reports whether keepalived.service has a current invocation.
type VRRPJournalSnapshot struct {
	Running bool
	Groups  map[string]VRRPJournal
}

type VRRPJournal struct {
	LocalRole string
	RoleSince time.Time
	Switches  []VRRPSwitch
	Peers     map[netip.Addr]VRRPPeerObservation
}

// VRRPSwitch is a local transition into or out of ACTIVE. Unrecorded marks an
// ACTIVE process that ended without logging a stop (crash or power loss);
// At is then the restart that revealed it, not when ACTIVE ended.
type VRRPSwitch struct {
	At         time.Time
	From, Role string
	Unrecorded bool
}

func CollectVRRPJournal(ctx context.Context, root fs.FS) (VRRPJournalSnapshot, error) {
	raw, err := vyexec.RunVRRPJournal(ctx)
	if err != nil {
		return VRRPJournalSnapshot{}, err
	}
	// Older invocations supply history, not the current role.
	invocation, err := fs.ReadLink(root, "run/systemd/units/invocation:keepalived.service")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return VRRPJournalSnapshot{}, fmt.Errorf("read Keepalived invocation: %w", err)
	}
	groups, err := parseVRRPJournal(raw, invocation)
	return VRRPJournalSnapshot{Running: invocation != "", Groups: groups}, err
}

var (
	vrrpRoleLog   = regexp.MustCompile(`^\((.+)\) Entering (MASTER|BACKUP|FAULT|STOP) STATE(?: \(init\))?$`)
	vrrpHigherLog = regexp.MustCompile(`^\((.+)\) Master received advert from (\S+) with higher priority ([0-9]+), ours [0-9]+$`)
	vrrpLowerLog  = regexp.MustCompile(`^\((.+)\) received lower priority \(([0-9]+)\) advert from (\S+) - discarding$`)
)

func vrrpRole(keepalived string) string {
	switch keepalived {
	case "MASTER":
		return VRRPActive
	case "STOP":
		return VRRPStopped
	}
	return keepalived
}

func parseVRRPJournal(raw []byte, invocation string) (map[string]VRRPJournal, error) {
	type process struct{ invocation, pid string }
	type roleKey struct {
		group string
		process
	}
	// The journal loop below fills states for later lines; the rule misses writes that follow the range loops.
	// nosemgrep: trailofbits.go.iterate-over-empty-map.iterate-over-empty-map
	states := make(map[roleKey]string)
	groups := make(map[string]VRRPJournal)
	leave := func(key roleKey, at time.Time, role string, unrecorded bool) {
		if states[key] == VRRPActive && role != VRRPActive {
			view := groups[key.group]
			view.Switches = append(view.Switches, VRRPSwitch{At: at, From: VRRPActive, Role: role, Unrecorded: unrecorded})
			groups[key.group] = view
		}
	}
	// Read the bounded, newest-first tail from oldest to newest to rebuild transitions.
	for _, line := range slices.Backward(bytes.Split(bytes.TrimSpace(raw), []byte{'\n'})) {
		if len(line) == 0 {
			continue
		}
		var entry struct {
			Message    string `json:"MESSAGE"`
			Time       string `json:"__REALTIME_TIMESTAMP"`
			Invocation string `json:"_SYSTEMD_INVOCATION_ID"`
			PID        string `json:"_PID"`
		}
		if err := json.Unmarshal(line, &entry); err != nil {
			return nil, fmt.Errorf("decode Keepalived journal entry: %w", err)
		}
		micros, err := strconv.ParseInt(entry.Time, 10, 64)
		if err != nil || micros <= 0 {
			continue
		}
		at := time.UnixMicro(micros).UTC()
		proc := process{entry.Invocation, entry.PID}
		if entry.Message == "Stopped" {
			if proc.invocation == "" || proc.pid == "" {
				continue
			}
			for key := range states {
				if key.process == proc {
					leave(key, at, VRRPStopped, false)
					delete(states, key)
				}
			}
			if proc.invocation == invocation {
				for name, view := range groups {
					view.LocalRole, view.RoleSince = VRRPStopped, at
					groups[name] = view
				}
			}
			continue
		}
		if match := vrrpRoleLog.FindStringSubmatch(entry.Message); match != nil {
			group, role := match[1], vrrpRole(match[2])
			prior := ""
			if proc.invocation != "" && proc.pid != "" {
				key := roleKey{group, proc}
				prior = states[key]
				if prior == "" {
					// A new process for this group ends any older one that never logged a stop.
					for old := range states {
						if old.group == group && old.process != proc {
							leave(old, at, VRRPStopped, true)
							delete(states, old)
						}
					}
				}
				if prior != "" && prior != role && role == VRRPActive {
					view := groups[group]
					view.Switches = append(view.Switches, VRRPSwitch{At: at, From: prior, Role: role})
					groups[group] = view
				} else if prior != "" {
					leave(key, at, role, false)
				}
				states[key] = role
			}
			view := groups[group]
			if invocation != "" && proc.invocation == invocation && (view.LocalRole != role || prior == "") {
				view.LocalRole, view.RoleSince = role, at
			}
			groups[group] = view
			continue
		}
		var group, source, advertised string
		if match := vrrpHigherLog.FindStringSubmatch(entry.Message); match != nil {
			group, source, advertised = match[1], match[2], match[3]
		} else if match := vrrpLowerLog.FindStringSubmatch(entry.Message); match != nil {
			group, advertised, source = match[1], match[2], match[3]
		} else {
			continue
		}
		addr, ipErr := netip.ParseAddr(source)
		priority, priorityErr := strconv.ParseUint(advertised, 10, 8)
		if ipErr != nil || priorityErr != nil {
			continue
		}
		view := groups[group]
		if view.Peers == nil {
			view.Peers = make(map[netip.Addr]VRRPPeerObservation)
		}
		view.Peers[addr] = VRRPPeerObservation{Priority: int(priority), SeenAt: at}
		groups[group] = view
	}
	return groups, nil
}
