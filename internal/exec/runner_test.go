package exec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestRunJournalJSONRejectsInvalidWindow(t *testing.T) {
	if _, err := RunJournalJSON(context.Background(), 10, "; rm -rf /"); err == nil || !strings.Contains(err.Error(), "invalid journal window") {
		t.Fatalf("expected invalid window error, got %v", err)
	}
}

func TestRunVtyshRejectsDisallowedQuery(t *testing.T) {
	if _, err := RunVtyshJSON(context.Background(), "configure terminal"); err == nil || !strings.Contains(err.Error(), "disallowed vtysh query") {
		t.Fatalf("expected disallowed query error, got %v", err)
	}
}

func TestVtyshQueriesAreFixedReadOnlyShowCommands(t *testing.T) {
	want := map[string]string{
		"ip-route":         "show ip route json",
		"ipv6-route":       "show ipv6 route json",
		"bgp-summary":      "show bgp summary json",
		"bfd-peers":        "show bfd peers json",
		"ospf-neighbor":    "show ip ospf neighbor json",
		"ospf-router-lsa":  "show ip ospf database router json",
		"ospf6":            "show ipv6 ospf6 json",
		"ospf6-neighbor":   "show ipv6 ospf6 neighbor json",
		"ospf6-router-lsa": "show ipv6 ospf6 database router detail json",
		// Per-protocol tables, used when the full table exceeds the output cap.
		"ip-route-kernel":      "show ip route kernel json",
		"ip-route-connected":   "show ip route connected json",
		"ip-route-static":      "show ip route static json",
		"ip-route-ospf":        "show ip route ospf json",
		"ipv6-route-kernel":    "show ipv6 route kernel json",
		"ipv6-route-connected": "show ipv6 route connected json",
		"ipv6-route-static":    "show ipv6 route static json",
		"ipv6-route-ospf6":     "show ipv6 route ospf6 json",
	}
	for query, cmd := range want {
		got, ok := vtyshCommand(query)
		if !ok || got != cmd {
			t.Errorf("vtyshCommand(%q) = %q, %v; want %q", query, got, ok, cmd)
		}
	}
	if len(vtyshQueries) != len(want) {
		t.Errorf("allowlist has %d queries, want exactly %d", len(vtyshQueries), len(want))
	}
	for query, cmd := range vtyshQueries {
		if !strings.HasPrefix(cmd, "show ") || !strings.HasSuffix(cmd, " json") {
			t.Errorf("query %q maps to %q, want a show ... json command", query, cmd)
		}
	}
}

func TestRunEthtoolRejectsUnsafeInterface(t *testing.T) {
	for _, bad := range []string{"", "-v", "eth0;id", "../eth0", "eth0 eth1", "waytoolonginterfacename"} {
		if _, err := RunEthtoolModule(context.Background(), bad); err == nil {
			t.Errorf("expected error for unsafe interface %q", bad)
		}
		if _, err := RunEthtoolFeatures(context.Background(), bad); err == nil {
			t.Errorf("expected features error for unsafe interface %q", bad)
		}
	}
}

func TestRunYnlRejectsMutatingOperationsAndUnknownFamilies(t *testing.T) {
	for _, op := range []string{"flush-flows", "flush-sas", "set-policer", "engage", "disengage", "get-flow", "", "get-info --do flush-flows"} {
		for _, family := range []string{"fdo", "ask"} {
			if _, err := RunYnl(context.Background(), family, op); err == nil || !strings.Contains(err.Error(), "disallowed") {
				t.Errorf("expected %s %q to be refused before exec, got %v", family, op, err)
			}
		}
	}
	for _, family := range []string{"", "nlctrl", "ethtool", "fdo --do"} {
		if _, err := RunYnl(context.Background(), family, "get-info"); err == nil || !strings.Contains(err.Error(), "disallowed") {
			t.Errorf("expected family %q to be refused, got %v", family, err)
		}
	}
}

func TestVerifyUnixPasswordRejectsBadInput(t *testing.T) {
	for _, u := range []string{"", "Root", "../etc", "vyos;id", "-flag"} {
		if err := VerifyUnixPassword(context.Background(), u, "secret"); err == nil {
			t.Errorf("expected error for unsafe username %q", u)
		}
	}
	if err := VerifyUnixPassword(context.Background(), "vyos", ""); err == nil {
		t.Error("expected error for empty password")
	}
	if err := VerifyUnixPassword(context.Background(), "vyos", "bad\x00pw"); err == nil {
		t.Error("expected error for null byte in password")
	}
}

func TestRunAllowlistedMissingBinary(t *testing.T) {
	if _, err := runAllowlisted(context.Background(), "/nonexistent/vyview-missing-bin", nil); err == nil {
		t.Fatal("expected error for missing binary")
	}
}

