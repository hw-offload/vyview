package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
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
