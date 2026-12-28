# Interface Detail

> **Primary Question:** *"How healthy is this specific port, where are drops occurring, and how is it configured?"* · **Route:** `/interfaces/{name}`

---

## Layout & Key Views

One page per interface shows all available readings in named sections, with no tabs or nested sidebar links. The inventory's error and drop links jump directly to `#counters`. A reading can be inspected and copied without leaving the interface page; the URL carries its `sel` ID. Older `?tab=` links still open the same interface with all its readings.

- **Overview:**
  - Plain-language health summary banner (*"This port is healthy. 1 link interruption in the last 24 h, 54 corrupt packets received."*)
  - Identity, driver, MAC, speed/duplex, **LLDP neighbor card** (remote device + port), and MRP ring role/state on ring ports
  - KPI tiles reconciled with driver counters (**One Truth:** `Errors` tile must match `rx_fcs_err`/CRC counters; **Link flaps** clickable to the exact flap event)
  - True mirrored **RX-above / TX-below** throughput chart with Y-axis values and time labels, and per-port hardware `offload_ratio`
- **Counters:**
  - Complete counter table (never fewer counters than Overview), **explicitly splitting drops by source**: `netdev` vs. `ethtool`/DPAA1 FMan MAC & RX FIFO overflow vs. `/proc/net/softnet_stat` vs. BMan depletion
  - Trend sparkline column, period-labelled delta header (`Delta (1 h)`), and clickable rows matching Overview
- **Optics *(shown only when transceiver data is actually reported)*:**
  - Module identity (vendor, part number, serial, transceiver type such as `10GBASE-LR/SR`, wavelength, DOM support)
  - Visual gauges with **both warning and alarm limits only when the module reports those limits**, plus available historical **RX/TX power and temperature trends**. Without reported thresholds, show the measured value neutrally, not a fabricated healthy/alarm gauge. Gate each DOM field independently.
  - Omit unnecessary filter/sort toolbars on compact 5-row telemetry tables
- **Addresses:**
  - Strictly separates the interface's own IPv4/IPv6 addresses (including **IPv6 link-local**, **prefix delegation**, and **DHCP lease details**: server, total lease, remaining expiry) from **Gateway / Neighbor reachability** (never list the gateway as the interface's own address; reserve `"Reachable"` for neighbors/gateways; omit Copy buttons on static labels like `"DHCP"`)
- **Queues:**
  - Displays **both ingress and egress software shapers** (CAKE bandwidth, all tins, ECN marks vs. drops, delay, link to [QoS](09-qos.md)) **and NIC hardware queues** (DPAA frame queues / CEETM), clearly labelled SW vs. HW
  - Shows the `%` of port traffic traversing CAKE vs. bypassing via hardware offload, explaining that CAKE drops over a named window are normal AQM behavior
- **Config:**
  - Full read-only VyOS config subtree as one copyable `set`-command block (`interfaces ethernet eth0 ...`, firewall zone, VRF, offload), **configured vs. running drift indicators**, and link to the **last commit diff** touching this interface

*Type variants:* Add bridge FDB/VLAN tables, bond/LACP partner state, PPPoE session details, WireGuard peers, tunnel endpoints/VNI, wireless stations, or loopback addresses as appropriate.

---

## VRRP virtual IP

The VIP detail separates kernel address binding from the VRRP role. It identifies members by IP. The local IP comes from the configured hello source or an unambiguous non-VIP address on the VRRP interface; otherwise it is unknown.

Roles use the RFC 9568 state names `ACTIVE` (formerly Master), `BACKUP` and `INIT` (Initialize). VRRP has no Standby state. Keepalived adds `FAULT`, entered when a tracked interface or health check fails, and vyview shows `STOPPED` when `keepalived.service` is not running. The local role is `INIT` for a group disabled in configuration, `STOPPED` when the daemon is down, otherwise the state recorded by the running Keepalived invocation, or `Unknown`.

Only the ACTIVE router sends VRRP advertisements (heartbeats), so a remote member's live role is known only while its heartbeats arrive. A member whose heartbeat arrived within this router's Active_Down_Interval is `ACTIVE`; one that advertises priority 0 is `Leaving ACTIVE`. After the listener has heard for three advertisement intervals plus one second without a heartbeat, a member is `Not ACTIVE`: BACKUP, INIT, FAULT or offline cannot be told apart from another router. This holds only while this router is ACTIVE or BACKUP; in any other state it may receive no heartbeats, and silent members are `Unknown`. Members come from configured unicast peers, heard heartbeats, and Keepalived journal evidence; heartbeats sent from this router's own addresses are excluded.

