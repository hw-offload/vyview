package tooling

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runInstaller runs scripts/install.sh with id and systemctl stubbed on PATH,
// so the test needs neither root nor systemd. systemctl calls are appended to
// the returned log file.
func runInstaller(t *testing.T, active bool, args ...string) (string, string, error) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	stubs := t.TempDir()
	calls := filepath.Join(stubs, "systemctl.log")
	activeExit := "1"
	if active {
		activeExit = "0"
	}
	writeStub(t, filepath.Join(stubs, "id"), "#!/bin/sh\necho 0\n")
	writeStub(t, filepath.Join(stubs, "systemctl"), "#!/bin/sh\necho \"$*\" >>"+calls+"\ncase \"$1\" in is-active) exit "+activeExit+";; esac\nexit 0\n")
	cmd := exec.Command("bash", append([]string{filepath.Join(root, "scripts", "install.sh")}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+stubs+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	log, _ := os.ReadFile(calls)
	return string(out), string(log), err
}

func writeStub(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestInstallerAcceptsAppleProvider(t *testing.T) {
	stubs := t.TempDir()
	writeStub(t, filepath.Join(stubs, "id"), "#!/bin/sh\necho 1\n")
	for _, list := range []string{"apple", "ookla,fast,mlab,cloudflare,fastly,apple"} {
		cmd := exec.Command("bash", "../../scripts/install.sh", "--speedtest", "--speedtest-providers", list)
		cmd.Env = append(os.Environ(), "PATH="+stubs+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "Please run as root") {
			t.Fatalf("provider validation rejected %q before the root check: %v\n%s", list, err, out)
		}
	}
}

func TestInstallerSpeedtestOptionsImplySpeedtest(t *testing.T) {
	stubs := t.TempDir()
	writeStub(t, filepath.Join(stubs, "id"), "#!/bin/sh\necho 1\n")
	cases := []struct {
		name string
		env  []string
		args []string
	}{
		{
			name: "providers and interval without --speedtest",
			args: []string{"--version", "v0.1.16", "--speedtest-providers", "ookla,fast,fastly,apple,cloudflare", "--speedtest-interval", "1h"},
		},
		{
			name: "providers only",
			args: []string{"--speedtest-providers", "ookla"},
		},
		{
			name: "interval only",
			args: []string{"--speedtest-interval", "6h"},
		},
		{
			name: "providers env var",
			env:  []string{"VYVIEW_SPEEDTEST_PROVIDERS=ookla"},
		},
		{
			name: "cli --speedtest overrides VYVIEW_SPEEDTEST=0",
			env:  []string{"VYVIEW_SPEEDTEST=0"},
			args: []string{"--speedtest", "--speedtest-providers", "ookla"},
		},
		{
			name: "--speedtest after --no-speedtest wins",
			args: []string{"--no-speedtest", "--speedtest", "--speedtest-providers", "ookla"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("bash", append([]string{"../../scripts/install.sh"}, tc.args...)...)
			cmd.Env = append(os.Environ(), "PATH="+stubs+":"+os.Getenv("PATH"))
			cmd.Env = append(cmd.Env, tc.env...)
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "Please run as root") {
				t.Fatalf("expected validation to pass to root check, got err=%v\n%s", err, out)
			}
		})
	}
}

func TestInstallerSpeedtestOptionsRejectExplicitNoSpeedtest(t *testing.T) {
	stubs := t.TempDir()
	writeStub(t, filepath.Join(stubs, "id"), "#!/bin/sh\necho 1\n")
	cases := []struct {
		name string
		env  []string
		args []string
	}{
		{
			name: "--no-speedtest before --speedtest-providers",
			args: []string{"--no-speedtest", "--speedtest-providers", "ookla"},
		},
		{
			name: "--no-speedtest after --speedtest-providers",
			args: []string{"--speedtest-providers", "ookla", "--no-speedtest"},
		},
		{
			name: "--no-speedtest with --speedtest-interval",
			args: []string{"--no-speedtest", "--speedtest-interval", "1h"},
		},
		{
			name: "VYVIEW_SPEEDTEST=0 with --speedtest-providers",
			env:  []string{"VYVIEW_SPEEDTEST=0"},
			args: []string{"--speedtest-providers", "ookla"},
		},
		{
			name: "VYVIEW_SPEEDTEST=0 with --speedtest-interval",
			env:  []string{"VYVIEW_SPEEDTEST=0"},
			args: []string{"--speedtest-interval", "1h"},
		},
		{
			name: "VYVIEW_SPEEDTEST=0 with VYVIEW_SPEEDTEST_PROVIDERS",
			env:  []string{"VYVIEW_SPEEDTEST=0", "VYVIEW_SPEEDTEST_PROVIDERS=ookla"},
		},
		{
			name: "--no-speedtest after --speedtest wins",
			args: []string{"--speedtest", "--no-speedtest", "--speedtest-providers", "ookla"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("bash", append([]string{"../../scripts/install.sh"}, tc.args...)...)
			cmd.Env = append(os.Environ(), "PATH="+stubs+":"+os.Getenv("PATH"))
			cmd.Env = append(cmd.Env, tc.env...)
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "cannot be combined with --no-speedtest") {
				t.Fatalf("expected conflict error, got err=%v\n%s", err, out)
			}
		})
	}
}

