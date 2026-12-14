package demo

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

type Point struct {
	Label string
	RX    int
	TX    int
}

type Link struct {
	Name, Description, State, Speed, RX, TX string
	Address, SL, Parent, Fault              string
}

type KPI struct {
	Name, Value, Detail, Status string
}

type Talker struct {
	Name, Address, Received, Sent string
	ID, Flows                     string
}

type Event struct {
	At                                                       time.Time
	ID, Kind, Description, Severity, Status, Object, Related string
}

func (e Event) Time() string     { return EvidenceTime(e.At) }
func (e Event) DateTime() string { return e.At.UTC().Format(time.RFC3339) }

func EvidenceTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04:05 UTC")
}

// RecentEvents orders both the Overview and Log timeline; source IDs break timestamp ties.
func RecentEvents(events []Event, limit int) []Event {
	sort.Slice(events, func(i, j int) bool {
		if events[i].At.Equal(events[j].At) {
			return events[i].ID < events[j].ID
		}
		return events[i].At.After(events[j].At)
	})
	return events[:min(limit, len(events))]
}

type VerdictReason struct {
	Text, Object, Path, Observed string
}

type Verdict struct {
	State, Status, Detail string
	Reasons               []VerdictReason
}

type Overview struct {
	PromptHost                                          string
	Scenario, RangeID, RangeLabel                       string
	Alert                                               string
	Version, Kernel, Uptime, Refreshed, ConfigState, HA string
	Verdict                                             Verdict
	WANRX, WANTX, CheckState                            string
	WANChecks                                           []KPI
	HostSummary, HostSource, EventsEmpty                string
	RootDetails                                         map[string]string
	WANName                                             string
	WANState, WANAddress                                string
	WANPrefix, WANGateway                               string
	WANLatency, WANLoss, WANLease                       string
	Links                                               []Link
	KPIs                                                []KPI
	Talkers                                             []Talker
	Events                                              []Event
	Points                                              []Point
	HasThroughput                                       bool
	Ranges                                              []RangeOption
	RXPath, TXPath                                      string
	PeakRX, PeakTX                                      int
	ChartUnit                                           string
	ChartMax                                            int
	AxisLabels                                          [5]string
}

type RangeOption struct {
	ID, Label string
	Selected  bool
	Href      string
}

type OverviewView struct {
	Overview
	Shell         Shell
	EvidenceLinks map[string]string
	Roots         []NavItem
}

func TimelineRecords(events []Event) []Record {
	records := make([]Record, 0, len(events))
	for _, e := range events {
		records = append(records, Record{ID: e.ID, Name: e.Kind, Status: e.Severity, Detail: e.Description, Related: e.Related, Values: []string{e.Time(), e.Object, e.Description}})
	}
	return records
}

// ChartPathWithMax builds an SVG polyline path scaled to ceiling inside the overview chart viewBox.
func ChartPathWithMax(points []Point, rx bool, ceiling int) string {
	if len(points) < 2 {
		return ""
	}
	if ceiling <= 0 {
		ceiling = 1
	}
	values := make([]int, len(points))
	for i, point := range points {
		values[i] = point.TX
		if rx {
			values[i] = point.RX
		}
	}
	return mirroredPath(values, ceiling, !rx)
}

func pathForValues(values []int, ceiling int) string {
	var path strings.Builder
	for i, value := range values {
		x := 40 + float64(i)*720/float64(len(values)-1)
		y := 200 - float64(value)*180/float64(ceiling)
		if i == 0 {
			fmt.Fprintf(&path, "M %.1f %.1f", x, y)
		} else {
			fmt.Fprintf(&path, " L %.1f %.1f", x, y)
		}
	}
	return path.String()
}
