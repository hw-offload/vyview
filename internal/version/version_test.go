package version

import "testing"

// Builds without -ldflags, such as go test and go run, report "dev".
func TestDefaultVersion(t *testing.T) {
	if Version != "dev" {
		t.Fatalf("Version = %q, want dev", Version)
	}
}