The members table has one Priority column whose value names its source: this router's row shows its configured priority (`· configured`, or `100 · default`), because a router never hears its own advertisements, and a heard peer's row shows its advertised priority (`· advertised`). The configured priority is the base election value. The advertised priority is what the ACTIVE router actually sends: weighted tracking can change it, the IP address owner sends 255, and zero signals relinquishment. Unweighted Keepalived tracking puts the instance into FAULT on failure instead of subtracting points. Group-level facts are standalone lines under the page description, above the tables: each heard ACTIVE sender's heartbeat interval, on a BACKUP router its own Active_Down_Interval (`3 × interval + (256 − priority) × interval / 256`, rounded to ms, with the waiting router's own priority; VRRPv2 spreads the skew over 1 s whatever the interval), and each peer's last Keepalived journal observation. The members table's Evidence column keeps only the per-member state note. An old journal advertisement does not establish a peer's current role.

The heartbeat chart plots time since the last advertisement in ms, one line per heard sender, with this router's Active_Down_Interval as the `Takeover after` threshold. Ranges are `live` (1 s buckets) and `1h` (5 s buckets, the listener's retained arrivals); each bucket shows the longest silence that ended in or spans it, capped at twice the threshold. The chart is hidden when the listener is unavailable. A router that is ACTIVE or has Keepalived stopped shows the chart only once the listener has heard another router; otherwise the status panel takes its place.

The status panel leads the page on a router that is ACTIVE, holds the address without a recorded role, or has Keepalived stopped. It separates what this router knows (its role, the address, and whether the listener heard another claimant), what it cannot know (a standby sends nothing, so it is never rated healthy or failed), and what to check on the standby. A configured unicast peer whose neighbour entry is `Reachable`, `Delay` or `Probe` is reported as up on the network, not as a working standby. Another router's heartbeats that continue more than two intervals after this router became ACTIVE are a conflict: `Two routers claim`. `If this router fails` shows the calculated wait of a standby after a clean stop (the skew) and after a crash (the Active_Down_Interval), from the highest peer priority on record or as a range without one, and the last recorded time another router was ACTIVE.

ACTIVE switch history lists up to 20 retained local transitions into or out of ACTIVE, newest first: becoming ACTIVE, leaving it for BACKUP or FAULT, Keepalived stopping while ACTIVE, and ACTIVE ending without a recorded stop (crash or power loss), timed at the next Keepalived start that revealed it. Each row is labelled `FROM → TO` with RFC 9568 role names (for example `BACKUP → ACTIVE`, `ACTIVE → FAULT`, `ACTIVE → STOPPED`). A startup BACKUP message alone does not count as a switch. A transition between two remote routers may not appear in the local journal. Journal timestamps are shown in UTC.

## Data Sources & Cadence

- **Throughput & link state:** `200 ms` `IFLA_STATS64` + event-driven `rtnetlink` flaps.
- **Driver/MAC counters & queues:** `1–5 s` `ETHTOOL_GSTATS`, `RTM_GETQDISC`, `softnet_stat`, and Two-Plane Reconciler.
- **Optics DOM EEPROM:** `300 s` via `vyview-probe` (slow I2C bus).
- **LLDP & config:** `60 s` `lldpcli` / on-commit config archive.
- **VRRP:** A cached, bounded read of the local Keepalived journal for role changes, stops and peer advertisements; saved configuration and netlink VIP binding; and live heartbeats from the passive `vyview-probe` listener (`GET /v1/vrrp`, read at most every `250 ms`, chart ticks at the shared live cadence). No peer polling, packets sent, or daemon signals.

---

## UX & Consistency Constraints

- Hide the **Optics** section when no transceiver identity or measurements are available. Never infer RJ45/SFP/SFP+ or module type from link speed.
- Hide counters/rates when their source is unavailable; a restored rate needs a fresh baseline. Hide individual failed DOM readings even when other module fields still work. Keep measured zero values.
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (p. 16).
