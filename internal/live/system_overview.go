package live

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/demo"
	"github.com/hw-offload/vyview/internal/probe"
	"github.com/hw-offload/vyview/internal/ring"
	"github.com/hw-offload/vyview/internal/system"
)

func (p *Provider) systemOverview(ctx context.Context, snap ring.Snapshot, hasSnap bool) demo.Page {
	page := systemComponentPage("/system", "System", "Router health at a glance. Open a component for details.", "System telemetry")
	if snap.System.Hostname != "" {
		page.Description += " " + snap.System.Hostname + "."
	}
	if hasSnap {
		page.Source += " · " + snap.Timestamp.UTC().Format(time.TimeOnly) + " UTC"
	}
	sec := &page.Sections[0]
	add := func(id, title, status, value, detail string) *demo.Record {
		sec.Records = append(sec.Records, demo.Record{
			ID: id, Name: title, Status: status, Related: "/system/" + id, Values: []string{value, detail},
		})
		return &sec.Records[len(sec.Records)-1]
	}
	labels := map[string]string{"critical": "Critical", "warning": "Warning", "ok": "Healthy"}
	addVital := func(id, title string, v demo.Vital) {
		label := labels[v.Status]
		if label == "" {
			label = "Measured"
		}
		add(id, title, label, v.Value, v.Detail)
	}

	s := snap.System
	if s.Load != nil {
		load := *s.Load
		cpus := s.CPUInfo.LogicalCPUs
		if cpus == 0 {
			cpus = len(snap.CPUCores)
		}
		r := add("cpu", "CPU", cpuLoadState(load[0], cpus),
			fmt.Sprintf("%.2f / %.2f / %.2f", load[0], load[1], load[2]), "1 / 5 / 15 minutes")
		r.SummaryLabel = "Load average"
	}
	if snap.HasCPU {
		page.ResourceCharts = append(page.ResourceCharts, demo.Series{Title: "CPU activity over time", Unit: "%", Metric: "sys:cpu", Mode: "line"})
	}
	if systemMemoryAvailable(snap) {
		page.ResourceCharts = append(page.ResourceCharts, demo.Series{Title: "Memory use over time", Unit: "%", Metric: "sys:mem:used_pct", Mode: "line"})
	}
	for _, v := range systemVitals(snap, nil) {
		switch v.ID {
		case demo.CardCPU:
			if s.Load == nil {
				addVital("cpu", "CPU", v)
			}
		case demo.CardMemory:
			addVital("memory", "Memory", v)
		}
	}
	storage := add("storage", "Storage", "", "", "No mounted block filesystems reported")
	storage.SummaryRows = mountedStorageReadings(p.ConfigRoot, s.Devices)
	if systemOSAvailable(snap) {
		os := add("os", "OS", "", "", "")
		if s.OSPrettyName != "" {
			label, value := "OS", s.OSPrettyName
			if s.IsVyOS {
				label, value = "VyOS", strings.TrimPrefix(value, "VyOS ")
			}
			os.SummaryRows = append(os.SummaryRows, demo.SummaryReading{Label: label, Value: value})
		}
		if s.Kernel != "" {
			os.SummaryRows = append(os.SummaryRows, demo.SummaryReading{Label: "Kernel", Value: s.Kernel})
		}
		if s.UptimeSeconds != nil {
			os.SummaryRows = append(os.SummaryRows, demo.SummaryReading{Label: "Uptime", Value: system.FormatUptime(*s.UptimeSeconds)})
		}
	}
	if systemThermalsAvailable(snap) {
		if avg, ok := p.store.ThermalAverages(snap.Timestamp); ok && len(s.Thermals) > 0 {
			status := "Measured"
			for _, sensor := range s.Thermals {
				if current := thermalStatus(sensor); systemStatusRank(current) > systemStatusRank(status) {
					status = current
				}
			}
			r := add("thermals", "Thermals", status, "", "1 / 5 / 15 minutes")
			r.SummaryLabel, r.ThermalAveragesC = "Temp average", &avg
		} else {
			add("thermals", "Thermals", "", "", "No recent temperature readings")
		}
	}
	if p.offloadAvailable(ctx, false) || len(p.dataplanePage(ctx, snap, hasSnap).Sections) > 0 {
		add("offload", "Offload", "Info", "Forwarding paths", "See available acceleration and kernel counters")
	} else if len(s.CryptoEngines) > 0 {
		add("offload", "Offload", "Info", "Crypto engines", "See registered kernel crypto drivers")
	}
	slices.SortStableFunc(sec.Records, func(a, b demo.Record) int {
		return systemStatusRank(b.Status) - systemStatusRank(a.Status)
	})
	return page
}

