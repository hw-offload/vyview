> Source: externally generated research brief supplied by the maintainer on 2026-12-11 (originally titled "vyview Monitoring Gap Brief: What ntopng, btop and Router Peers Collect, and What to Add"). Stored as supplied, reformatted to Markdown. The author could not read this repository, so every "vyview plan" cell is `UNVERIFIED`; see [Monitoring Gap Analysis](../reviews/monitoring-gap-analysis.md) for the repo-side analysis. Numbered source markers (`[1]`…) from the original were not preserved; the source list is at the end.

# vyview Monitoring Gap Brief: What ntopng, btop and Router Peers Collect, and What to Add

I could not read the vyview repo, so this brief does not confirm what is already planned. The docs/, plans/ and README URLs for hw-offload/vyview were refused by the fetch tool. Seven separate web searches, plus a dedicated sub-agent, found no indexed copy of the repo on GitHub, DeepWiki or any third-party site. The repo may be private, too new to be indexed, or named differently. What follows is therefore a full target scope built from what ntopng, btop and router-focused peers actually do. Each item has a priority and implementation notes for an ARM64 LS1046A box. The "already planned" column is left as UNVERIFIED so you can fill it in against your own plan files. No item below claims that vyview's plans contain or lack anything.

## TL;DR

**Hardware-offload accounting is the one gap that matters most.** Every reference tool counts traffic from libpcap, conntrack or kernel NetFlow, so traffic on the ASK2/FMan fast path is invisible to them. vyview should treat the hardware flow table (`fe_flow` debugfs), FMan/QMan/BMan counters, CAAM stats and WireGuard fast-path counters as P0 data sources. It should also reconcile them against netdev counters, so "offloaded vs slow-path" becomes a first-class metric.

**Copy the cheap patterns, skip the expensive ones.** Use btop-style 1 s `/proc` and `/sys` sampling with sparklines. Use conntrack-derived per-host and per-flow top talkers, the way MikroTik Torch and OPNsense Insight work. Use a fixed-size, multi-resolution rollup store, the way OPNsense Insight and RRD do it. Do not use full nDPI packet inspection or ClickHouse or InfluxDB on the router.

**Next step:** paste or publish the vyview `docs/` and `plans/` file list. Each row in the mapping table below is built so you can tick "planned" or "add" in a few minutes.

## Key Findings

### WHY: what the reference tools teach

| Tool | GATHERS | SYNTHESIZES | DISPLAYS |
| --- | --- | --- | --- |
| ntopng | libpcap/PF_RING packets, or nProbe/ZMQ flows (NetFlow/IPFIX/sFlow), SNMP; nDPI L7 classification | Per-host, per-flow, per-L7-protocol, per-category, per-ASN, per-country, per-VLAN, per-MAC and per-host-pool timeseries. Behavioural checks and a per-host score computed over a 1-minute window; the ntopng 6.7 Host Behavioural Checks docs set the alert threshold at > 5000 Score (Minute) and list this check as not enabled by default. Storage drivers: RRD, InfluxDB, ClickHouse [1] | Interface and host historical charts, flow explorer, alerts explorer (engaged vs past), top talkers, L7 breakdowns [2] |
| btop++ | /proc (stat, meminfo, diskstats, net/dev, per-PID), /sys (hwmon, battery, cpufreq), optional GPU libraries, RAPL for CPU wattage | Rate computation between ticks, per-core %, disk busy %, ZFS per-pool IO | Per-core CPU bars, auto-scaling network graph, disk IO graphs, process tree with signal sending, battery meter [3] |
| Netdata | proc.plugin (/proc/net/stat/nf_conntrack, softnet_stat, snmp, snmp6), eBPF plugin (5 s default), SNMP collector [4] | Per-second metrics with tiered rollups (per-second, then per-minute, then per-hour). ML anomaly detection [5] | Auto-generated charts per context, alerts |
| OPNsense Insight | Kernel ng_netflow sends flows to local flowd on 127.0.0.1:2056 [6] | flowd_aggregate.py writes SQLite aggregates at the 5 detail levels listed in the OPNsense "Netflow Export & Analyses" docs: 30 s average for the last 2 h, 5 min for 8 h, 1 h for a week, 24 h for a month and 24 h for a year | Per-interface stacked/stream graphs, top 25 users per interface, port pie chart, CSV export [7][8] |
| OpenWrt LuCI statistics | collectd plugins: interface, conntrack, ethstat, netlink, sensors/thermal, iwinfo, ping, dhcpleases, smart [9] | RRD stored in /tmp/rrd by default; the OpenWrt luci-app-statistics wiki says this is "to protect flash-memory from wearing out" and that all statistics are lost on reboot | RRDtool-rendered PNG graphs per plugin |
| MikroTik Torch | Live interface sniff | Aggregation keys picked by the user: src/dst address, port, protocol, VLAN, DSCP [10] | Live table of TX/RX rates. Turns IP fast path off while it runs (RouterOS manual) and keeps no history |

