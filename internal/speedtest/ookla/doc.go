// Package ookla implements an independent, unofficial client for the native
// command and measurement behavior recovered from Ookla CLI 1.2.0.84.
//
// Compatibility is intentionally version-scoped. The command transform is an
// interoperability mechanism, not a secure construction for new protocols.
package ookla

const (
	nativeProfile = "ookla-cli-1.2.0.84-native"
	nativeVersion = "1.2.0.84"
	nativeBuild   = "1.ea6b6773cf"
	configURL     = "https://cli.speedtest.net/api/cli/config"

	maxCommandFrame = 64 << 10
	maxConfigBody   = 204800
	maxTransferSize = int64(1 << 40)
)
