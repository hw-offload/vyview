package demo

import "context"

// demoSpeedtestSeries is an illustrative day of hourly speed-test medians in Mb/s.
func demoSpeedtestSeries() *Series {
	return &Series{
		Title:      "Bandwidth history · median of providers",
		Unit:       "Mb/s",
		Max:        1000,
		Points:     []int{912, 904, 921, 918, 897, 930, 925, 911, 642, 588, 701, 866, 903, 915, 920, 908, 899, 910, 874, 822, 790, 861, 905, 914},
		TX:         []int{884, 879, 890, 886, 872, 893, 889, 880, 803, 776, 812, 861, 877, 885, 888, 880, 874, 882, 860, 841, 829, 858, 879, 886},
		Annotation: "Hourly speed tests",
		RXLabel:    "Download",
		TXLabel:    "Upload",
		Metric:     "wan:speedtest",
		Mode:       "btop",
	}
}

// WANVitals returns illustrative key vitals; addresses use documentation ranges.
func (Fixtures) WANVitals(_ context.Context, scenario string) (WANVitals, error) {
	if scenario == "unavailable" {
		v := WANVitals{Updated: "Example collection · sources unavailable"}
		for _, name := range WANVitalNames {
			v.Metrics = append(v.Metrics, KPI{Name: name, Value: "—", Detail: "Source unavailable", Status: "unknown"})
		}
		for _, t := range [][2]string{{"dns", "DNS resolvers"}, {"ntp", "Time sources"}, {"speed", "Bandwidth by provider"}} {
			v.Tables = append(v.Tables, VitalsTable{ID: t[0], Title: t[1], Empty: "This fixture source is unavailable."})
		}
		return v, nil
	}
	warn := scenario == "warning"

	publicV6 := KPI{"Public IPv6", "2001:db8:40::24", "api6.ipify.org · matches WAN", "ok"}
	clock := KPI{"Clock offset", "0.214 ms slow", "Stratum 2 · 192.0.2.123 · 3.104 ppm fast", "ok"}
	dns := KPI{"DNS", "11.8 ms", "Forwarding · DoT · 2 of 2 forwarders answered", "ok"}
	forwarder2 := VitalsRow{Cells: []string{"Forwarder", "198.51.100.54:853", ".", "DoT", "12.6 ms (TCP connect)"}, State: "Answered", Status: "ok"}
	waveform := VitalsRow{Cells: []string{"waveform", "934 Mb/s", "897 Mb/s", "6.1 ms", "3.82 GiB"}, State: "Complete", Status: "ok"}
	if warn {
		publicV6 = KPI{"Public IPv6", "—", "No IPv6 connectivity", "info"}
		clock = KPI{"Clock offset", "182.4 ms fast", "Stratum 3 · 192.0.2.124 · 41.870 ppm slow", "warning"}
		dns = KPI{"DNS", "11.8 ms", "Forwarding · DoT · 1 of 2 forwarders answered", "warning"}
		forwarder2 = VitalsRow{Cells: []string{"Forwarder", "198.51.100.54:853", ".", "DoT", "—"}, State: "timeout", Status: "warning"}
		waveform = VitalsRow{Cells: []string{"waveform", "—", "—", "—", "1.40 GiB"}, State: "Error · uplink phase: maximum total payload bytes reached", Status: "warning"}
	}

	return WANVitals{
		Metrics: []KPI{
			{"WAN IPv4", "203.0.113.24", "eth0 · via 203.0.113.1 · DHCP", "ok"},
			{"WAN IPv6", "2001:db8:40::24", "eth0 · via fe80::1", "ok"},
			{"Public IPv4", "203.0.113.24", "api.ipify.org · matches WAN (no NAT)", "ok"},
			publicV6,
			dns,
			clock,
			{"Download", "912 Mb/s", "Median of 6 providers · 14:00 UTC", "ok"},
			{"Upload", "884 Mb/s", "Median of 5 providers · 14:00 UTC", "ok"},
		},
		Tables: []VitalsTable{
			{ID: "dns", Title: "DNS resolvers", Caption: "Forwarding · PowerDNS recursor",
				Columns: []string{"Role", "Server", "Zone", "Protocol", "Latency", "State"},
				Rows: []VitalsRow{
					{Cells: []string{"Router recursor", "127.0.0.1", "—", "DNS", "0.412 ms"}, State: "Answered", Status: "ok"},
					{Cells: []string{"Forwarder", "198.51.100.53:853", ".", "DoT", "11.8 ms (TCP connect)"}, State: "Answered", Status: "ok"},
					forwarder2,
					{Cells: []string{"Zone forwarder", "192.168.10.53", "corp.example", "DNS", "0.910 ms"}, State: "Answered", Status: "ok"},
				}},
			{ID: "ntp", Title: "Time sources", Caption: "chrony · reference 192.0.2.123",
				Columns: []string{"Source", "Mode", "Stratum", "Poll", "Reach", "Last sample", "Offset", "Error", "State"},
				Rows: []VitalsRow{
					{Cells: []string{"192.0.2.123", "Server", "1", "1024 s", "8/8", "221 s ago", "-0.317 ms", "±3.67 ms"}, State: "Selected", Status: "ok"},
					{Cells: []string{"192.0.2.124", "Server", "1", "1024 s", "8/8", "187 s ago", "+0.066 ms", "±9.78 ms"}, State: "Combined", Status: "ok"},
					{Cells: []string{"198.51.100.123", "Server", "3", "1024 s", "8/8", "260 s ago", "-0.123 ms", "±15.9 ms"}, State: "Not combined", Status: "info"},
					{Cells: []string{"198.51.100.124", "Server", "0", "64 s", "0/8", "never", "—", "—"}, State: "Unreachable", Status: "warning"},
				}},
			{ID: "speed", Title: "Bandwidth by provider", Caption: "Run at 14:00 UTC · next 15:00 UTC · hourly",
				Columns: []string{"Provider", "Download", "Upload", "Latency", "Data", "Result"},
				Rows: []VitalsRow{
					{Cells: []string{"ookla", "918 Mb/s", "889 Mb/s", "4.2 ms", "1.49 GiB"}, State: "Complete", Status: "ok"},
					{Cells: []string{"fast", "903 Mb/s", "—", "7.9 ms", "381.5 MiB"}, State: "Complete · download only", Status: "ok"},
					{Cells: []string{"fastly", "717 Mb/s", "866 Mb/s", "2.9 ms", "322.3 MiB"}, State: "Complete", Status: "ok"},
					{Cells: []string{"cloudflare", "912 Mb/s", "602 Mb/s", "11.0 ms", "301.4 MiB"}, State: "Partial · local byte budget", Status: "info"},
					{Cells: []string{"mlab", "925 Mb/s", "884 Mb/s", "5.3 ms", "2.14 GiB"}, State: "Complete", Status: "ok"},
					waveform,
				}},
		},
		Updated: "Example collection · values are illustrative",
	}, nil
}
