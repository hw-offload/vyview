# Firewall Dashboard Principles Analysis

> Source: external research brief "Universal Firewall Dashboard Design Principles", supplied 2026-12-13 and stored verbatim in [`../reference/firewall-dashboard-principles-brief.md`](../reference/firewall-dashboard-principles-brief.md). The brief is generic firewall-UI research. It closes with recommendations for "VyOS interface development", but it does not reference vyview, its read-only boundary, or its single-router scope. This note maps each recommendation onto the canonical specs.

> **Disposition:** This is review evidence, not the authority for page behavior. Most of the brief is already specified. Its configuration-management, widget-customization and emerging-technology recommendations conflict with stated non-goals and are rejected. One clarification was added to the canonical specs: the `Ctrl/Cmd-K` palette does not replace the browser's `Ctrl/Cmd-F` find-in-page ([Dashboard Features](../ui/dashboard-features.md#1-interactive-behaviors)).

## 1. Brief in one paragraph

The brief surveys pfSense, FortiGate, SonicWall, PAN-OS, Cisco ASA/ASDM and OPNsense documentation, together with UX-agency and vendor blogs. It recommends:

- A security-first hierarchy, with critical alerts in the upper-left corner.
- Six metric categories: throughput, security indicators, system health, rules and policy, topology, and logging and audit.
- A drag-and-drop widget dashboard on a 12-column responsive grid.
- Three-level progressive disclosure.
- Role-based views for analysts, administrators and executives.
- Three-tier navigation organized by security function.
- Multi-dimensional search with boolean queries and saved filters.
- WCAG 2.2 AA, with color reinforced by patterns and labels.
- A green, amber, red, blue and gray status vocabulary.
- Minimum type sizes.
- Sub-second asynchronous updates.
- Preparation for AI/ML, 3D topology, voice and gesture control, cloud-native delivery and zero-trust views.

Its VyOS recommendations add rule management, bulk operations and contextual action menus.

## 2. Coverage against the current specs