### HOW: the core lesson for an offload router

Each tool counts at a fixed point in the packet path. Torch counts before the firewall. [11] Insight counts at the ng_netflow hook. ntopng counts on the capture interface. btop and Netdata count at netdev and procfs. On the LS1046A with ASK2, offloaded flows go FMan to FMan and never pass a CPU tap. The proof is the RouterOS manual, which states that Torch "sees packets before the firewall, and turns IP fast path off while it runs": to see accelerated traffic at all, the tool has to switch the acceleration off. vyview therefore needs a two-plane model:

```text
plane A (hardware):  FMan port counters + fe_flow table + QMan/BMan + CAAM   -> "what the silicon did"
plane B (kernel):    netdev/ethtool + conntrack + nf_flowtable + softnet      -> "what the CPU saw"
derived:             offload_ratio = (A_bytes - B_bytes) / A_bytes per port and per flow
```

## Details: gap analysis

Legend: P0 = needed for a credible v1 on this hardware. P1 = high value soon after. P2 = nice to have.

### 1. Data sources

| Item | Reference tool(s) | vyview plan | Why it matters on a router | Implementation / ARM64 cost | Pri |
| --- | --- | --- | --- | --- | --- |
| Netdev counters (`/sys/class/net/*/statistics`, rtnetlink `IFLA_STATS64`) | btop, Netdata, collectd interface | UNVERIFIED | Baseline throughput, errors and drops | One `RTM_GETLINK` dump per tick; negligible | P0 |
| ethtool stats (`ETHTOOL_GSTATS`), including DPAA/FMan MAC counters | collectd ethstat, Netdata | UNVERIFIED | FIFO overflows and MAC-level drops never appear in netdev counters. Your own release notes chase a 10G RX FIFO overflow [12] | ethtool netlink or ioctl per port, 1 to 5 s; cheap | P0 |
| ASK2 hardware flow table (`fe_flow` debugfs, action records) | none (gap in every tool) | UNVERIFIED | The only source of truth for offloaded flows [13] | Parse debugfs at 5 to 10 s; cap entries; needs root | P0 |
| QMan/BMan/FQ congestion and buffer-pool depletion | none | UNVERIFIED | Shows silent drops before they hit netdev counters | debugfs/sysfs from fsl_dpa / qbman drivers; 5 s | P1 |
| CAAM crypto job counters | none | UNVERIFIED | Shows whether IPsec actually runs on hardware or falls back to software | `/proc/crypto` driver names plus CAAM debugfs; also compare against xfrm stats | P1 |
| conntrack table (`NFNL_SUBSYS_CTNETLINK` dump plus `/proc/net/stat/nf_conntrack`) | Netdata, collectd conntrack, Torch-like views | UNVERIFIED | Top talkers, NAT view, table pressure (early_drop, insert_failed) [14] | Use ctnetlink events (NEW/DESTROY) rather than full dumps on large tables. Use full dumps only on demand | P0 |
| nf_flowtable offloaded entries | none | UNVERIFIED | Software fast path also bypasses per-packet conntrack counting | ctnetlink shows `[OFFLOAD]`/`[HW_OFFLOAD]` status bits | P1 |
| WireGuard peers (genetlink `WG_CMD_GET_DEVICE`) | Netdata (go.d), Telegraf | UNVERIFIED | Last handshake age, rx/tx per peer, endpoint changes. Also the fast-path RX counters (`wgfp_rx`) [15] | Pure Go via wgctrl; 5 s | P0 |
| IPsec SAs (xfrm netlink, `/proc/net/xfrm_stat`) | Zabbix and Telegraf scripts | UNVERIFIED | SA up/down, replay and auth errors, rekeys | xfrm netlink dump; 10 s | P1 |
| VRRP state (keepalived) | Zabbix templates | UNVERIFIED | Master/backup flaps on your VyOS pair | keepalived DBus or notify scripts. Event-driven, zero polling | P0 |
| FRR (BGP/OSPF neighbors, route counts) | frr_exporter (shipped in VyOS) [16] | UNVERIFIED | Routing health | vtysh JSON or FRR northbound gRPC; 30 s | P1 |
| hwmon/thermal (TMP431 CPU, PCB and SFP+ sensors), fan RPM | btop, collectd sensors/thermal | UNVERIFIED | Fanless and small-fan ARM boxes throttle [15] | `/sys/class/hwmon`; 5 to 10 s | P0 |
| SFP+ DOM (`ethtool -m`: Tx/Rx power, temperature) | LibreNMS, Zabbix | UNVERIFIED | Optic degradation shows up before link loss | ethtool module EEPROM; 60 s (I2C reads are slow) | P1 |
| softnet_stat, per-CPU IRQ/NAPI (`/proc/net/softnet_stat`, `/proc/interrupts`) | Netdata | UNVERIFIED | RSS imbalance and backlog drops on a 4-core A72 | Text parse; 1 to 5 s | P1 |
| AF_XDP / XDP stats (`XDP_STATISTICS` sockopt, `bpftool prog stats`) | none built in | UNVERIFIED | Shows rx_dropped and ring-full events for the VPP AF_XDP overlay | Query through VPP stats segment if VPP owns the sockets | P1 |
| VPP stats segment | VPP `vpp_get_stats` | UNVERIFIED | When VPP is the dataplane, kernel counters are wrong | Shared-memory reader; cheap | P1 when VPP is enabled |
| eMMC wear (`/sys/block/mmcblk*/device/life_time`, `pre_eol_info`) | collectd smart (for SATA) | UNVERIFIED | Flash wear from any timeseries store | sysfs read every hour | P1 |
| DHCP leases and neighbor table (rtnetlink `RTM_GETNEIGH`) | collectd dhcpleases, UniFi client lists | UNVERIFIED | Turns IP addresses into device names in every view | Kea lease file or API plus neighbor dump | P1 |
| Firewall rule counters (`nft list ruleset -j` counters) | pfSense/OPNsense rule stats | UNVERIFIED | Rule hit heatmap, dead rule detection | nftables netlink; 10 to 30 s | P1 |
| sFlow/NetFlow ingestion from other devices | ntopng, LibreNMS | UNVERIFIED | Out of scope on-box | Skip; push to external collectors | P2 |
| nDPI L7 classification | ntopng, UniFi DPI | UNVERIFIED | Labels apps per flow | Expensive and blind to offload. Only worth it on a mirror or slow path | P2 |

