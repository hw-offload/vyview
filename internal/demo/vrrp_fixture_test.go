package demo

const fixtureVIPPath = "/interfaces/vip/LAN-VRRP/192.0.2.1"

func fixtureVIP() Page {
	return Page{
		Title: "LAN-VRRP", Description: "VRRP virtual IP. Only the ACTIVE router sends heartbeats; a silent member is BACKUP, INIT, FAULT or offline.",
		Source: "VyOS configuration, Linux Netlink, VRRP heartbeats & Keepalived journal",
		VRRP: &VRRPView{
			Tone: "ok", Headline: "This router is ACTIVE and holds 192.0.2.1", Detail: "For 36 days, since 2026-11-16 21:41:16 UTC",
			Facts: []VRRPFact{
				{Tone: "ok", Title: "No other router heard claiming it", Detail: "No heartbeat from another router on eth3 in the 3 h 12 min the listener has been running."},
				{Tone: "unknown", Title: "Is a standby ready? Can’t be seen from here", Detail: "A BACKUP router sends nothing. A healthy one, a faulted one and one that is switched off all look the same."},
				{Tone: "info", Title: "Check it on the standby", Detail: "On 192.0.2.3, run", Command: "show vrrp", After: "or open its LAN-VRRP page. Expect BACKUP."},
			},
			Takeover: &VRRPTakeover{
				Note: "How long a working standby waits before it takes 192.0.2.1. Calculated, not measured.",
				Waits: []VRRPWait{
					{Label: "Keepalived stopped cleanly", Time: "0.73 s", Pct: 18.2, Detail: "A stopping ACTIVE router announces it with a priority 0 heartbeat."},
					{Label: "Crash, power loss or cut cable", Time: "3.73 s", Pct: 93.2, Detail: "Three missed 1 s heartbeats, plus 0.73 s for priority 70."},
				},
				LastTitle: "Last time another router was ACTIVE", Ago: "36 days ago",
				Last: []string{"Keepalived stopped here at 2026-11-16 21:40:09 UTC. 192.0.2.3 was ACTIVE with priority 70 until this router took over again at 2026-11-16 21:41:16 UTC.", "That does not show whether it is ready now."},
			},
		},
		Sections: []Section{
			{ID: "binding", Title: "Virtual IP binding", Columns: []string{"Configured address", "Interface"}, Records: []Record{{ID: "binding", Name: "LAN-VRRP", Status: "Bound locally", Values: []string{"192.0.2.1/24", "eth3"}}}},
			{ID: "members", Title: "VRRP members", Columns: []string{"Priority", "Last heartbeat", "Role since (UTC)", "Evidence"}, Records: []Record{
				{ID: "local", Name: "192.0.2.2 (local)", Status: "ACTIVE", Values: []string{"90 · configured", "—", "2026-11-16 21:41:16", "—"}},
				{ID: "peer", Name: "192.0.2.3", Status: "Not ACTIVE", Values: []string{"70 · last heard 2026-11-16", "—", "—", "No heartbeat: BACKUP, INIT, FAULT or offline"}},
			}},
		},
	}
}
