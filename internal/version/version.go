// Package version holds the vyview release version shown in the UI.
package version

// Version is set at build time with
// -ldflags "-X github.com/mihakralj/vyview/internal/version.Version=<tag>".
// Builds without it, including builds from an exported tree, report "dev".
var Version = "dev"