### 2. Collectors

| Item | Reference | vyview plan | Notes | Pri |
| --- | --- | --- | --- | --- |
| Single in-process Go collector with per-source tick (1 s fast, 5 s medium, 60 s slow) | btop (one loop), Netdata proc.plugin | UNVERIFIED | Matches your fwb "single binary" rule. Avoid forking `ip`, `ethtool` or `vtysh` per tick; use netlink libraries (vishvananda/netlink, mdlayher/ethtool, wgctrl, ti-mo/conntrack) | P0 |
| Event-driven collectors (rtnetlink link/addr/neigh multicast, ctnetlink NEW/DESTROY, keepalived notify) | Netdata, ntopng alerting | UNVERIFIED | Lower CPU than polling, and gives exact flap timestamps | P0 |
| Offload reconciler | none | UNVERIFIED | Joins fe_flow entries to conntrack tuples, giving per-flow bytes across both planes | P0 |
| On-demand "Torch" capture (AF_PACKET with BPF filter, time-boxed) | MikroTik Torch, iftop, bandwhich | UNVERIFIED | Run only when the user opens the view; auto-stop after N seconds; warn that offloaded flows will not show | P1 |
| Self-telemetry (collector duration per source, dropped ticks) | Netdata plugin_proc_modules | UNVERIFIED | Without it, you cannot prove the "no bloat" claim on ARM64 | P0 |
| Prometheus/OpenMetrics export endpoint | VyOS node-exporter/Telegraf [17] | UNVERIFIED | Keeps the external Grafana path open without adding on-box storage | P1 |