func TestRunAllowlistedDoesNotDeadlockOnOversizedOutput(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bigout")
	// Write 3 MiB (> 2 MiB maxOutputBytes) so an undrained StdoutPipe deadlocks until timeout.
	script := "#!/bin/sh\nhead -c 3145728 /dev/zero | tr '\\0' x\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := runAllowlisted(context.Background(), bin, nil)
	took := time.Since(start)
	if took > 3*time.Second {
		t.Fatalf("runAllowlisted deadlocked for %v on >2 MiB output (err=%v)", took, err)
	}
	if err == nil {
		t.Fatal("expected truncation/overflow error for >2 MiB output")
	}
}

func fakeJournalctl(t *testing.T, script string) (argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	bin := filepath.Join(dir, "journalctl")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\n" + script + "\n"
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	old := JournalctlPath
	JournalctlPath = bin
	t.Cleanup(func() { JournalctlPath = old })
	return argsFile
}

func readArgs(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

func TestVRRPJournalReadsBoundedKeepalivedHistory(t *testing.T) {
	argsFile := fakeJournalctl(t, "exit 1") // journalctl --grep returns 1 for no matches
	out, err := RunVRRPJournal(context.Background())
	if len(out) != 0 || err != nil {
		t.Fatalf("no matching Keepalived events: %q, %v", out, err)
	}
	args := readArgs(t, argsFile)
	for _, want := range []string{"-n 500 ", "--reverse ", "_SYSTEMD_UNIT=keepalived.service", "SYSLOG_IDENTIFIER=Keepalived_vrrp", "--grep=", "|Stopped$)"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing journal constraint %q in %s", want, args)
		}
	}
}

