package demo

// fixtureOffload is an example LS1046A: one kernel port, three FDO ports and one VPP port.
func fixtureOffload() Page {
	missing := []OffloadMissing{{Name: "Throughput history", Detail: "The backend does not store the hardware and CPU split over time."}}
	port := func(name string) *OffloadView {
		return &OffloadView{
			Whole: true, Heading: name + " offload", Mode: "FDO", ModeTone: "fdo", State: "Armed", StateTone: "ok", Facts: "IPv4 and IPv6, FMan port 0x0d",
			Lead: "The hardware forwards 98.5% of the bytes on this port, over the last 12 s.",
			Splits: []OffloadSplit{
				{Title: "Received", Known: true, Pct: 98.3, HardwarePct: "98.3%", Hardware: "826 Mb/s", CPUPct: "1.7%", CPU: "14.0 Mb/s"},
				{Title: "Sent"},
			},
			SplitNote: "Share of bytes over the last 12 s.",
			Tables: []OffloadTable{
				{ID: "port-flows", Title: "Largest hardware flows", Columns: []string{"Flow", "NAT", "Bytes", "Age / idle"}, Empty: "None of the router's largest flows enters this port.",
					Rows: []OffloadRow{{Name: "TCP 192.0.2.20:51514 → 203.0.113.20:443", Values: []string{"snat 198.51.100.7:51514", "44.7 GiB", "10m0s / 1s"}}}},
				{ID: "port-queues", Title: "Queues and errors", Columns: []string{"Counter", "Reading"}, Rows: []OffloadRow{
					{Name: "Congestion", Values: []string{"2 episodes, 12 ms"}},
					{Name: "Rejected by queue manager", Detail: "wred 4", Status: "Warning", Values: []string{"4"}},
				}},
			},
			Missing: missing,
		}
	}
	return Page{Title: "Offload", Description: "Simulated offload snapshot; no hardware is attached.", Source: "FDO generic netlink and dpaa_eth counters",
		Sections: []Section{
			{ID: "overview", Title: "Overview", Root: true},
			{ID: "eth1", Title: "eth1", Group: "FDO ports"}, {ID: "eth2", Title: "eth2"}, {ID: "eth3", Title: "eth3"},
			{ID: "engine", Title: "Engine", Group: "Shared hardware", Columns: []string{"Value", "Detail"}, Records: []Record{
				row("driver", "Driver", "Active", "Example offload module version.", "", "2.1.0", "family fdo v1"),
			}},
		},
		Offload: map[string]*OffloadView{
			"overview": {
				Whole: true, State: "Engine healthy", StateTone: "ok",
				Lead: "3 ports use FDO, 1 uses VPP and 1 uses Kernel. On the FDO ports, hardware forwards 97.4% of the traffic.",
				Ports: []OffloadPort{
					{Name: "eth0", Mode: "Kernel", Code: "S0", Tone: "kernel", Detail: "No offload set. The CPU forwards everything.", IPv4: "Off", IPv6: "Off", Running: "Kernel"},
					{Name: "eth1", Mode: "FDO", Code: "S1", Tone: "fdo", Detail: "FMan forwards known flows. The rest goes to the kernel.", IPv4: "On", IPv6: "On", Running: "FDO", Tab: "eth1"},
					{Name: "eth2", Mode: "FDO", Code: "S1", Tone: "fdo", Detail: "IPv4 only. IPv6 traffic stays on the kernel path.", IPv4: "On", IPv6: "Off", Running: "Kernel", Warning: "Set to FDO, running Kernel", Tab: "eth2"},
					{Name: "eth3", Mode: "FDO", Code: "S1", Tone: "fdo", Detail: "FMan forwards known flows. The rest goes to the kernel.", IPv4: "On", IPv6: "On", Running: "FDO", Tab: "eth3"},
					{Name: "eth4", Mode: "VPP", Code: "S2", Tone: "vpp", Detail: "VPP forwards in user space. FDO stays off here.", IPv4: "Off", IPv6: "Off", Running: "Not known"},
				},
				PortsNote: "Kernel, FDO or VPP comes from the saved configuration. Running comes from the ports FMan has armed.",
				Splits:    []OffloadSplit{{Known: true, Pct: 97.4, HardwarePct: "97.4%", Hardware: "2.14 Gb/s", CPUPct: "2.6%", CPU: "57.0 Mb/s"}},
				SplitNote: "Share of bytes, received plus sent, over the last 12 s. By packets it is 96.1%.",
				Tables: []OffloadTable{
					{ID: "fdo-ports", Title: "FDO ports", Columns: []string{"Port", "Bytes in hardware", "Hardware", "CPU", "Hardware flows", "Queues and errors"}, Rows: []OffloadRow{
						{Name: "eth1", Tab: "eth1", Bar: &OffloadSplit{Known: true, Pct: 98.5}, Values: []string{"98.5%", "1.06 Gb/s", "16.0 Mb/s", "499", "Clear"}},
						{Name: "eth2", Tab: "eth2", Values: []string{"34.8%", "8.0 Mb/s", "15.0 Mb/s", "37", "Clear"}},
						{Name: "eth3", Tab: "eth3", Status: "Warning", Values: []string{"97.6%", "1.07 Gb/s", "26.0 Mb/s", "748", "4 errors, 2 episodes, 12 ms"}},
					}},
					{ID: "fallbacks", Title: "Why flows stay on the CPU", Columns: []string{"Reason", "Since load", "Now"},
						Note: "Counted by the engine for all ports together. The driver does not split these per interface.", Rows: []OffloadRow{
							{Name: "Admission gate", Detail: "Waiting for offload_delay_ms or the minimum packet/byte volume before offload.", Values: []string{"18,744", "5.2/s"}},
						}},
				},
				Meters: []OffloadMeter{
					{Meter: Meter{ID: "flows", Label: "Hardware flow table", Reading: "1,284 of 262,144", Value: 1284, Capacity: 262144}, Detail: "1,279 installed, 5 pending. 1,040 with NAT."},
					{Meter: Meter{ID: "muram", Label: "FMan memory (MURAM)", Reading: "236.0 KiB of 384.0 KiB", Value: 236, Capacity: 384}, Detail: "132.0 KiB of it holds the flow table."},
				},
				MeterNote: "Driver 2.1.0, microcode 210.10.1",
				Missing:   missing,
			},
			"eth1": port("eth1"), "eth2": port("eth2"), "eth3": port("eth3"),
			"engine": {Tables: []OffloadTable{{ID: "muram", Title: "MURAM", Columns: []string{"Name", "Bytes", "Share"}, Rows: []OffloadRow{
				{Name: "Used", Detail: "Example FMan MURAM use.", Values: []string{"236.0 KiB", "61.5%"}},
			}}}},
		}}
}