### 3. Aggregators, storage and retention

| Item | Reference | vyview plan | Notes | Pri |
| --- | --- | --- | --- | --- |
| Rate computation with counter-wrap and reset handling | btop, RRD COUNTER/DERIVE | UNVERIFIED | Debugfs counters may reset when the ASK2 driver reloads | P0 |
| In-memory ring buffers for the last 5 to 15 min at 1 s | btop, Netdata tier 0 | UNVERIFIED | Drives live sparklines without disk I/O | P0 |
| Fixed-size multi-resolution rollups (e.g. 1 s for 15 min, 30 s for 2 h, 5 min for 8 h, 1 h for 7 d, 1 d for 1 y) | OPNsense Insight (5 levels), RRD, Netdata tiers [18] | UNVERIFIED | Bounded disk use; write batched to /config or tmpfs, synced every N minutes to protect eMMC | P0 |
| Top-K per-host and per-flow aggregation (space-saving / heavy-hitter sketch) | ntopng top talkers, Insight top 25 | UNVERIFIED | Memory stays bounded under 8K+ sessions | P0 |
| Per-host, per-interface, per-port and per-zone traffic matrices | ntopng, Insight | UNVERIFIED | "Who talks to whom" across firewall zones | P1 |
| Offloaded vs slow-path share per port and per flow | none | UNVERIFIED | The signature metric for this hardware | P0 |
| Simple baselines (EWMA plus a band, the same day-of-week hour) and threshold alerts | ntopng behavioural checks, Netdata ML | UNVERIFIED | Start with thresholds (conntrack > 80 %, handshake age > 180 s, VRRP flap, SFP Rx power out of range) | P1 |
| Host score (sum of flagged-flow scores per minute) | ntopng | UNVERIFIED | Only worth it once there is L7 or risk data | P2 |
| ASN/GeoIP enrichment (MaxMind or ip2asn MMDB) | ntopng, Insight-lite views | UNVERIFIED | About 8 MB per database; lazy-load | P2 |
| External store (InfluxDB/ClickHouse) | ntopng | UNVERIFIED | Do not put it on-box. Export only | P2 / out of scope |

### 4. Graphs and dashboards

| Item | Reference | vyview plan | Notes | Pri |
| --- | --- | --- | --- | --- |
| Overview: per-core CPU bars, memory, load, temperatures, uptime, per-port sparklines | btop, LuCI status | UNVERIFIED | Datastar SSE push at 1 s | P0 |
| Interface detail: bps/pps, errors/drops split by source (netdev vs ethtool vs FMan), SFP DOM | Netdata, LibreNMS | UNVERIFIED | The split by source is how you find hardware drops | P0 |
| Offload dashboard: hardware flow count, offload ratio, slow-path pps, CAAM jobs, per-flow table with an "offloaded" badge | none | UNVERIFIED | Differentiator | P0 |
| Top talkers (hosts, flows, ports) with time-range selector | ntopng, Insight, Torch | UNVERIFIED | Live and historical views | P0 |
| Conntrack view: count vs max gauge, new/s, early_drop, filterable table | Netdata, Torch | UNVERIFIED | NAT debugging | P0 |
| VPN panel: WireGuard peers (handshake age heat colors, rx/tx), IPsec SAs | UniFi, OPNsense widgets | UNVERIFIED | | P0 |
| HA panel: VRRP state timeline per group, both nodes | none built in | UNVERIFIED | Your lab pair | P0 |
| Historical charts with zoom across rollup tiers | ntopng, Insight | UNVERIFIED | Pick the tier automatically from the zoom range | P1 |
| Firewall rule hit heatmap, plus "never hit in 30 d" list | pfSense rule counters | UNVERIFIED | | P1 |
| Zone-to-zone sankey or chord diagram | ntopng (Pro), UniFi | UNVERIFIED | Render on the client from a small matrix | P2 |
| Alerts page (engaged vs past) | ntopng alerts explorer | UNVERIFIED | | P1 |
| Process view (top, tree) | btop, htop | UNVERIFIED | Low value on an appliance. A top-10 by CPU/RSS is enough | P2 |

