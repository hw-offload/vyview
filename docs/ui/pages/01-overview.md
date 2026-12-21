# Overview

> **Primary Question:** *"Is anything broken, saturating, or about to break?"*, answered in under five seconds. · **Route:** `/` (kiosk: `/?kiosk=1`)

---

## Design Rules

Overview is the `overview` cross-tree lens in the [VyOS-native navigation model](../information-architecture.md). It shows what needs attention and one grid of cards: the fixed verdict card, then router health, the physical ports and the measured vitals, which each user can arrange. Every card opens the deep-dive view that explains it.

**Management by exception.** Healthy cluster cards stay compact and visually quiet: neutral text, a muted border, regular-weight value and no status symbol. The four router health cards are the deliberate exception: they always state their health, `Healthy` included. Only a breached threshold, incrementing errors, a failed unit or a down link pulls focus with the warning or critical hue, a tinted card, a status symbol and a bold value. Breaches are listed under Needs attention.

The preview distinguishes `Unknown` from a passing check. It uses dated gateway, upstream and DNS evidence, measured capacity risks, and the current default-route interface; a lone failed internet target is not an outage. Reason timestamps are **observation times**, not a claim about when a condition began. Running-versus-saved parity, dual-stack multi-target coverage, WAN plan percentages and first-seen host history remain release goals.

1. **Keep the CLI context visible.** Show a copyable, non-executing prompt/header with hostname, VyOS and kernel versions, uptime, HA role when available, config-save state, and last refresh.
2. **Verdict is deterministic and explains itself.** Show `Healthy`, `Degraded`, `Down`, or `Unknown`. A non-healthy state includes evidence, affected objects, and observation time when known. `Unknown` names the missing, stale, or insufficient evidence and links to the view that can explain it; never show an unexplained unknown.
3. **Separate failure from configuration drift.** Unsaved configuration is a visible state warning, not by itself a health-verdict failure. A reliable, imminent `commit-confirm` rollback may affect the verdict because it threatens the running state.
4. **Gate every root and value.** Summaries appear only for configured or explicitly supported runtime roots and valid sources. Never display saved-configuration entry counts as if they were runtime status, unavailable hardware, a fabricated zero, or a stale last-good value as current.
5. **Keep detailed evidence in the deep dives.** Do not repeat charts, tables, event feeds, or configuration roots below the vital clusters. A card has one home: a health card or port card is not repeated in a cluster. Only a breach appears twice, in its card and under Needs attention.
6. **Prioritize symptoms and imminent capacity risks.** Reachability failure, DNS failure, HA split, and a required service failure can affect the verdict. Conntrack above `90 %`, increasing early drops, and a DHCP pool above `90 %` are imminent-capacity exceptions. Other cause metrics, including disk usage, explain evidence but do not independently imply router failure.
7. **Scheduled checks never run on page load.** Their schedules are configured outside the UI and displayed read-only in [Settings › Checks](17-settings.md). A check that has not run is `Not run`, not passing.
8. **Live first.** Default windows are `10m`, `1h`, and `24h`; `30d` belongs in the relevant detail view.
9. **Proportions when useful.** Show talkers as share of WAN capacity, DHCP pools as percent used, conntrack as percent of `nf_conntrack_max`, and throughput as percent of configured plan speed. Retain accessible exact values.
10. **No traffic-generating checks on page load.** Any active probes or external checks run only on a configured schedule.

---

## Layout & Key Views

The overview uses the same cross-tree lenses as the navigation. It does not duplicate every detail view as a standalone product section. Every card is a doorway: its heading link covers the whole card, keeps a visible keyboard focus ring, and opens the deep-dive view for that reading.

```mermaid
flowchart TB
    H["Prompt header: hostname, versions, uptime, selected path, HA and config state"]
    A["Needs attention: one card per breached vital, only when there is one"]
    K["Card grid: the fixed verdict card, then the user's layout of the router health, port and vital cards"]
    H --> A --> K
```

### 1. Prompt Header

Show a copyable prompt line and system identity: hostname, VyOS version, kernel, uptime, HA role (only when configured and sourced), running-versus-saved config state, and last-refresh time. If running-versus-saved parity cannot be measured, say that parity is unknown and why; do not imply that configuration is saved or compared. Display `strip-private` only if a verified, local presentation-only implementation exists; it must not alter stored data.

### 2. Verdict

