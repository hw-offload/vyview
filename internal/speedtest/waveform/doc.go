// Package waveform implements the clean-room Waveform bufferbloat measurement
// profile waveform-web-1.0.9-2026-12-09.
package waveform

const (
	// ProfileID identifies the immutable observed web behavior implemented here.
	ProfileID = "waveform-web-1.0.9-2026-12-09"
	// WebVersion is the result schema version used by the observed web client.
	WebVersion = "1.0.9"

	webBaseURL = "https://www.waveform.com/tools/bufferbloat"
)

const defaultProviderVersion = "dev"

type direction string

const (
	download direction = "download"
	upload   direction = "upload"
)

func (d direction) phaseName() string {
	if d == download {
		return "downlink"
	}
	return "uplink"
}

type latencySource string

const (
	sourceAuto       latencySource = "auto"
	sourceCloudflare latencySource = "cloudflare"
	sourceFastly     latencySource = "fastly"
)