## Mapping: already planned vs to add (fill in from your plan files)

| Area | P0 items to add or confirm | Planned? (cite file) |
| --- | --- | --- |
| Data sources | netdev, ethtool/FMan, fe_flow, conntrack, WireGuard, VRRP, hwmon | UNVERIFIED |
| Collectors | single Go loop, netlink events, offload reconciler, self-telemetry | UNVERIFIED |
| Aggregators | rate/wrap handling, RAM rings, fixed multi-tier rollups, top-K, offload ratio | UNVERIFIED |
| Dashboards | overview, interface detail, offload, top talkers, conntrack, VPN, VRRP | UNVERIFIED |

## Recommendations

1. **Make the two-plane offload model the architectural spine.** If the plans assume conntrack or libpcap is the source of truth for traffic, that conflicts with how this hardware works. It will under-report exactly the flows the board exists to accelerate.
2. **Treat these as red flags if they appear in the plans:** on-box InfluxDB, ClickHouse or Prometheus TSDB; full nDPI on every packet; Grafana bundled on the router; always-on packet capture; unbounded per-host series cardinality. Each of these contradicts the fwb "no bloat" goal. ntopng's own Timeseries docs warn that "an high cardinality of timeseries may lead to writes/reads performance degradation" and recommend "disabling some timeseries and decreasing the maximum timeseries Data Retention."
3. **Prove the budget.** Ship self-telemetry and set a target, for example under 2 % of one A72 core and under 40 MB RSS at 8K sessions. Netdata's eBPF Network Monitoring feature page claims "<5% CPU and 150-200MB RAM including eBPF collection"; treat that as the ceiling to beat, not the target.
4. **Protect the eMMC.** Keep live data in RAM, batch-flush rollups, and graph `life_time` so the tool monitors its own wear.

## Caveats

- Phase 2 was not completed. None of vyview's file names or plan contents could be read, so there are no per-file citations. Every "UNVERIFIED" cell needs checking against `docs/` and `plans/`.
- ASK2-specific sources (`fe_flow` debugfs, `wgfp_rx`, TMP431 telemetry, `dpaa1-check`) come from vyos-ls1046a-build release notes, not from vyview. [13][15][19] Debugfs layouts are not a stable ABI.
- The Netdata overhead figures are vendor marketing claims. The ntopng score threshold and Insight resolutions are taken from official documentation.

## Sources

1. Timeseries — ntopng v.7.1.261018 documentation
2. Alerts Explorer — ntopng 6.7 documentation
3. GitHub - deepin-community/btop
4. netdata_netdata/ebpf.plugin at master (Walbeck IT Gitea mirror)
5. eBPF Network Monitoring With Real-Time Insights
6. Switching from pfSense to OPNSense and NetFlow
7. Using Insight - Netflow Analyzer — OPNsense documentation
8. Netflow Export & Analyses — OPNsense Wiki & Documentation
9. Curiosity: Which processes can we monitor using the "collectd-mod-processes" and "luci-app-statistics" modules? — OpenWrt Forum
10. torch — MikroTik MCP
11. MikroTik RouterOS Torch: Real-Time Traffic Monitoring
12. Release vyos-2026.10.12-0350-rolling · mihakralj/vyos-ls1046a-build
13. Release 2026.11.21-0555-rolling · mihakralj/vyos-ls1046a-build
14. Conntrack
15. Release 2026.11.08-2238-rolling · mihakralj/vyos-ls1046a-build
16. VyOS Monitoring with Telegraf and Prometheus
17. 2026 The Universal Networking Platform — Product Data Sheet, VyOS 1.5
18. Netflow Export & Analyses — OPNsense documentation
19. Releases · mihakralj/vyos-ls1046a-build
