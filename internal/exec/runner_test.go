package exec

import (
	"bytes"
	"context"
	"io"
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

func TestRunNetspeedRejectsUnsafeInvocations(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		bin  string
		args []string
	}{
		{"netspeed", []string{"ookla"}},
		{"/usr/local/bin/netspeed", nil},
		{"/usr/local/bin/netspeed", []string{"--help"}},
		{"/usr/local/bin/netspeed", []string{"ookla", "--format", "json;reboot"}},
		{"/usr/local/bin/netspeed", []string{"ookla", "--out", "/tmp/x"}},
	} {
		if err := RunNetspeed(ctx, tc.bin, tc.args, io.Discard); err == nil || !strings.Contains(err.Error(), "netspeed") {
			t.Errorf("RunNetspeed(%q, %q) = %v, want rejection", tc.bin, tc.args, err)
		}
	}
}

// netspeed shares the dashboard's cgroup: it must run with a Go soft memory limit
// (waveform's heap otherwise grows to ~250 MB of garbage on a 20 MB live set), and
// under memory pressure the kernel must pick it, never the dashboard.
func TestRunNetspeedBoundsChildMemory(t *testing.T) {
	if _, err := os.Stat("/proc/self/oom_score_adj"); err != nil {
		t.Skip("no /proc oom_score_adj")
	}
	bin := filepath.Join(t.TempDir(), "netspeed")
	script := "#!/bin/sh\ni=0\nwhile [ \"$(cat /proc/$$/oom_score_adj)\" != 1000 ] && [ $i -lt 200 ]; do sleep 0.01; i=$((i+1)); done\necho \"$(cat /proc/$$/oom_score_adj) $GOMEMLIMIT\" >&2\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if err := RunNetspeed(context.Background(), bin, []string{"ookla"}, &stderr); err != nil {
		t.Fatalf("RunNetspeed: %v (stderr %q)", err, stderr.String())
	}
	if got := strings.TrimSpace(stderr.String()); got != "1000 64MiB" {
		t.Fatalf("child oom_score_adj and GOMEMLIMIT = %q, want \"1000 64MiB\"", got)
	}
}
