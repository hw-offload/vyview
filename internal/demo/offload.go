package demo

// OffloadView is the layout of one /system/offload view: the overview, one FDO
// port, or the extra tables below the records of a shared-hardware view.
type OffloadView struct {
	Whole     bool   // the view replaces the generic record list
	Heading   string // page heading when it is not the page title
	Lead      string
	Mode      string // mode badge of a port view
	ModeTone  string
	State     string
	StateTone string // status-icon name
	Facts     string
	Ports     []OffloadPort
	PortsNote string
	Splits    []OffloadSplit
	SplitNote string
	Tables    []OffloadTable
	Meters    []OffloadMeter
	MeterNote string
	Missing   []OffloadMissing
}

// OffloadPort is one tile of the overview: what forwards this port's traffic.
type OffloadPort struct {
	Name, Mode, Code, Detail string
	Tone                     string // kernel, fdo, vpp or unknown
	IPv4, IPv6, Running      string
	Warning                  string // configuration and running state differ
	Tab                      string // the port's own view, when it has one
	Href                     string // set by the server
}

// OffloadSplit is one hardware-vs-CPU share bar.
type OffloadSplit struct {
	Title                 string
	Known                 bool
	Pct                   float64
	HardwarePct, Hardware string
	CPUPct, CPU           string
}

// HardwareWidth and CPUWidth split a bar 1000 units wide.
func (s OffloadSplit) HardwareWidth() float64 { return min(max(s.Pct, 0), 100) * 10 }
func (s OffloadSplit) CPUWidth() float64      { return 1000 - s.HardwareWidth() }

// OffloadTable is a titled table whose rows carry their explanation.
type OffloadTable struct {
	ID, Title, Note, Empty string
	Columns                []string
	Rows                   []OffloadRow
}

type OffloadRow struct {
	Name, Detail, Status string
	Tab                  string // view this row opens
	Related              string // other page this row opens
	Values               []string
	Bar                  *OffloadSplit // drawn below the first value
	Href                 string        // set by the server
}

// OffloadMeter is one shared-hardware reading; Capacity 0 draws no meter.
type OffloadMeter struct {
	Meter
	Detail string
}

// OffloadMissing names a reading the backend does not collect.
type OffloadMissing struct{ Name, Detail string }

// offloadView resolves the links of one view.
func offloadView(v *OffloadView, tabLink func(string) string, evidenceLink func(string) (string, error)) (*OffloadView, error) {
	if v == nil {
		return nil, nil
	}
	out := *v
	out.Ports = append([]OffloadPort(nil), v.Ports...)
	for i := range out.Ports {
		if out.Ports[i].Tab != "" {
			out.Ports[i].Href = tabLink(out.Ports[i].Tab)
		}
	}
	out.Tables = append([]OffloadTable(nil), v.Tables...)
	for i := range out.Tables {
		rows := append([]OffloadRow(nil), out.Tables[i].Rows...)
		for j := range rows {
			switch {
			case rows[j].Tab != "":
				rows[j].Href = tabLink(rows[j].Tab)
			case rows[j].Related != "":
				href, err := evidenceLink(rows[j].Related)
				if err != nil {
					return nil, err
				}
				rows[j].Href = href
			}
		}
		out.Tables[i].Rows = rows
	}
	return &out, nil
}
