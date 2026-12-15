package demo

import (
	"fmt"
	"strings"
)

type InterfaceAddress struct {
	CIDR  string
	Scope string // "IPv4", "IPv6 GUA", "IPv6 ULA", "IPv6 LLA", "IPv6"
	Peer  string // optional P2P remote peer, e.g. "10.99.50.1/32"
	Meta  string // optional quiet tag, e.g. "DHCP · 22h"
}

type PhysicalPort struct {
	Name, Connector, Speed, Status, SL, Description, Href string
	Children                                              []string
	Fault, Drops                                          string // error and drop counts; empty when clean
}

type InterfaceDetail struct {
	State, Mode, Driver, MAC string
	Metrics                  []KPI
	Optics                   map[string]OpticalReading // reported thresholds by optics record ID
	Packets, Errors          []int
}

type OpticalReading struct {
	Unit                            string
	Reading, AlarmLow, WarningLow   float64
	WarningHigh, AlarmHigh, Optimum float64
}

func (v *PageView) addInterfaceSections(link func(string, ...string) string) {
	if detail := v.InterfaceDetail; detail != nil {
		v.PacketPath = sparkline(detail.Packets)
		v.ErrorPath = sparkline(detail.Errors)
	}
	for _, section := range v.Sections {
		view := InterfaceSectionView{ID: section.ID, Title: section.Title, Columns: section.Columns}
		for _, record := range section.Records {
			if v.Selected == nil && v.SelectedID == record.ID {
				v.Selected = &record
				if record.Related != "" {
					v.Related = link(record.Related)
				}
				v.Close = link(v.Path)
				if section.ID != "overview" || v.InterfaceDetail == nil {
					v.Close += "#" + section.ID
				}
			}
			path := sparkline(record.Spark)
			view.HasTrends = view.HasTrends || path != ""
			view.Records = append(view.Records, RecordView{
				Record: record, SparkPath: path, Href: link(v.Path, "sel", record.ID) + "#details",
			})
		}
		// The rich summary already displays the overview readings.
		if len(view.Records) > 0 && (section.ID != "overview" || v.InterfaceDetail == nil) {
			v.InterfaceSections = append(v.InterfaceSections, view)
		}
	}
}

func mirroredPath(values []int, ceiling int, lower bool) string {
	var path strings.Builder
	for i, value := range values {
		x := 40 + float64(i)*720/float64(len(values)-1)
		y := 110 - float64(value)*90/float64(ceiling)
		if lower {
			y = 110 + float64(value)*90/float64(ceiling)
		}
		cmd := "L"
		if i == 0 {
			cmd = "M"
		}
		fmt.Fprintf(&path, "%s %.1f %.1f ", cmd, x, y)
	}
	return strings.TrimSpace(path.String())
}

func sparkline(values []int) string {
	if len(values) < 2 {
		return ""
	}
	ceiling := 1
	for _, value := range values {
		ceiling = max(ceiling, value)
	}
	return pathForValues(values, ceiling)
}

// btopLines computes mirrored RX (above y=20) and TX (below y=20)
// SVG line and area paths on a shared scale
// inside viewBox="0 0 120 40".
func btopLines(rx, tx []int) (txLine, txArea, rxLine, rxArea string) {
	n := len(rx)
	if n == 0 || len(tx) != n {
		return "", "", "", ""
	}
	ceiling := 1
	for i := 0; i < n; i++ {
		ceiling = max(ceiling, rx[i], tx[i])
	}
	if n == 1 {
		rx = []int{rx[0], rx[0]}
		tx = []int{tx[0], tx[0]}
		n = 2
	}
	var txL, rxL strings.Builder
	for i := 0; i < n; i++ {
		x := float64(i) * 120.0 / float64(n-1)
		ty := 20 + 18*float64(tx[i])/float64(ceiling)
		ry := 20 - 18*float64(rx[i])/float64(ceiling)
		cmd := "L"
		if i == 0 {
			cmd = "M"
		}
		fmt.Fprintf(&txL, "%s %.1f %.1f ", cmd, x, ty)
		fmt.Fprintf(&rxL, "%s %.1f %.1f ", cmd, x, ry)
	}
	txLine = strings.TrimSpace(txL.String())
	rxLine = strings.TrimSpace(rxL.String())
	txArea = txLine + " L 120.0 20.0 L 0.0 20.0 Z"
	rxArea = rxLine + " L 120.0 20.0 L 0.0 20.0 Z"
	return txLine, txArea, rxLine, rxArea
}
