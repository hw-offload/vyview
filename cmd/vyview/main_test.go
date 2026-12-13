package main

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("VYVIEW_TEST_RUN_MAIN") == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// Linked libraries (M-Lab locate and anonymize) register flags on the global
// flag set in init; vyview's command line must not expose them.
func TestHelpListsOnlyVyviewFlags(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-h")
	cmd.Env = append(os.Environ(), "VYVIEW_TEST_RUN_MAIN=1")
	out, _ := cmd.CombinedOutput()
	help := string(out)
	for _, want := range []string{"-speedtest", "-speedtest-providers", "-update-url"} {
		if !strings.Contains(help, want+" ") && !strings.Contains(help, want+"\n") {
			t.Errorf("help is missing %s:\n%s", want, help)
		}
	}
	for _, foreign := range []string{"locate.url", "anonymize.ip", "test.v"} {
		if strings.Contains(help, foreign) {
			t.Errorf("help exposes foreign flag %s:\n%s", foreign, help)
		}
	}
}

// Speed tests are on unless turned off; each run then waits for an internet connection.
func TestLiveModeSchedulesSpeedTestsByDefault(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("live mode samples Linux netlink and /proc")
	}
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{nil, "WAN speed tests: ookla,fast,fastly,cloudflare,mlab,waveform every 1h0m0s, first run in 5m0s; each run waits for an internet connection"},
		{[]string{"-speedtest=false"}, "WAN speed tests: off (-speedtest=false)"},
		{[]string{"-speedtest-interval", "0"}, "WAN speed tests: off (-speedtest-interval 0)"},
	} {
		if got := liveStartupLog(t, tc.flags...); !strings.Contains(got, tc.want) {
			t.Errorf("live mode with %q: log lacks %q:\n%s", tc.flags, tc.want, got)
		}
	}
}

// liveStartupLog starts live mode on a loopback port and returns its log up to the listening line.
func liveStartupLog(t *testing.T, flags ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := append([]string{"-mode", "live", "-addr", "127.0.0.1:0", "-auth", "off", "-data-path", "none",
		"-probe-sock", "none", "-update-url", "none"}, flags...)
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Env = append(os.Environ(), "VYVIEW_TEST_RUN_MAIN=1")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var log strings.Builder
	for sc := bufio.NewScanner(stderr); sc.Scan(); {
		log.WriteString(sc.Text() + "\n")
		if strings.Contains(sc.Text(), "Live read-only telemetry") {
			break
		}
	}
	return log.String()
}