func TestInstallerResetDataMovesRingAsideAndRestarts(t *testing.T) {
	ddir := t.TempDir()
	ring := filepath.Join(ddir, "vyview.ring")
	if err := os.WriteFile(ring, []byte("old history"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, calls, err := runInstaller(t, true, "--reset-data", "--data-dir", ddir)
	if err != nil {
		t.Fatalf("reset: %v\n%s", err, out)
	}
	if _, err := os.Stat(ring); !os.IsNotExist(err) {
		t.Fatalf("ring still present after reset: %v", err)
	}
	backups, _ := filepath.Glob(ring + ".*.bak")
	if len(backups) != 1 {
		t.Fatalf("backups = %v, want one", backups)
	}
	if b, _ := os.ReadFile(backups[0]); string(b) != "old history" {
		t.Fatalf("backup content = %q", b)
	}
	if !strings.Contains(calls, "stop vyview.service\n") || !strings.Contains(calls, "start vyview.service\n") {
		t.Fatalf("systemctl calls = %q, want stop and start of vyview.service", calls)
	}
	for _, unit := range []string{"vyview-probe", "vyview-podman", "enable", "disable"} {
		if strings.Contains(calls, unit) {
			t.Fatalf("reset touched %q: %q", unit, calls)
		}
	}
}

func TestInstallerResetDataLeavesStoppedServiceStopped(t *testing.T) {
	ddir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ddir, "vyview.ring"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, calls, err := runInstaller(t, false, "--reset-data", "--data-dir", ddir)
	if err != nil {
		t.Fatalf("reset: %v\n%s", err, out)
	}
	if strings.Contains(calls, "start vyview.service") {
		t.Fatalf("started a stopped service: %q", calls)
	}
}

func TestInstallerResetDataRejectsMissingRingAndUninstall(t *testing.T) {
	ddir := t.TempDir()
	if out, calls, err := runInstaller(t, true, "--reset-data", "--data-dir", ddir); err == nil || calls != "" {
		t.Fatalf("missing ring: err=%v calls=%q\n%s", err, calls, out)
	}
	if out, calls, err := runInstaller(t, true, "--reset-data", "--uninstall", "--data-dir", ddir); err == nil || calls != "" {
		t.Fatalf("with --uninstall: err=%v calls=%q\n%s", err, calls, out)
	}
}

func TestInstallerResetDataRefusesRingHeldOpenByAnotherProcess(t *testing.T) {
	ddir := t.TempDir()
	ring := filepath.Join(ddir, "vyview.ring")
	if err := os.WriteFile(ring, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(ring)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	holder := exec.Command("sleep", "30")
	holder.ExtraFiles = []*os.File{f}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })

	out, _, err := runInstaller(t, false, "--reset-data", "--data-dir", ddir)
	if err == nil || !strings.Contains(out, "still open") {
		t.Fatalf("reset with ring held open: err=%v\n%s", err, out)
	}
	if _, err := os.Stat(ring); err != nil {
		t.Fatalf("ring moved although still open: %v", err)
	}
}

// Journald names a source after the executable, so a renamed or versioned
// binary would split vyview's entries across several /logs source cards.
func TestInstallerUnitsLogAsVyview(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, unit := range []string{"PODMAN_UNIT", "PROBE_UNIT", "WEB_UNIT"} {
		_, body, ok := strings.Cut(string(script), `cat > "$`+unit+`" <<EOF`)
		body, _, _ = strings.Cut(body, "\nEOF\n")
		if !ok || !strings.Contains(body, "\nSyslogIdentifier=vyview\n") {
			t.Errorf("%s does not pin SyslogIdentifier=vyview", unit)
		}
	}
}

func TestInstallerRejectsUnsafeIntervalAndDataDir(t *testing.T) {
	for _, args := range [][]string{
		{"--interval", "1s;id"},
		{"--data-dir", "/tmp/bad dir"},
		{"--data-dir", "relative/path"},
	} {
		out, _, err := runInstaller(t, false, args...)
		if err == nil {
			t.Errorf("installer accepted unsafe args %v:\n%s", args, out)
		}
	}
}

func TestInstallerHardeningContracts(t *testing.T) {
	scriptBytes, err := os.ReadFile(filepath.Join("..", "..", "scripts", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(scriptBytes)
	if strings.Contains(s, "proxy_set_header Host $host;") {
		t.Error("nginx snippet uses $host instead of $http_host, breaking non-443 same-origin checks")
	}
	if strings.Contains(s, "proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;") {
		t.Error("nginx snippet uses $proxy_add_x_forwarded_for, allowing client IP spoofing")
	}
	if !strings.Contains(s, "location = /api/ai/review") {
		t.Error("nginx snippet lacks dedicated timeout location for /api/ai/review")
	}
	if strings.Contains(s, `run_user="root"`) {
		t.Error("installer silently falls back to User=root for vyview.service")
	}
	if strings.Contains(s, `skipping checksum verification`) {
		t.Error("installer fails open on missing SHA256SUMS entries")
	}
	if strings.Contains(s, `RuntimeDirectoryMode=0755`) {
		t.Error("vyview-web runtime directory is world-traversable (0755)")
	}
}
