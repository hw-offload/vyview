package cloudflare

import (
	"regexp"
	"strconv"
	"strings"
)

var numericDuration = regexp.MustCompile(`^[0-9.]+$`)

// parseServerTiming returns Cloudflare handling time in milliseconds, or -1
// when unavailable. Recognized request-duration aliases take precedence over
// the cfSpeed fallback when their value exceeds the 0.01ms threshold;
// otherwise the cfSpeed sum is returned if it exceeds 0.01ms.
func parseServerTiming(headers []string) float64 {
	entries := strings.Split(strings.Join(headers, ","), ",")
	var recognized bool
	var recognizedValue float64
	var speedSum float64
	for _, entry := range entries {
		parts := strings.Split(entry, ";")
		if len(parts) < 2 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(parts[0]))
		duration := strings.TrimSpace(parts[1])
		if len(duration) < len("dur=") || !strings.EqualFold(duration[:len("dur=")], "dur=") {
			continue
		}
		raw := duration[len("dur="):]
		value := -1.0
		if numericDuration.MatchString(raw) {
			if parsed, err := strconv.ParseFloat(raw, 64); err == nil {
				value = parsed
			}
		}
		switch name {
		case "cfreqdur", "cfrequestdur", "cfreqduration", "cfrequestduration":
			if !recognized {
				recognized = true
				recognizedValue = value
			}
			continue
		}
		if strings.HasPrefix(name, "cfspeed") && lettersOnly(name[len("cfspeed"):]) && value >= 0 {
			speedSum += value
		}
	}
	if recognized && recognizedValue > 0.01 {
		return recognizedValue
	}
	if speedSum > 0.01 {
		return speedSum
	}
	return -1
}

func lettersOnly(value string) bool {
	for _, character := range value {
		if character < 'a' || character > 'z' {
			return false
		}
	}
	return true
}