The verdict is a fixed `2 × 1` card on the first two boxes of row 1 of the grid. It cannot be moved or removed, and no other card may take its boxes; `Clear` and `Reset to default` leave it in place. It is sunk into the page (an inset shadow) and carries a coloured left edge for its state, so it reads as fixed rather than as a card to arrange; in edit mode it is marked `Fixed`. It shows the state and its one-line explanation; the card opens the evidence of the first reason, or [Health & Alerts](14-health-alerts.md) when there is none. Below `900 px` it spans the full width at the top of the list.

- **State:** `Healthy`, `Degraded`, or `Down`. For `Degraded` or `Down`, the explanation names the first reason; up to three plain-language reasons, each linked to its evidence and object path, plus a timestamp with timezone, are listed on [Health & Alerts](14-health-alerts.md).
- **Symptoms:** Multi-target reachability, DNS failure, HA split, and required configured-service failure are examples of symptoms. A single failed external target is not sufficient.
- **Imminent capacity:** Conntrack above `90 %`, increasing conntrack early drops, and a DHCP pool above `90 %` may move the verdict. Disk, CPU, memory, temperature, NIC, certificate, or sensor readings are supporting evidence unless a separately specified symptom rule applies.
- **Configuration state:** Show `Saved` or an unsaved-change warning, linked to the read-only [Configuration](12-configuration.md) view. Do not equate ordinary unsaved changes with degraded health. Show a `commit-confirm` countdown only if a reliable source provides it; imminent rollback may be a verdict reason.
- **Starting network thresholds:** Latency `200 ms` warn / `500 ms` down; loss `10 %` warn / `20 %` down. These are initial targets, not verified defaults for every environment.
- **HA:** When configured and sourced, show role and peer state. A split-brain condition or unexpected transition is a symptom.
- The verdict is not a security guarantee. [Health & Alerts](14-health-alerts.md) contains the detailed checks and read-only Security Check.

### 3. Needs Attention

The prompt header and Needs attention are pinned above the grid and the verdict is fixed in it; the user cannot move or remove them. One card per vital in warning or critical state, critical first, linking to the same deep dive as the vital itself. The section is omitted when nothing is breached. `Unknown` and `Not run` are not listed; their own cards explain them.

### 4. Router Health