func TestCountJournalStreamsOneExactBand(t *testing.T) {
	argsFile := fakeJournalctl(t, "printf 'kernel\\nsshd\\nkernel\\n'")
	var got []string
	if err := CountJournal(context.Background(), JournalScope{}, "7d", "4..4", func(id []byte) { got = append(got, string(id)) }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "kernel,sshd,kernel" {
		t.Fatalf("lines = %v", got)
	}
	if args := readArgs(t, argsFile); args != "-o cat --no-pager --since -7d -p 4..4 --output-fields=SYSLOG_IDENTIFIER" {
		t.Fatalf("args = %q", args)
	}
}

func TestCountJournalRejectsUnboundedInput(t *testing.T) {
	fakeJournalctl(t, "")
	for _, tc := range [][2]string{{"30d", "4..4"}, {"; id", "4..4"}, {"1h", "4"}, {"1h", "0..7"}, {"1h", "-p"}} {
		if err := CountJournal(context.Background(), JournalScope{}, tc[0], tc[1], func([]byte) {}); err == nil {
			t.Errorf("CountJournal(%q, %q) accepted", tc[0], tc[1])
		}
	}
}

func TestCountJournalFailsOnOverlongLine(t *testing.T) {
	// The background child keeps journalctl's pipes open after journalctl is
	// killed, as a slow runner's still-running `yes` did; Wait must not hang.
	fakeJournalctl(t, "sleep 30 & head -c 9000 /dev/zero | tr '\\0' x; wait")
	start := time.Now()
	err := CountJournal(context.Background(), JournalScope{}, "1h", "4..4", func([]byte) {})
	if err == nil || errors.Is(err, ErrJournalCountBudget) {
		t.Fatalf("err = %v, want a scan error that stops journalctl", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("CountJournal took %v after journalctl was stopped", took)
	}
}

func TestRunJournalJSONMatchesOnlySafeIdentifiers(t *testing.T) {
	argsFile := fakeJournalctl(t, "")
	if _, err := RunJournalJSON(context.Background(), 150, "10m", "kea-dhcp4", "vyview-tree-a76d5895932f"); err != nil {
		t.Fatal(err)
	}

	if args := readArgs(t, argsFile); args != "-o json --no-pager -n 150 --since -10m SYSLOG_IDENTIFIER=kea-dhcp4 SYSLOG_IDENTIFIER=vyview-tree-a76d5895932f" {
		t.Fatalf("args = %q", args)
	}
	for _, bad := range []string{"", "+", "-n", "a b", "x=y", "kernel\n", strings.Repeat("a", 65)} {
		if _, err := RunJournalJSON(context.Background(), 10, "1h", bad); err == nil {
			t.Errorf("identifier %q accepted", bad)
		}
	}
	if _, err := RunJournalJSON(context.Background(), 10, "1h", make([]string, MaxJournalIdentifiers+1)...); err == nil {
		t.Error("too many identifiers accepted")
	}
}

func TestCountKernelMessagesStreamsEveryKernelMessage(t *testing.T) {
	// --grep would exit 1 on a band without a match, so counting never greps.
	argsFile := fakeJournalctl(t, "printf '[ipv4-NAM-INT-LOC-99-D]IN=eth1\\nLinux version 6.18\\n'")
	var got []string
	if err := CountKernelMessages(context.Background(), JournalScope{}, "24h", "4..4", func(m []byte) { got = append(got, string(m)) }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "[ipv4-NAM-INT-LOC-99-D]IN=eth1|Linux version 6.18" {
		t.Fatalf("lines = %v", got)
	}
	want := "-o cat --no-pager --since -24h -p 4..4 --output-fields=MESSAGE SYSLOG_IDENTIFIER=kernel"
	if args := readArgs(t, argsFile); args != want {
		t.Fatalf("args = %q\nwant  %q", args, want)
	}
}

func TestKernelFirewallMessageMatchesTheFilterGreps(t *testing.T) {
	for _, msg := range []string{
		"[ipv4-NAM-INT-LOC-99-D]IN=eth1",
		"[bri-FWD-filter-default-A]IN=br0",
		"[ipv6-NAM-bad name-1-D]IN=eth0",
		"Linux version 6.18.59-vyos",
		"[  12.3] ipv4-NAM-INT-LOC-99-D] x",
	} {
		// Counts classify in Go and pages grep in journalctl; both must agree.
		firewall := regexp.MustCompile(firewallLogGrep).MatchString(msg)
		if got := KernelFirewallMessage([]byte(msg)); got != firewall {
			t.Errorf("KernelFirewallMessage(%q) = %v, want %v", msg, got, firewall)
		}
	}
}

func TestRunJournalPageTreatsAnUnmatchedFilterAsEmpty(t *testing.T) {
	// journalctl --grep exits 1 with no output when nothing matches.
	fakeJournalctl(t, "exit 1")
	out, err := RunJournalPage(context.Background(), JournalScope{}, 101, "24h", 7, "", false, KernelNoFirewall, KernelIdentifier)
	if err != nil || len(out) != 0 {
		t.Fatalf("unmatched filter = %q, %v; want no entries", out, err)
	}

	fakeJournalctl(t, "echo 'Bad pattern' >&2; exit 1")
	if _, err := RunJournalPage(context.Background(), JournalScope{}, 101, "24h", 7, "", false, KernelNoFirewall, KernelIdentifier); err == nil {
		t.Fatal("a journalctl error with a message was treated as no entries")
	}
	fakeJournalctl(t, "exit 1")
	if _, err := RunJournalPage(context.Background(), JournalScope{}, 101, "24h", 7, "", false, KernelAll); err == nil {
		t.Fatal("exit 1 without --grep was treated as no entries")
	}
}

func TestRunJournalPageSplitsKernelFirewallLines(t *testing.T) {
	argsFile := fakeJournalctl(t, "")
	const fields = "-o json --no-pager -n 101 --output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_SYSTEMD_UNIT,_COMM "
	for _, tc := range []struct {
		filter KernelFilter
		ids    []string
		want   string
	}{
		{KernelFirewallOnly, []string{KernelIdentifier}, fields + `--grep=^\[(ipv4|ipv6|bri)-[A-Z]{3}- --since -1h SYSLOG_IDENTIFIER=kernel`},
		// Other sources never start a message with a firewall prefix, so the
		// exclusion can apply to the whole query.
		{KernelNoFirewall, []string{"sshd", KernelIdentifier}, fields + `--grep=^(?!\[(ipv4|ipv6|bri)-[A-Z]{3}-) --since -1h SYSLOG_IDENTIFIER=sshd SYSLOG_IDENTIFIER=kernel`},
	} {
		if _, err := RunJournalPage(context.Background(), JournalScope{}, 101, "1h", 7, "", false, tc.filter, tc.ids...); err != nil {
			t.Fatal(err)
		}
		if args := readArgs(t, argsFile); args != tc.want {
			t.Errorf("args = %q\nwant  %q", args, tc.want)
		}
	}
	for _, ids := range [][]string{nil, {"sshd"}, {KernelIdentifier, "sshd"}} {
		if _, err := RunJournalPage(context.Background(), JournalScope{}, 10, "1h", 7, "", false, KernelFirewallOnly, ids...); err == nil {
			t.Errorf("firewall-only page accepted sources %v", ids)
		}
	}
	if _, err := RunJournalPage(context.Background(), JournalScope{}, 10, "1h", 7, "", false, KernelFilter(9), KernelIdentifier); err == nil {
		t.Error("unknown kernel filter accepted")
	}
}

func TestRunJournalPageFiltersBeforePaging(t *testing.T) {
	argsFile := fakeJournalctl(t, "")
	_, err := RunJournalPage(context.Background(), JournalScope{}, 101, "1h", 0, "s=abc;i=12", true, KernelAll, "kernel")
	if err != nil {
		t.Fatal(err)
	}
	if args := readArgs(t, argsFile); args != "-o json --no-pager -n 101 --output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_SYSTEMD_UNIT,_COMM -p 0 --after-cursor=s=abc;i=12 --reverse --since -1h SYSLOG_IDENTIFIER=kernel" {
		t.Fatalf("args = %q", args)
	}
}

func TestArchivedJournalScopeEndsAtTheImageLastEntry(t *testing.T) {
	dir, ok := ImageJournalDir("2026.09.01-0034-rolling")
	if !ok || dir != ImageRoot+"/2026.09.01-0034-rolling/rw/var/log/journal" {
		t.Fatalf("ImageJournalDir = %q, %v", dir, ok)
	}
	end := time.Unix(1_790_000_000, 0)
	scope := JournalScope{Dir: dir, End: end}

	argsFile := fakeJournalctl(t, "")
	if _, err := RunJournalPage(context.Background(), scope, 101, "1h", 7, "", false, KernelAll); err != nil {
		t.Fatal(err)
	}
	want := "-o json --no-pager -n 101 --output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_SYSTEMD_UNIT,_COMM -D " + dir + " --since @1789996400 --until @1790000001"
	if args := readArgs(t, argsFile); args != want {
		t.Fatalf("args = %q\nwant  %q", args, want)
	}
	if err := CountJournal(context.Background(), scope, "7d", "4..4", func([]byte) {}); err != nil {
		t.Fatal(err)
	}
	want = "-o cat --no-pager -D " + dir + " --since @1789395200 --until @1790000001 -p 4..4 --output-fields=SYSLOG_IDENTIFIER"
	if args := readArgs(t, argsFile); args != want {
		t.Fatalf("count args = %q\nwant  %q", args, want)
	}

	for _, bad := range []JournalScope{
		{Dir: dir},
		{Dir: "/var/log/journal", End: end},
		{Dir: ImageRoot + "/../etc/rw/var/log/journal", End: end},
		{Dir: ImageRoot + "/-D/rw/var/log/journal", End: end},
		{End: end},
	} {
		if _, err := RunJournalPage(context.Background(), bad, 10, "1h", 7, "", false, KernelAll); err == nil {
			t.Errorf("scope %+v accepted", bad)
		}
	}
	for _, bad := range []string{"", ".", "..", "-D", "a/b", "a b", strings.Repeat("a", 65)} {
		if _, ok := ImageJournalDir(bad); ok {
			t.Errorf("image %q accepted", bad)
		}
	}
}

func TestJournalEndReadsTheLastEntryTime(t *testing.T) {
	dir, _ := ImageJournalDir("y")
	argsFile := fakeJournalctl(t, `printf '{"__REALTIME_TIMESTAMP":"1790000000123456","MESSAGE":"Journal stopped"}\n'`)
	end, err := JournalEnd(context.Background(), dir)
	if err != nil || !end.Equal(time.UnixMicro(1_790_000_000_123_456)) {
		t.Fatalf("JournalEnd = %v, %v", end, err)
	}
	if args := readArgs(t, argsFile); args != "-q -o json --no-pager -n 1 --output-fields=MESSAGE -D "+dir {
		t.Fatalf("args = %q", args)
	}
	fakeJournalctl(t, "")
	if _, err := JournalEnd(context.Background(), dir); err == nil {
		t.Fatal("an empty journal has no end")
	}
	if _, err := JournalEnd(context.Background(), "/var/log/journal"); err == nil {
		t.Fatal("JournalEnd read a directory outside the image root")
	}
}

// An entry that scrolled off the newest page is shown by reading back from it, itself included.
func TestRunJournalPageFromStartsAtTheCursor(t *testing.T) {
	argsFile := fakeJournalctl(t, "")
	if _, err := RunJournalPageFrom(context.Background(), JournalScope{}, 101, "1h", 7, "s=abc;i=12", KernelAll); err != nil {
		t.Fatal(err)
	}
	if args := readArgs(t, argsFile); args != "-o json --no-pager -n 101 --output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_SYSTEMD_UNIT,_COMM --cursor=s=abc;i=12 --reverse --since -1h" {
		t.Fatalf("args = %q", args)
	}
	if _, err := RunJournalPageFrom(context.Background(), JournalScope{}, 101, "1h", 7, "--boot", KernelAll); err == nil {
		t.Fatal("an option is not a cursor")
	}
}
