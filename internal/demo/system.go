package demo

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

func (v *PageView) prepareSystemEvidence(query url.Values, link func(string, ...string) string) {
	switch v.Path {
	case "/system/cpu", "/system/memory", "/system/storage", "/system/os", "/system/thermals":
		v.SystemEvidence = true
	default:
		return
	}
	groups := make(map[string]int)
	for _, record := range v.Records {
		name := systemEvidenceGroup(v.Path, record.ID, record.Category)
		if record.Status == "Warning" || record.Status == "Critical" {
			name = "Needs attention"
		}
		index, ok := groups[name]
		if !ok {
			index = len(v.SystemGroups)
			groups[name] = index
			v.SystemGroups = append(v.SystemGroups, RecordGroup{Name: name})
		}
		v.SystemGroups[index].Records = append(v.SystemGroups[index].Records, record)
	}
	if index, ok := groups["Needs attention"]; ok && index > 0 {
		attention := v.SystemGroups[index]
		copy(v.SystemGroups[1:index+1], v.SystemGroups[:index])
		v.SystemGroups[0] = attention
	}
	if len(v.SystemGroups) > 0 && v.SystemGroups[0].Name == "Needs attention" {
		slices.SortStableFunc(v.SystemGroups[0].Records, func(a, b RecordView) int {
			return strings.Compare(a.Status, b.Status)
		})
	}
	if v.Path != "/system/storage" {
		return
	}
	var devices []string
	for _, chart := range v.ResourceCharts {
		if device, ok := strings.CutPrefix(chart.Metric, "sys:disk:"); ok {
			devices = append(devices, device)
		}
	}
	if len(devices) < 2 {
		return
	}
	device := query.Get("disk")
	if !slices.Contains(devices, device) {
		device = devices[0]
	}
	for _, name := range devices {
		v.SystemDisks = append(v.SystemDisks, NavItem{Title: name, Current: name == device, Href: link(v.Path, "disk", name)})
	}
	v.ResourceCharts = slices.DeleteFunc(slices.Clone(v.ResourceCharts), func(chart Series) bool {
		return chart.Metric != "sys:disk:"+device && chart.Metric != "sys:disk-busy:"+device
	})
}

func systemEvidenceGroup(path, id, category string) string {
	switch path {
	case "/system/cpu":
		switch {
		case strings.HasPrefix(id, "core"), strings.HasPrefix(id, "mode-"):
			return "Core and CPU time"
		case id == "cpu", id == "load", id == "tasks", id == "cpu-pressure", id == "run-queue", id == "blocked-tasks":
			return "Scheduling and pressure"
		default:
			return "Topology and frequency"
		}
	case "/system/memory":
		switch {
		case strings.HasPrefix(id, "memory-pressure-"), id == "oom-kills", id == "reclaim-rate",
			id == "fault-rate", id == "major-faults", id == "swap-activity", strings.HasPrefix(id, "swap-"):
			return "Pressure, faults and reclaim"
		default:
			return "Capacity and composition"
		}
	case "/system/storage":
		switch {
		case id == "vyview-ring", id == "ring", strings.HasPrefix(id, "wear-"), id == "emmc":
			return "Flash wear and history integrity"
		case strings.HasPrefix(id, "device-io-"):
			return "Block I/O"
		case strings.HasPrefix(id, "device-"), strings.HasPrefix(id, "partition-"):
			return "Devices and partitions"
		default:
			return "Filesystem headroom"
		}
	case "/system/os":
		if category != "" {
			return category
		}
		switch {
		case strings.HasPrefix(id, "image-"), id == "os-release", id == "debian", id == "kernel", id == "running-image", id == "uptime":
			return "Operating system & boot"
		case id == "kernel-taint", id == "kdump":
			return "Kernel state"
		case strings.HasPrefix(id, "module-"):
			return "Loaded modules"
		default:
			return "Linux runtime & tools"
		}
	case "/system/thermals":
		switch {
		case strings.HasPrefix(id, "power-"), strings.HasPrefix(id, "idle-state-"):
			return "Power and idle residency"
		default:
			return "Sensors, cooling and limits"
		}
	default:
		return "Running system"
	}
}

func (r RecordView) SystemTemperature(fahrenheit bool) string {
	if r.ThermalAveragesC == nil {
		return ""
	}
	temps := *r.ThermalAveragesC
	unit := "°C"
	if fahrenheit {
		unit = "°F"
		for i := range temps {
			temps[i] = temps[i]*9/5 + 32
		}
	}
	return fmt.Sprintf("%.0f %s / %.0f %s / %.0f %s", temps[0], unit, temps[1], unit, temps[2], unit)
}

func (r RecordView) SystemTone() string {
	switch r.Status {
	case "Warning", "Hot":
		return "warning"
	case "Critical", "Full-tilt":
		return "critical"
	case "Healthy", "OK", "Running", "Idle":
		return "ok"
	default:
		return "info"
	}
}
