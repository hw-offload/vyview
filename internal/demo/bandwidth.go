package demo

import "fmt"

type demoProvider struct {
	name, status, detail   string
	down, up, ping, jitter float64 // Mb/s and ms; 0 = not reported
}

// demoBandwidth returns illustrative per-provider results for the WAN Bandwidth tab.
func demoBandwidth(scenario string) (Section, string) {
	sec := Section{ID: "bandwidth", Title: "Bandwidth", Columns: []string{"Download", "Upload", "Ping", "Jitter", "History"}}
	if scenario == "unavailable" {
		return sec, "This fixture source is unavailable."
	}
	providers := []demoProvider{
		{"ookla", "Complete", "1.49 GiB transferred", 918, 889, 4.2, 0.35},
		{"fast", "Complete", "381.5 MiB transferred · download only", 903, 0, 7.9, 0},
		{"fastly", "Complete", "322.3 MiB transferred", 717, 866, 2.9, 0.42},
		{"cloudflare", "Partial", "stopped: local byte budget · 301.4 MiB transferred", 912, 602, 11.0, 1.3},
		{"mlab", "Complete", "2.14 GiB transferred", 925, 884, 5.3, 0},
		{"waveform", "Complete", "3.82 GiB transferred", 934, 897, 6.1, 0.9},
	}
	if scenario == "warning" {
		providers[5].status, providers[5].detail = "Failed", "uplink phase: maximum total payload bytes reached · 1.40 GiB transferred"
	}
	for i, p := range providers {
		values := []string{mbps(p.down), mbps(p.up), ms(p.ping), ms(p.jitter)}
		if p.status == "Failed" {
			values = []string{"—", "—", "—", "—"} // earlier runs still chart below
		}
		rec := Record{ID: p.name, Name: p.name, Status: p.status, Detail: p.detail, Values: values}
		rec.Spark, rec.SparkTX = demoHistory(p.down, p.up, i)
		rec.RXLabel, rec.TXLabel = "max "+mbps(maxOf(rec.Spark)), "max "+mbps(maxOf(rec.SparkTX))
		sec.Records = append(sec.Records, rec)
	}
	return sec, "Run at 14:00 UTC · next 15:00 UTC · hourly"
}

var demoWobble = []int{0, -4, -1, -9, -5, -2, -12, -6, -3, -8, -6, -1, -2, -4, -7, -9}

// demoHistory is 48 hourly runs around the given Mb/s, deterministic per provider.
func demoHistory(down, up float64, seed int) (downBps, upBps []int) {
	for i := 0; i < 48; i++ {
		downBps = append(downBps, int(down*1e6*(100+float64(demoWobble[(i+seed*3)%len(demoWobble)]))/100))
		upBps = append(upBps, int(up*1e6*(100+float64(demoWobble[(i+seed*5+7)%len(demoWobble)]))/100))
	}
	return downBps, upBps
}

func maxOf(v []int) float64 {
	m := 0
	for _, x := range v {
		m = max(m, x)
	}
	return float64(m) / 1e6
}

func mbps(v float64) string {
	if v <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f Mb/s", v)
}

func ms(v float64) string {
	switch {
	case v <= 0:
		return "—"
	case v < 1:
		return fmt.Sprintf("%.3f ms", v)
	case v < 10:
		return fmt.Sprintf("%.2f ms", v)
	}
	return fmt.Sprintf("%.1f ms", v)
}
