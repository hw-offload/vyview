package exec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestRunEthtoolRejectsUnsafeInterface(t *testing.T) {
	for _, bad := range []string{"", "-v", "eth0;id", "../eth0", "eth0 eth1", "waytoolonginterfacename"} {
		if _, err := RunEthtoolModule(context.Background(), bad); err == nil {
			t.Errorf("expected error for unsafe interface %q", bad)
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

func TestCountJournalStreamsOneExactBand(t *testing.T) {
	argsFile := fakeJournalctl(t, "printf 'kernel\\nsshd\\nkernel\\n'")
	var got []string
	if err := CountJournal(context.Background(), "7d", "4..4", func(id []byte) { got = append(got, string(id)) }); err != nil {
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
		if err := CountJournal(context.Background(), tc[0], tc[1], func([]byte) {}); err == nil {
			t.Errorf("CountJournal(%q, %q) accepted", tc[0], tc[1])
		}
	}
}

func TestCountJournalFailsOnOverlongLine(t *testing.T) {
	fakeJournalctl(t, "head -c 9000 /dev/zero | tr '\\0' x; yes kernel")
	err := CountJournal(context.Background(), "1h", "4..4", func([]byte) {})
	if err == nil || errors.Is(err, ErrJournalCountBudget) {
		t.Fatalf("err = %v, want a scan error that stops journalctl", err)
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