`CPU`, `Temperature`, `Fans` and `Power` are grid cards with the sources and breach rules from the [System & hardware](#system--hardware) table. They take one box each and follow the verdict on the first row of the default layout; the user may move or remove them like any other card. Each states its health, `Healthy` included, with its status symbol and a coloured edge. A router without one of these sensors does not get that card. `Power` states no verdict, because no limit is known.

### 5. Ports

One card per physical Ethernet port, one box each, from the interface samples: link state, speed, description and the interfaces stacked on it. Container `veth` links are not ports. Errors within the in-RAM window (up to 1 h) or half duplex mark a port as a fault. Drops are only listed, because they are often frames the router has no use for, and not on a port without a link. A port without a carrier is muted, not a warning: an uncabled port is normal, and a failed WAN link is reported by `WAN link`. A port fault marks the card's edge and detail; it is not a breach, because errors are reported by `Errors & drops`. Port cards are named after the port (`port:eth0`) and are left out while the sample is stale; a placed one keeps its spot meanwhile. The default layout gives ports rows 2 and 3 in physical order; ports that do not fit there start in the card stack.

### 6. Vital Card Grid

The router health cards, the port cards and the vital cards sit in one grid below Needs attention. Each card shows a Carbon icon, a label, one tabular headline value, and a one- or two-line detail. A card that is not healthy shows its status symbol; color is never the only cue. The tables below group the vital cards by the cluster they belong to; the groups (`Router health`, `Ports`, then the clusters) decide the default layout and the card stack's groups.

A card appears only when its source produced a valid reading; there is no `Unavailable` placeholder card on the grid. `WAN link` and `Reachability` are the exceptions: they state `Unknown` or `Not run` instead of disappearing. Every card is built from in-memory samples or cached loaders; opening the Overview never starts a network check.

- **Grid:** `5` to `10` columns and `5` to `10` rows, chosen separately; the default is `6 × 8`. The grid fills the content width and one window height, so boxes grow or shrink with the counts. `WAN identity`, `Speed test` and `Top talker` span `2 × 1`, `Firewall logs` spans `2 × 2`, every other card `1 × 1`. A card keeps its icon, label and status symbol at every size; the detail line hides when its box is too small.
- **Default layout:** Without a saved layout, row 1 holds the verdict and the router health cards and rows 2 and 3 the ports; row 3 stays free on a router with up to six ports, so the vitals start on row 4 whatever the port count. Each cluster then fills boxes left to right in the table order below, wrapping as needed. A cluster continues on the last row of the cluster before it when all its cards fit on that row; otherwise it starts on a new row. A card that does not fit the default grid starts in the card stack.
- **Saved layout:** Each signed-in user's grid is kept in vyview's `settings.json` ([Storage Format §8.2](../../architecture/storage-format.md#82-schema-version-2)) and written through `POST /api/preferences` at most once every `2 s` while editing. Without sign-in (`-auth off`) the layout stays in the browser. A layout saved before the health and port cards joined the grid (no `version` `2`) is ignored once, so its user gets the default layout; the next change saves a version `2` layout.
- **Doorways:** Outside edit mode every card is a link to its deep dive, as in [Layout & Key Views](#layout--key-views); the only grid control is `Edit layout`.
- **Edit mode:** `Edit layout` opens the card stack and the controls: `Columns` and `Rows` steppers, a `Card stack` switch between `Side` and `Bottom`, `Clear` (every card to the stack, grid size kept), `Reset to default` (default layout at `6 × 8`) and `Done`. Cards are not links while editing.
- **Moving cards:** Drag a card onto free boxes, or onto the stack to remove it. Without dragging (WCAG 2.2 SC 2.5.7), select a card, then select a free box or `Remove`; with the keyboard, `Enter` or `Space` picks a card up, arrow keys move it one box where it fits, `Delete` returns it to the stack and `Escape` drops it in place. A box that cannot take the card is marked, and the move is refused.
- **Shrinking:** When the grid gets smaller, cards that still fit stay; the others move to the first free boxes, row by row, or to the stack, and a message names them.
- **Card stack:** Lists the cards that are not on the grid, by group. A card whose source has no reading is listed dimmed and locked (`Not configured`; `Speed test`: `Not enabled`; other cards: `No reading`) and cannot be placed. A placed card that loses its reading leaves the grid and keeps its spot; it returns there when the reading comes back and the spot is free, otherwise to the stack. A card with a new reading that is not in a saved layout starts in the stack.
- **Live updates:** Values keep streaming outside edit mode. While editing, the grid and stack hold still until `Done`.
- **Needs attention** still lists every breached card, placed or not, so a card in the stack never hides a breach. This holds for the health cards too.
- **Every page decides its card:** A page gets its own card when it has its own measured value with a breach rule. A page whose numbers another card already shows is covered by that card (`NAT` by `Firewall`). A structure or evidence view with no single reading gets no card, with the reason recorded (`Topology`: its counts are the `LAN hosts` and `Routing peers` cards). A test fails for a new page until one of the three is chosen, and each card's link must match its page in the card catalogue (`internal/demo/overview_layout.go`).

#### WAN & internet

| Card | Source | Breach rule | Deep dive |
| --- | --- | --- | --- |
| `WAN link` | Default-route interface: link state and negotiated speed | Link down: critical. No IPv4: warning | [WAN](20-internet.md) |
| `WAN identity` | Interface IPv4 against the public IPv4 the WAN page last looked up (`wan.Service` cache, never a new lookup), with lookup age; IPv6 GUA; how long vyview has seen the same interface address (a lower bound across restarts, shown as `unchanged ≥`) and when a change was observed | CGNAT (`100.64/10`), private address, or a public IP that differs from the interface: info. Interface or public address changed within `1 h`: info | WAN |
| `DHCP lease` | Only for a DHCP WAN address. Newest block of dhclient's `/run/dhclient/dhclient_<if>.leases`: T1 countdown, rebind, expiry, lease length and age. Ignored when it names a different address; then the kernel's remaining lifetime is shown with the reason renewal time is unavailable | T1 passed by more than `1 min`: warning. T2 passed or expired: critical | That interface |
| `Default route` | Netlink `0.0.0.0/0` and `::/0`: egress interface and next hop | Neither: critical. IPv6 only: warning | [Routing](05-routing.md) |
| `Reachability` | Scheduled upstream probe, gateway as fallback: RTT, min–max range, loss when measured | Latency `200 ms` warn / `500 ms` critical; loss `10 %` / `20 %`; unreachable: critical | [Diagnostics](15-diagnostics.md) |
| `WAN load` | 10 s and 30 s rolling RX/TX averages as share of negotiated link speed; raw rate when speed is unknown | `80 %` warn / `95 %` critical | WAN |
| `Speed test` | Newest stored run; age and delta from the median of up to 24 earlier runs | `25 %` below median: info | WAN |

#### Interfaces & LAN

| Card | Source | Breach rule | Deep dive |
| --- | --- | --- | --- |
| `Errors & drops` | Sum of RX/TX error and drop deltas over the in-RAM window (up to 1 h) | Any error: warning. Drops only: info | [Interfaces](02-interfaces-list.md) |
| `LAN hosts` | ARP/NDP neighbours, deduplicated by MAC, and how many are reachable now | — | [Traffic & Clients](04-traffic-clients.md) |
| `Top talker` | First host of the Hosts lens | — | That host's details |
| `Optics` | Module DOM on link-up ports: weakest RX power and module temperature | — (no alarm thresholds are sourced) | That interface |

#### Network services

| Card | Source | Breach rule | Deep dive |
| --- | --- | --- | --- |
| `DNS` | Scheduled DNS probe | Not answering: critical | Diagnostics |
| `DHCP pools` | Kea leases against configured ranges; fullest pool. Shown for every configured DHCP server, at `0 %` before the first client; `—` with `leases not readable` when vyview cannot read the leases. With DHCPv6 or router advertisements the detail adds IPv6 leases and MAC-based (EUI-64) devices | `85 %` warn / `95 %` critical | [Hosts › Leases](04-traffic-clients.md#leases-tab) |
| `NTP` | chrony tracking: stratum, offset, reference | Unsynced or offset above `100 ms`: warning | Services |
| `Daemons` | Tracked systemd units | Any failed unit: critical, naming the unit | Services |
| `Containers` | Podman: running/total | Non-zero exit or unhealthy: warning | [Containers](21-containers.md) |

#### Security & firewall

| Card | Source | Breach rule | Deep dive |
| --- | --- | --- | --- |
| `Firewall` | Loaded nftables filter and NAT rules | Firewall configured but no filter rules loaded: warning | [Firewall](06-firewall-nat.md) |
| `Firewall drops` | Packets on drop/reject rules; rate between Overview reads | `1,000/s`: warning (starting threshold) | [Firewall](06-firewall-nat.md) |
| `Conntrack` | Entries as share of `nf_conntrack_max` | `80 %` warn / `90 %` critical | Conntrack (System) |
| `Offload` | Flows on flowtable or hardware fast path; only when a flowtable exists | — | Dataplane, else Conntrack |
| `Firewall logs` | Kernel-firewall log lines, last 24 h | — | [Logs](13-logs-events.md) filtered to `kernel-firewall` |

#### Tunnels & routing

| Card | Source | Breach rule | Deep dive |
| --- | --- | --- | --- |
| `WireGuard` | Peers with a handshake in the last 3 minutes | Any stale peer: warning | [WireGuard](07-vpn.md) |
| `Routing peers` | FRR BGP/BFD neighbours established or up, installed routes; only when configured | Some down: warning. All down: critical | [Routing](05-routing.md) |
| `QoS` | Root CAKE, HTB, HFSC or TBF shapers; drop rate between reads | Dropping: info | [QoS](09-qos.md) |

#### System & hardware

`CPU`, `Temperature`, `Fans` and `Power` are [router health](#4-router-health) cards: their own group in the grid and the card stack, not part of this cluster.

| Card | Source | Breach rule | Deep dive |
| --- | --- | --- | --- |
| `CPU` | Total, hottest core, hottest per-core softirq share | Total `85 %`, a core `95 %`, or softirq `80 %` on one core: warning | [System](11-system.md) |
| `Memory` | Used share, swap use when swap exists | `85 %` warn / `95 %` critical; swap above `50 %`: warning | System |
| `Disk` | `statfs` on `/`, `/config`, `/var/log` (one entry per filesystem); eMMC wear | `85 %` warn / `95 %` critical; eMMC pre-EOL `Warning`: warning, `Urgent` or wear `90 %`: critical | System |
| `Temperature` | Hottest hwmon sensor | Sensor warn point: warning; critical point: critical | System |
| `Fans` | hwmon fan speeds, corrected by `fan-pid` where it publishes them; fans it reports as absent are left out | A fan at `0 RPM`: warning | System |
| `Power` | First hwmon power rail | — | System |
| `Uptime` | Time since boot | Within 24 h of boot: info, `Recent reboot` | System |

#### Not sourced

These indicators are wanted but have no native, cheap source yet, so they are never shown: a fresh externally visible IP on page load (Overview shows only the WAN page's cached lookup), IP change history from before vyview started, PPPoE session uptime, jitter, DNS `SERVFAIL` rate, cache-hit ratio and DNSSEC validation, new or unknown MACs, SFP alarm thresholds, silent link speed downgrades, new flows per second, admin sessions and failed logins, OOM-killer events, RBL listing and open ports, thermal throttling, a pending image, running-versus-saved parity, plan speed, IPsec and OpenVPN peers, and OSPF neighbours.

### Mobile Order

The palette is pinned first, followed by the router header, what needs attention, the verdict, and the health, port and vital cards in one column in the user's grid order (row by row). Below `900 px` the cards are a plain list in that order, without `Edit layout`; the layout is edited on a wider screen. The bottom bar is `overview`, `wan`, `hosts`, `logs`, and `more`; see [Information Architecture](../information-architecture.md#activity-rail).

---

## Data Sources & Cadence

Sources are native: netlink, `/proc`, `/sys`, and approved local sockets, per the [Collector Source Map](../../architecture/collector-source-map.md). No collector calls a VyOS op-mode wrapper or a shell. Cadences are design targets; the cost on supported router hardware must be measured before commitment.

| Data | Source | Cadence |
| --- | --- | --- |
| Reachability (ISP hop, two anycast targets per family) | Own ICMP/UDP probes | Target `1 s` per target; Diagnostics currently specifies `10 s`, open decision |
| Interface rates and link | `RTM_GETLINK` `IFLA_STATS64` / `/sys/class/net/*/statistics` | `1 s`; chart fast loop is separately budgeted |
| Outage history | Persisted probe-state transitions | On change |
| Public IP | Netlink; external HTTPS echo (ipify, ident.me, SeeIP) per address family | Netlink event-driven; echo when the WAN page opens, cached `1 min` |
| DHCP lease | dhclient lease file `/run/dhclient/dhclient_<if>.leases` | Read on each Overview render |
| Speed test | Scheduled built-in providers, medians only ([WAN](20-internet.md)) | On by default: hourly once an internet connection is detected |
| Hosts | `RTM_GETNEIGH` plus Kea control socket for leases/reservations | `5–10 s` |
| New devices | First-seen MAC store | Event-driven |
| Top talkers | Bounded ctnetlink accounting or per-host nftables counters | `1–2 s`, subject to profiling |
| Events | `journald` and collector state changes | Event-driven |
| DNS | PowerDNS recursor control socket | `5–10 s` |
| DNSSEC | Synthetic known-signed and known-bogus lookups | Hourly |
| DHCP pool usage | Kea control socket (`stat-lease4-get`) | `30 s` |
| VPN | WireGuard genetlink / VICI socket | `5 s` |
| NTP | chrony cmdmon socket | `60 s` |
| Routing | FRR local sockets (JSON) | `10–30 s` |
| HA | keepalived signals plus `conntrack-sync` stats | Event-driven plus `10 s` |
| Firewall drops | nftables counters or `nflog` | `5 s` |
| Forwards / UPnP | NAT config, nftables DNAT counters, `miniupnpd` lease file | `30 s` |
| External exposure / RBL | Off-box scan / DNS blocklist lookup | Scheduled, never on page load |
| CPU, PSI, memory | `/proc` | `2 s` |
| Thermals | `hwmon` | `30 s` |
| Disk | `statfs` | `5 min` |
| Config state | Commit event plus running/saved config comparison | Event-driven plus `60 s` |
| Port errors and optics | ethtool netlink statistics / module EEPROM | `5 s` deltas / `60 s` |

Persisted stores required by the Overview include outage intervals, public-IP changes, first-seen MACs, and per-host daily byte totals. They must fit the `vyview.ring` retention budget (see the [roadmap](../../roadmap.md#4-decision-register)).

---

## UX & Consistency Constraints

- Every figure reconciles with its destination view (**One Truth**), including host counts, pool utilization, interface errors, and conntrack percentage.
- The first viewport identifies health state and a current WAN failure without requiring a scan of all root summaries.
- CLI output and copied prompt lines are never executed by the browser or server.
- Keep accessible text and exact values alongside color, icons, or status codes.
- Scheduled-check summaries state when a check last ran; a check that has never run is not passing.
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (pp. 14–15).
