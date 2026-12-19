package fastly

import (
	"math"
	"strconv"
	"strings"
)

// serverTimingAppMS selects only the metric named app and its valid dur token.
// Missing, malformed, negative, and non-finite values intentionally subtract 0.
func serverTimingAppMS(header string) float64 {
	for _, metric := range splitTiming(header, ',') {
		parts := splitTiming(metric, ';')
		if strings.TrimSpace(parts[0]) != "app" {
			continue
		}
		for _, parameter := range parts[1:] {
			name, value, found := strings.Cut(parameter, "=")
			if !found {
				continue
			}
			name = strings.Trim(name, " \t")
			if !strings.EqualFold(name, "dur") {
				continue
			}
			value = strings.Trim(value, " \t")
			if strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) && len(value) >= 2 {
				value = value[1 : len(value)-1]
			}
			if !isStrictDecimal(value) {
				return 0
			}
			duration, err := strconv.ParseFloat(value, 64)
			if err != nil || duration < 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
				return 0
			}
			return duration
		}
	}
	return 0
}

func isStrictDecimal(value string) bool {
	if value == "" {
		return false
	}
	i := 0
	digits := 0
	for i < len(value) && value[i] >= '0' && value[i] <= '9' {
		i++
		digits++
	}
	if i < len(value) && value[i] == '.' {
		i++
		for i < len(value) && value[i] >= '0' && value[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(value) && (value[i] == 'e' || value[i] == 'E') {
		i++
		if i < len(value) && (value[i] == '+' || value[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(value) && value[i] >= '0' && value[i] <= '9' {
			i++
			expDigits++
		}
		if expDigits == 0 {
			return false
		}
	}
	return i == len(value)
}

func splitTiming(value string, delimiter byte) []string {
	var parts []string
	start := 0
	quoted := false
	for i := 0; i < len(value); i++ {
		switch {
		case quoted && value[i] == '\\':
			i++
		case value[i] == '"':
			quoted = !quoted
		case !quoted && value[i] == delimiter:
			parts = append(parts, value[start:i])
			start = i + 1
		}
	}
	return append(parts, value[start:])
}