| Brief item | Current spec | Verdict |
| --- | --- | --- |
| Security-first hierarchy; critical alerts where users look first (upper-left) | [Overview](../ui/pages/01-overview.md#2-verdict) verdict directly below the prompt header, with up to three linked reasons; first after the palette in the mobile order. Active alerts lead [Health & Alerts](../ui/pages/14-health-alerts.md). Principle 4, "From glance to depth", in [Product Overview](../architecture/overview.md#3-five-binding-ux-design-principles) | Covered. The verdict spans the top of the page instead of occupying a corner widget |
| Throughput, connection counts and packet rates at sub-second refresh | `5 Hz` feed for live throughput, per-core CPU/softirq and queue drops; `1 Hz` for other widgets ([refresh cadence policy](../ui/dashboard-features.md#1-interactive-behaviors)); conntrack occupancy on Overview | Covered |
| Security indicators: threat alerts, blocked-attack statistics, vulnerability status | Drop counters, explain-this-drop and scheduled exposure checks ([Firewall & NAT](../ui/pages/06-firewall-nat.md)); Security Check posture score with image age, certificate expiry and unexpected listening ports ([Health & Alerts](../ui/pages/14-health-alerts.md)) | Partially covered by design. There is no IDS/IPS or threat-intelligence feed because heavy on-box engines are a [non-goal](../architecture/overview.md#2-goals--non-goals), and there is no CVE inventory |
| System health: CPU/memory, uptime, temperature | [System](../ui/pages/11-system.md), the Overview KPI row, capability-gated sensors | Covered |
| Rule and policy status: active rules, hit counts, configuration compliance | Rule table with hit bars, last hit and never-matched markers; zone policy matrix; read-only Firewall Security Check ([Firewall & NAT](../ui/pages/06-firewall-nat.md)) | Covered. "Compliance" is a fixed read-only checklist, not a regulatory framework |
| Network topology: interface status, VPN, routing health | [Interfaces](../ui/pages/02-interfaces-list.md), [VPN](../ui/pages/07-vpn.md), [Routing](../ui/pages/05-routing.md), [Topology](../ui/pages/16-topology.md) | Covered |
| Logging and audit: recent events, alert summaries, change tracking | [Logs & Events](../ui/pages/13-logs-events.md); 90-day alert history in [Health & Alerts](../ui/pages/14-health-alerts.md); commit history in [Configuration](../ui/pages/12-configuration.md) | Covered |
| Drag-and-drop widget layouts, multiple widget instances | Fixed task-specific page layouts; pinned views and saved views with JSON import/export | Rejected (§3) |
| Progressive disclosure: overview, detail, forensic levels | Principle 4; Overview → lens or page → drawer (`?sel=`) and longer history ranges | Covered |
| 12-column grid, 16–24 px gutters, 3/2/1 columns for desktop/tablet/mobile | 4/8/12/12 columns at phone/tablet/desktop/wall breakpoints on a `4 px` scale that includes 16, 20 and 24 px ([Design System](../ui/design-system.md#5-layout-grid-density--breakpoints)); research gutters and widget counts do not override layout tokens ([Chart Craft](../ui/design-system.md#7-chart-craft)) | Covered. The brief's fixed column counts per device are not adopted |
| Role-based customization: analysts, administrators, executives | Personas P1–P6 ([Product Overview](../architecture/overview.md#4-target-personas)); comfortable, compact and wall densities; kiosk rotation | Adapted (§3) |
| Three-tier navigation by security function (Policies, Monitoring, Configuration, Reports) | VyOS configuration tree plus four cross-tree lenses ([Information Architecture](../ui/information-architecture.md#1-navigation-contract)); security views are "not a separate Security root" ([Firewall & NAT](../ui/pages/06-firewall-nat.md)) | Rejected (§3) |
| Rule management, configuration changes and bulk operations (70 % of tasks, per the brief) | No web mutations ([non-goals](../architecture/overview.md#2-goals--non-goals), [safety boundary](../ui/information-architecture.md#4-configuration-and-safety-boundary)); writes only through MCP `set → commit-confirm → save` ([Security & MCP](../architecture/security-and-mcp.md)) | Rejected |
| Multi-dimensional search, quick filters, boolean queries, saved filter sets | `Ctrl/Cmd-K` cross-entity palette with `\| match`, `\| no-match` and `\| count` ([CLI palette](../ui/information-architecture.md#2-cli-shaped-command-palette)); structured validated filters and server-side filtering above `2,000` rows ([tables](../ui/design-system.md#6-tables-units-motion--input)); `filter`, `sort`, `zone` and `sel` in the URL ([route and state contract](../ui/information-architecture.md#route-and-state-contract)); saved views | Covered, except a free boolean query language. Palette matching is deliberately not an unrestricted regular expression |
| WCAG 2.2 AA; `4.5:1` text contrast; patterns and labels with color | Contrast tests in both themes and under full-protanopia simulation; distinct status symbols plus text ([Design System](../ui/design-system.md#2-color-tokens)); axe gate ([success metrics](../architecture/overview.md#6-success-metrics)) | Covered and stricter |
| Keyboard: logical tab order, `Ctrl+F` for search, arrow keys | WCAG 2.2 AA keyboard access and visible focus; `Ctrl/Cmd-K` palette with keyboard navigation; `Space` pauses live updates; `Escape` closes the drawer; keyboard focus in the zone matrix and topology | Adapted (§3); the spec now states that `Ctrl/Cmd-F` stays native |
| Status colors: green, yellow/orange, red, blue, gray for inactive | `--ok`, `--warn`, `--crit`, `--info` and `--unknown`, each with its own symbol ([Design System](../ui/design-system.md#2-color-tokens)) | Covered, with one difference. Gray (`--unknown`) marks indeterminate status of a known entity; unavailable readings are hidden, not grayed ([page-state contract](../ui/pages/README.md#common-page-states--error-rules)) |
| Sans-serif type; at least 14 px body and 18 px key metrics | IBM Plex Sans body `16 / 24 px` (`14 / 21 px` for tables and secondary text); KPI values `22–28 px`, `40 px` on wall displays ([Design System](../ui/design-system.md#3-typography)) | Covered and exceeded |
| Sub-second loads, asynchronous updates, lazy loading, no full-page refresh | First paint warm `< 300 ms` / cold `< 600 ms` and update latency `< 1.5 s` ([success metrics](../architecture/overview.md#6-success-metrics)); one SSE stream with fragment patches; hidden-tab stream suspension; drawers and history loaded on demand | Covered |
| Configurable refresh intervals (pfSense) | Live update cadence in [Settings](../ui/pages/17-settings.md); per-source cadences in the refresh cadence policy | Covered globally. Per-widget intervals are rejected because they would break the single SSE stream |
| NOC and responsive layouts, dashboard types, VDOM segregation (FortiGate) | Wall density and kiosk rotation; per-VRF tables in [Routing](../ui/pages/05-routing.md) | Covered. VRF is the closest VyOS analogue to a VDOM |
| Field-level help and policy recommendations (PAN-OS) | Principles 2 and 5, "Explain, don't just show" and "No magic numbers"; source chips with the CLI equivalent ([Dashboard Features](../ui/dashboard-features.md#2-reusable-cross-page-widgets)); Firewall Security Check; advisory [AI Diagnostics](../ui/pages/19-ai-diagnostics.md) | Covered. Recommendations are advisory text, never apply actions |
| Interfaces that adapt to installed components (ASDM) | Capability-gated roots and views (binding principle 4 in [Information Architecture](../ui/information-architecture.md#1-navigation-contract)); [page-state contract](../ui/pages/README.md#common-page-states--error-rules) | Covered |
| AI/ML alert prioritization, incident summaries, chatbot queries | Operator-triggered, advisory-only [AI Diagnostics](../ui/pages/19-ai-diagnostics.md); opt-in MCP interface | Partially covered by design. No prompt runs automatically, and there is no predictive threat scoring |
| Interactive drill-down charts with sub-second refresh | Synchronized crosshairs, brush-to-zoom, drawers, `5 Hz` live chart ([Dashboard Features](../ui/dashboard-features.md#1-interactive-behaviors)) | Covered |
| 3D network topology | Layered L2/L3 SVG map in [Topology](../ui/pages/16-topology.md); chart rules exclude 3D perspective ([Dashboard Features](../ui/dashboard-features.md#3-chart-selection-and-integrity)) | Rejected |
| Cloud-native, API-first, zero-footprint browser interface | Browser-only UI with zero CDN dependencies; `/metrics` and MCP as machine interfaces | Zero-footprint browser and APIs covered. Cloud delivery is rejected: internet-facing exposure is a non-goal |
| Voice and gesture control for mobile analysts | Phone layout with `44 × 44 CSS px` touch targets | Rejected |
| Zero-trust continuous verification, micro-segmentation maps | Zone policy matrix; IT/OT zone visibility for persona P6 | Out of scope beyond the read-only zone matrix |

## 3. Adopt, adapt, reject

**Already adopted before this review:**

- A security-first verdict.
- The six metric categories, within the read-only boundary.
- Progressive disclosure.
- WCAG 2.2 AA with non-color cues.
- The semantic status vocabulary.
- Asynchronous fragment updates.
- Capability-driven rendering.
- Context help through source chips and plain-language explanations.

**Adapted:**

1. **Critical alerts first.** A full-width verdict sits below the prompt header instead of an upper-left widget, and comes first after the palette on phones.
2. **Role-based views.** Personas, density modes, kiosk rotation and pinned or saved views replace per-role dashboards. vyview serves one router and one operator group.
3. **Keyboard search.** `Ctrl/Cmd-K` opens the cross-entity palette. The browser's `Ctrl/Cmd-F` find-in-page stays native, as stated in [Dashboard Features](../ui/dashboard-features.md#1-interactive-behaviors). Overriding it would break a browser feature that operators and assistive technology rely on.
4. **Refresh intervals.** One live-update cadence setting plus per-source cadences replaces per-widget timers.
5. **Saved filters.** URL query state plus saved views replaces a separate saved-filter store.

**Rejected or out of scope:**

- **Drag-and-drop widget grids and multiple widget instances.** These were already rejected in [Overview Benchmark Analysis](overview-benchmark-analysis.md#3-adopt-defer-reject), which records OPNsense's per-widget fetch slowdowns and lost layouts as counter-evidence.
- **Primary navigation by security function.** It conflicts with the VyOS-native map ([VyOS-Native IA Research](vyos-native-ia-research.md)). The four lenses already provide task-oriented entry points.
- **Rule management, bulk operations, configuration changes, and contextual menus that act on the router.** The web UI is read-only by construction. Contextual actions are limited to copy, export and deep links.
- **Keyboard shortcuts that mutate state.** The cited Aufait page's own examples are blocking an IP and escalating an incident.
- **Executive compliance reporting.** vyview maps no compliance framework. Prometheus `/metrics` is the integration point for external reporting.
- **3D topology, voice and gesture control, cloud-native delivery, and zero-trust trust-score displays.**
- **Predictive threat analytics** beyond the existing `median ± k·MAD` baseline band.

## 4. Evidence limits

The cited pages were checked on 2026-12-13. The following claims did not appear on them and should be treated as unverified:

- The 60 / 25 / 10 / 5 % task split (ManageEngine).
- The 85 % false-positive reduction and 72-hour advance warning (BuzzClan).
- The 40–60 % reduction in mean time to resolution (Securonix).
- The 23 % improvement in network comprehension (nuPSYS). Both nuPSYS pages are marketing for its own 3D visualization product.
- "40 % of security analysts" on mobile, which has no citation.

Other limits:

- The Aufait page recommends a critical alert section "at the top of the interface". The "upper-left corner" wording and `Ctrl+F` are not on that page.
- The Cisco ASDM page cited for the 10-second status interval returned HTTP 403, so that interval is unverified. pfSense documents a 10-second default refresh for its traffic graph widget, adjustable in widget settings.
- The vendor documentation cited is several major releases old: FortiGate 6.2, ASDM 7.1/7.2, PAN-OS 10.1, SonicWall 7.1, Firepower 6.5.
- Most sources are UX-agency blogs and vendor marketing. None is a usability study of firewall dashboards.
- The brief's layouts, roles and task mix describe enterprise firewalls with several administrators. vyview's personas (P1–P6) operate a single router.
