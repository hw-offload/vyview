package system

import (
	"io/fs"
	"math"
	"strconv"
	"strings"
)

// fanPIDExport is the state file of VyOS's fan-pid service for the EMC2305.
// The service can switch the controller to a tachometer range the kernel driver
// does not know, after which fanN_input reads twice the true speed. The file
// holds the corrected speeds and which fans are present.
const fanPIDExport = "run/fan-pid/floors"

// fanPIDMaxAge is how old the export may be, in seconds, before it counts as stale.
const fanPIDMaxAge = 60

// fanPIDSpeeds returns the published speed per hwmon channel ("fan1", "fan2").
// Absent fans and fans without a sample are left out. published is false when
// the kernel's own values can be trusted: no usable export, or a stale one
// written in the driver's default range.
func fanPIDSpeeds(root fs.FS) (speeds map[string]int, published bool) {
	values := map[string]string{}
	for _, line := range strings.Split(readFileString(root, fanPIDExport), "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[key] = value
		}
	}
	if values["export_version"] != "1" {
		return nil, false
	}
	uptime, _, _ := strings.Cut(readFileString(root, "proc/uptime"), " ")
	now, errNow := strconv.ParseFloat(uptime, 64)
	at, errAt := strconv.ParseFloat(values["export_updated"], 64)
	age := now - at
	if errNow != nil || errAt != nil || math.IsNaN(age) || math.IsInf(age, 0) || age > fanPIDMaxAge || age < -5 {
		return nil, values["tach_source"] == "raw-m1"
	}
	speeds = map[string]int{}
	for channel, register := range map[string]string{"fan1": "0x30", "fan2": "0x40"} {
		rpm, err := strconv.Atoi(values["rpm:"+register])
		if err == nil && rpm >= 0 && values["present:"+register] != "0" {
			speeds[channel] = rpm
		}
	}
	return speeds, true
}
