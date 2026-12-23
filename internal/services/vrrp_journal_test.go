package services

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestVRRPJournalSeparatesCurrentRolesFromHistoricalPeerEvidence(t *testing.T) {
	line := func(seconds int, invocation, group, message string) string {
		return fmt.Sprintf(`{"MESSAGE":%q,"__REALTIME_TIMESTAMP":"%d","_SYSTEMD_INVOCATION_ID":%q,"_PID":"51"}`,
			"("+group+") "+message, seconds*1_000_000, invocation)
	}
	raw := strings.Join([]string{
		line(9, "current", "other", "Entering MASTER STATE"),
		line(8, "current", "LAN", "Entering BACKUP STATE (init)"),
		line(7, "old", "LAN", "Entering BACKUP STATE"),
		line(6, "old", "LAN", "Master received advert from 192.0.2.2 with higher priority 90, ours 70"),
		line(5, "old", "LAN", "Entering MASTER STATE"),
		line(4, "old", "LAN", "received lower priority (70) advert from 192.0.2.2 - discarding"),
		line(3, "old", "LAN", "received lower priority (0) advert from 2001:db8::1 - discarding"),
		line(2, "old", "LAN", "Entering BACKUP STATE"),
		`{"MESSAGE":"(LAN) Entering MASTER STATE","_SYSTEMD_INVOCATION_ID":"current","_PID":"51"}`,
	}, "\n")
	groups, err := parseVRRPJournal([]byte(raw), "current")
	if err != nil {
		t.Fatal(err)
	}
	lan := groups["LAN"]
	if lan.LocalRole != "BACKUP" || !lan.RoleSince.Equal(time.Unix(8, 0)) ||
		len(lan.Switches) != 2 || lan.Switches[0].Role != "ACTIVE" ||
		lan.Switches[1].Role != "BACKUP" || !lan.Switches[1].At.Equal(time.Unix(7, 0)) {
		t.Fatalf("LAN role and history: %+v", lan)
	}
	if peer := lan.Peers[netip.MustParseAddr("192.0.2.2")]; peer.Priority != 90 || !peer.SeenAt.Equal(time.Unix(6, 0)) {
		t.Errorf("last advertisement: %+v", peer)
	}
	if peer := lan.Peers[netip.MustParseAddr("2001:db8::1")]; peer.Priority != 0 || !peer.SeenAt.Equal(time.Unix(3, 0)) {
		t.Errorf("relinquish advertisement: %+v", peer)
	}
	if other := groups["other"]; other.LocalRole != "ACTIVE" || len(other.Switches) != 0 {
		t.Errorf("first role without a previous state is not a recorded switch: %+v", other)
	}
	groups, err = parseVRRPJournal([]byte(raw), "new")
	if err != nil || groups["LAN"].LocalRole != "" || len(groups["LAN"].Switches) != 2 {
		t.Errorf("missing current invocation must retain only history: %+v, %v", groups["LAN"], err)
	}
}

func TestVRRPJournalRecordsStopsAndUnrecordedEndsOfActive(t *testing.T) {
	line := func(seconds int, invocation, pid, message string) string {
		return fmt.Sprintf(`{"MESSAGE":%q,"__REALTIME_TIMESTAMP":"%d","_SYSTEMD_INVOCATION_ID":%q,"_PID":%q}`,
			message, seconds*1_000_000, invocation, pid)
	}
	// Newest first, as journalctl --reverse returns it.
	raw := strings.Join([]string{
		line(9, "c", "30", "(LAN) Entering MASTER STATE"),
		line(8, "c", "30", "(LAN) Entering BACKUP STATE"),
		line(6, "b", "20", "(LAN) Entering MASTER STATE"),
		line(5, "b", "20", "(LAN) Entering BACKUP STATE"),
		line(4, "a", "10", "Stopped"),
		line(2, "a", "10", "(LAN) Entering MASTER STATE"),
		line(1, "a", "10", "(LAN) Entering BACKUP STATE"),
	}, "\n")
	groups, err := parseVRRPJournal([]byte(raw), "c")
	if err != nil {
		t.Fatal(err)
	}
	type sw struct {
		at         int64
		from, role string
		unrecorded bool
	}
	var got []sw
	for _, s := range groups["LAN"].Switches {
		got = append(got, sw{s.At.Unix(), s.From, s.Role, s.Unrecorded})
	}
	want := []sw{{2, "BACKUP", "ACTIVE", false}, {4, "ACTIVE", "STOPPED", false}, {6, "BACKUP", "ACTIVE", false},
		{8, "ACTIVE", "STOPPED", true}, {9, "BACKUP", "ACTIVE", false}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("switches = %v, want %v", got, want)
	}
	if lan := groups["LAN"]; lan.LocalRole != "ACTIVE" || !lan.RoleSince.Equal(time.Unix(9, 0)) {
		t.Errorf("current role: %+v", lan)
	}
	groups, err = parseVRRPJournal([]byte(line(4, "a", "10", "Stopped")+"\n"+line(2, "a", "10", "(LAN) Entering MASTER STATE")), "a")
	if err != nil || groups["LAN"].LocalRole != "STOPPED" {
		t.Errorf("stopped current invocation: %+v, %v", groups["LAN"], err)
	}
}