func cpuLoadState(oneMinute float64, cpus int) string {
	if cpus <= 0 {
		return "Measured"
	}
	switch load := oneMinute / float64(cpus); {
	case load >= 1:
		return "Full-tilt"
	case load >= 0.8:
		return "Hot"
	case load >= 0.5:
		return "Warm"
	default:
		return "Idle"
	}
}

func mountedStorageReadings(root fs.FS, devices []system.BlockDevice) []demo.SummaryReading {
	if root == nil || len(devices) == 0 {
		return nil
	}
	raw, err := fs.ReadFile(root, "proc/self/mountinfo")
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("system storage: read mountinfo: %v", err)
		}
		return nil
	}
	names := make(map[string]string)
	for _, disk := range devices {
		names[disk.Name] = disk.Name
		for _, part := range disk.Partitions {
			names[part.Name] = disk.Name + ":" + part.Name
		}
	}
	mounts := make(map[string]string)
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for line := range strings.SplitSeq(string(raw), "\n") {
		before, after, ok := strings.Cut(line, " - ")
		fields, source := strings.Fields(before), strings.Fields(after)
		if !ok || len(fields) < 6 || len(source) < 3 || source[0] == "squashfs" {
			continue
		}
		label := names[path.Base(source[1])]
		if !strings.HasPrefix(source[1], "/dev/") {
			continue
		}
		if label == "" && !strings.Contains(fields[2], "/") {
			// Resolve aliases such as /dev/root by the mount's actual device number.
			if uevent, err := fs.ReadFile(root, "sys/dev/block/"+fields[2]+"/uevent"); err == nil {
				for entry := range strings.SplitSeq(string(uevent), "\n") {
					if name, ok := strings.CutPrefix(entry, "DEVNAME="); ok {
						label = names[name]
						break
					}
				}
			}
		}
		if label == "" {
			continue
		}
		if _, exists := mounts[label]; !exists || fields[3] == "/" {
			mounts[label] = unescape.Replace(fields[4])
		}
	}
	var rows []demo.SummaryReading
	for label, mount := range mounts {
		if usage := readDisks([]string{mount}); len(usage) != 0 {
			d := usage[0]
			rows = append(rows, demo.SummaryReading{
				Label: label, Value: fmt.Sprintf("%.0f%% full", d.pct()),
				Detail: d.capacityDetail(func(n uint64) string { return formatCompactPrecision(n, 2) }),
			})
		}
	}
	slices.SortFunc(rows, func(a, b demo.SummaryReading) int { return strings.Compare(a.Label, b.Label) })
	return rows
}

func systemStatusRank(status string) int {
	switch status {
	case "Critical":
		return 3
	case "Warning", "Full-tilt":
		return 2
	case "Hot":
		return 1
	default:
		return 0
	}
}

func (p *Provider) systemOffloadPage(ctx context.Context, snap ring.Snapshot, hasSnap bool) (demo.Page, error) {
	var page demo.Page
	if p.offloadAvailable(ctx, true) {
		page = p.offloadPage(ctx, snap, hasSnap, true)
	}
	if len(page.Sections) == 0 {
		page = p.dataplanePage(ctx, snap, hasSnap)
		page.Description = "Forwarding paths and kernel crypto engines, with details from the sources available on this router."
		if crypto := offloadCrypto(snap.System.CryptoEngines, probe.OffloadSnapshot{}, probe.OffloadSnapshot{}, 0); len(crypto.Records) > 0 {
			page.Sections = append(page.Sections, crypto)
		}
	}
	if len(page.Sections) == 0 {
		return demo.Page{}, demo.ErrNotFound
	}
	page.Path, page.Title = "/system/offload", "Offload"
	return page, nil
}
