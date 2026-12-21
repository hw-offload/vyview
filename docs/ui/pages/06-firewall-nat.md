# Firewall & NAT

> **Primary Questions:** *"What traffic is allowed or blocked, which rules are actually hit, and is my firewall safe?"* · **Routes:** `/firewall`, `/nat`

> **Navigation:** Saved `firewall` and `nat` paths stay in Configuration. The [target navigation catalogue](../information-architecture.md#target-navigation-catalogue) places operational policy views under `firewall`, translations and supported rule views under `nat` / `nat66`, flowtable counters under `firewall › flowtables`, and exposure results under `wan › exposure`; flowtable status may also link to [System › Offload](11-system.md#component-pages). The preview's operational `nat` item is separate from `conntrack`: **Rules** lists the configured `nat` (NAT44), `nat66` and `nat64` rules, and **Translations** the SNAT/DNAT translations observed in the available connection-tracking snapshot. Firewall Log, rule counters, port forwards/UPnP, and exposure checks remain views of supported sources, not a separate Security root. The Firewall Log offers an **explain this drop** view showing the matching rule and state notes such as out-of-state `TCP:FA`. Exposure checks are scheduled, off-box where they need an outside vantage point, and reported as exception chips on Overview; they never run on page load. Firewall drop spikes alert only when LAN-sourced or when the rate changes suddenly; WAN-inbound drop noise stays a sparkline.

---

## Layout & Key Views

Presents VyOS `nftables` policies in a familiar **FortiGate / OPNsense policy-table layout** to lower the barrier for users coming from other vendors — with **no duplicate matrix tab or generic Records block**:

- **Zone Policy Matrix (Above or Beside Rule Table):** Clicking any directional zone cell (e.g., `LAN → IoT`) immediately filters the rule table below without page jumps (`?zone=LAN--IoT`), highlights the active cell, and displays **real drop/accept counters on the default policy rule** so default drops reconcile cleanly with the `"Dropped packets"` KPI tile.
- **One Dense Grouped Rule Table:**
  - Preserves strict numeric rule evaluation order by default.
  - Supports a **comfortable / compact density toggle** (40+ rules visible on wide screens), grouped by chain or zone pair with collapsible headers (`"WAN → LAN · 12 rules · default drop"`).
  - Per row: relative **hit bar** alongside packet/byte totals, **last hit** (`"2 min ago"`, `"never"`), **never-matched cleanup marker** (`"never hit in 30 d"`), and compact icons for `log` and `state` instead of wide text columns.
- **Subviews:** `Zones` (zone matrix, shown only when zones are configured), `Rules` (grouped under one header per named chain or base hook, e.g. `IPv4 WAN-IN`, `IPv4 forward filter`), `Groups` (address, network, port, interface and other group kinds, one header per kind), and `Flowtables` (shown only when a flowtable is configured or present in nftables). The read-only security checklist lives in [Health › Security posture](14-health-alerts.md), not as a firewall subview.
- **Groups, NAT/NAT66 & Flowtables:** Address/network/port/domain groups with where-used links; desired SNAT/DNAT/NAT66 rule tables when supported sources exist; hardware/software flowtable offload counters (`[OFFLOAD]` / `[HW_OFFLOAD]`); active translations link to the separate `nat` view. Do not infer configured rules from conntrack translations.
- **NAT rules (preview, `/nat`):** Destination, static and source rules from the saved configuration, grouped in that order and sorted by rule number, with interface, protocol, source, destination, translation and description. Group headers name the translation: NAT44, NAT66 or NAT64. A NAT64 rule shows its pool addresses, ports and protocols as the translation. Disabled and excluded rules stay in the list and are labelled. The tab needs no connection-tracking source and shows no hit counters. CGNAT rules are not listed; VyOS has no NAT46 configuration.

---

## Policy-Reading Guardrails

The views show the policy the router evaluates, in the order it evaluates it ([Firewall GUI Blueprint Analysis](../../reviews/firewall-gui-blueprint-analysis.md)):

- **Effective policy by default.** Rules VyOS generates, such as `global-options state-policy` rules, zone jump rules, and each chain's default action, appear as labelled rows (`generated`) at their evaluation position, joined from the nftables ruleset. They are never hidden behind a toggle; a collapsed group states how many generated rows it holds.
- **Order honesty.** No grouping, filter or sort hides first-match order. Groups other than chain cover only contiguous runs; a group that resumes later repeats its header. Any sort other than evaluation order shows a `not evaluation order` notice and keeps the rule number visible.
- **Explicit router zone and posture.** The zone matrix shows the `local-zone` as its own row and column, labelled as the router itself. Each cell and chain header states its default action with symbol and text. Above `12` zones, the matrix becomes a filterable zone-pair list using the same `?zone=` state.
- **Resolvable groups.** A group's drawer flattens nested `include` groups and shows the path to each member. Dynamic and domain groups show the members present in their nftables sets, with the read time. Where-used covers every configuration path that references the group, including NAT, policy routes and zones; a group is marked unused only when that scan is complete for the current saved configuration.
- **NAT packet order.** Wherever filter and NAT rules appear together, including explain-this-drop, a packet-order cue shows DNAT (prerouting) before the filter and SNAT (postrouting) after it. Addresses carry `pre-NAT` or `post-NAT` labels: forward and input rules match the translated destination and the original source.
- **Advisory analysis.** Rules fully covered by an earlier rule are marked `shadowed`, and rules that duplicate one are marked `redundant`, with a plain-language reason naming the earlier rule. When the outcome depends on runtime state such as conntrack, dynamic sets or interface groups, the marker says `cannot tell`. The same applies to NAT rules. Markers never imply an action.
- **Plain-language rows.** Each rule has a one-line summary beside its technical columns, for example `Allow TCP 443 from LAN to web-servers, new connections`. Disabled rules stay in place, dimmed and labelled `disabled`.
- **Log to rule.** A firewall log line links to its rule row; returning from the rule or the log keeps the table's scroll, filters and selection (URL state). A rule's drawer lists its recent log lines when the rule logs.

---

## Data Sources & Cadence

- **Rule & default-policy counters:** `google/nftables` netlink (`vyview-probe`) joined to VyOS rules by comment/handle every `5 s`. History capped at top `120` rules + pinned rules.
- **Flowtables:** `10 s`.

---

## UX & Consistency Constraints

- Default-policy drop totals and rule counters must reconcile identically between the Zone Matrix, Rule Table, and KPI tiles (**One Truth**).
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (p. 18).
