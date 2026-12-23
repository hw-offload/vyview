# Visual Asset & Icon Inventory

> Semantic acquisition and design checklist for the complete planned GUI. IBM Carbon is the selected SVG source; the broader catalogue remains a backlog, not a claim that every planned feature is implemented.

**Inventory:** 260 semantic icon slots in 10 categories, 41 non-icon visual components, and a complete 25-symbol legacy migration map. Slots can share drawings; optional extensions are marked P2.

## 1. Review Findings & Scope

- The tracked [icon sources](../../icons/README.md) define the implemented set. The semantic catalogue below extends beyond that subset and is not a request to ship unused artwork.
- The [original brief](../reference/brief-extracted.txt) section 6.8 and Appendix D already call for search, time, copy, export, pin, theme, status, wireless, and other symbols beyond the current manifest. Canonical page specs add OT devices, physical ports, redundancy, service/socket health, security checks, and acceleration.
- Navigation, copy controls, interface types, and status symbols now share the icon sprite. Data-driven charts and topology remain purpose-built SVG/canvas, not icon-library drawings.
- One redistributable set of Carbon-derived and original drawings replaces the private/public drawing split. The legacy mapping and comparison galleries remain useful selection evidence.
- **Icons alone will not make the GUI appealing.** Its strongest visual assets should be the port strip, readable charts, topology, diagnostic chain, and precise status/typographic hierarchy. Avoid decorative pictures inside dense operational views.

**Authority:** current [page specs](pages/README.md), [information architecture](information-architecture.md), [design system](design-system.md), [shared widgets](dashboard-features.md), and [roadmap](../roadmap.md) take precedence over historical mockups and review logs. In particular, keep IBM Plex typography, flat square panels, and no flashing/animation on telemetry updates.

**Boundary:** the [design system](design-system.md#4-iconography) defines the active Carbon build contract; this catalogue does not imply full feature implementation. No router-edit, reboot, process-kill, rule-delete, VPN-disconnect, secret-reveal, or manual-failover action assets are needed.

## 2. How to Use the Inventory

Each `icon-*` name is a **semantic ID**, not an upstream vendor icon name. Only IDs with a source in [`icons/`](../../icons/README.md) are implemented; the remaining names are proposed. Keep application references independent of the source library.

| Priority | Meaning |
| --- | --- |
| **P0** | Foundation: shell, accessibility/status vocabulary, and core MVP visual coverage. |
| **P1** | Full planned product: acquire before its owning page/feature ships; not a claim that the feature belongs in v0.1. |
| **P2** | Extended device recognition or optional polish. Use only with reliable data and a real UI need. |

Within each table, priority is inherited from the heading unless overridden. Every row is a separately addressable semantic slot. Several slots may deliberately reuse one SVG drawing; the inventory is **not** a demand for a unique drawing per row. Conversely, light/dark, hover, selected, disabled, and severity variants should generally use styling, not duplicate SVG files.

Acquisition shorthand: **import** generic UI symbols from one compatible open set; **make** product-specific network/OT pictograms and data-driven diagrams; **compose** a base icon with a shared state badge where that is legible. Never trace or redistribute Pro artwork as a route to independence.

### Supplied review: semantic direction

The supplied icon review adds useful meaning-level guidance to the catalogue. Treat these as design directions for the proposed semantic slots, not as evidence that an icon or feature is already implemented:

- Keep neighboring concepts visually distinct: a firewall is a literal policy barrier, not a generic security shield; a security zone may use a neutral shield, never a checkmark that implies approval. Firewall chains, established connections, link state, and conntrack each need distinguishable metaphors.
- Make relationships and direction legible: distinguish a peer from a user, an endpoint from a tunnel, source NAT from destination NAT, and aggregation from a single link. Keep IPv4 and IPv6 on a shared address visual where text labels already communicate the family.
- Match the drawing to the physical or abstract object: a recognizable RJ45 differs from an SFP cage; a VLAN, bridge, bond, tunnel, and overlay should not collapse into the same generic network glyph. Use custom, original artwork where a generic glyph cannot communicate a physical port or OT device clearly.
- Reflect operational context without overloading state icons: local/authoritative and remote/recursive services, a system unit and its socket, a running container and its image, and a VPN peer and endpoint are separate concepts. A stale handshake should read as age; heartbeat, failover, and split-brain need distinct meanings.
- Prefer data-specific chart marks for metrics and graphs, with labels and patterns doing the work that an abstract decorative icon cannot. Maintain the shared status-symbol-plus-text rule; emphasis must not depend on a second icon font.

The review's Font Awesome Pro Classic, Tabler, Codicons, Carbon, and custom-SVG preferences are candidate-source suggestions only. The active router source remains the tracked Carbon-style set defined in the [Design System](design-system.md#4-iconography); use the galleries to compare metaphors without importing other libraries' artwork into the router sprite. In particular, never put licensed Pro artwork in public gallery output or a deployed build.

## 3. Icon Catalogue

### A. Navigation & Page Identity — P0

Use the same identity in the rail, command palette, mobile navigation, page heading where useful, and relevant empty states. Interface Detail reuses Interfaces; NAT reuses Connections or Firewall according to context.

| Semantic ID | Meaning / visual direction | Primary placement |
| --- | --- | --- |
| `icon-overview` | App tile grid (Carbon `apps`) | Overview |
| `icon-health` | Pulse / operational health | Health & Alerts |
| `icon-interfaces` | Interface definition (Carbon `interface--definition`) | Interfaces and interface detail |
| `icon-clients` | Endpoint devices (Carbon `devices`) | Traffic & Clients |
| `icon-connections` | Bidirectional flow | Conntrack & NAT |
| `icon-routing` | Switching paths (Carbon `switch`) | Routing |
| `icon-firewall` | Brick firewall barrier (Carbon `firewall--classic`), not generic VPN lock | Firewall & NAT |
| `icon-vpn` | Locked tunnel | VPN hub |
| `icon-qos` | Queue / adjustment sliders | QoS |
| `icon-topology` | Connected graph nodes | Topology |
| `icon-redundancy` | Paired paths / takeover | Redundancy; P1 |
| `icon-services` | Connected service nodes (Carbon `microservices--1`) | Services |
| `icon-acceleration` | Chip / fast path | Dataplane / Acceleration |
| `icon-system` | Server hardware (Carbon `bare-metal-server--01`) | System |
| `icon-configuration` | Config document / code | Configuration |
| `icon-logs` | Catalog of records (Carbon `catalog`) | Logs & Events |
| `icon-diagnostics` | Probe / pulse with inspection | Diagnostics |
| `icon-settings` | Gear | Settings |

### B. Shell, Navigation Controls & Session — P0

| Semantic ID | Meaning / visual direction | Placement |
| --- | --- | --- |
| `icon-search` | Magnifier | Global search and local table search |
| `icon-command` | Keyboard command / command palette | CLI-aware palette |
| `icon-menu` | Menu lines | Mobile navigation trigger |
| `icon-more` | Ellipsis | Overflow and mobile More |
| `icon-close` | Cross | Drawer, sheet, palette close |
| `icon-chevron-left` | Small left chevron | Back / previous |
| `icon-chevron-right` | Small right chevron | Breadcrumb / next / collapsed tree |
| `icon-chevron-up` | Small up chevron | Collapse / ascending control |
| `icon-chevron-down` | Small down chevron | Expand / dropdown |
| `icon-sidebar-collapse` | Collapse rail | Desktop shell |
| `icon-sidebar-expand` | Expand rail | Collapsed shell |
| `icon-external-link` | Arrow leaving square | External documentation |
| `icon-update` | Arrow rising out of an outline (Carbon `upgrade`) | Header chip: newer vyview release available |
| `icon-permalink` | Chain link | Share page, event, selected drawer |
| `icon-pin` | Pin | Save view / pin topology node |
| `icon-unpin` | Pin with removal indicator | Remove local pin |
| `icon-fullscreen` | Outward corners | Charts / kiosk |
| `icon-exit-fullscreen` | Inward corners | Leave enlarged view |
| `icon-user` | Person | Session menu / commit author |
| `icon-sign-in` | Enter doorway | Authentication |
| `icon-sign-out` | Leave doorway | End session |
| `icon-keyboard` | Keyboard | Shortcut hints |
| `icon-help` | Question in circle | Explanations / offline help |
| `icon-theme-dark` | Moon | Dark appearance |
| `icon-theme-light` | Sun | Light appearance |
| `icon-theme-system` | Display with adaptive theme | Follow operating system |
| `icon-density-comfortable` | Widely spaced rows | Table/display density |
| `icon-density-compact` | Closely spaced rows | Dense tables |
| `icon-display-wall` | Large display | Wall density / kiosk |
| `icon-reduced-motion` | Still frame / motion suppressed | Accessibility preference |

### C. Time, Data, Tables & Chart Controls — P0

| Semantic ID | Meaning / visual direction | Placement |
| --- | --- | --- |
| `icon-clock` | Clock | Data age, time range, uptime |
| `icon-calendar` | Calendar | Absolute date range |
| `icon-timezone` | Globe with clock | Timezone preference |
| `icon-live` | Static broadcast / live indicator | Streaming status; never pulsing |
| `icon-pause` | Pause bars | Freeze local live view |
| `icon-resume` | Play triangle | Resume live view, not service start |
| `icon-play` | Play triangle in a circle (Carbon `play--outline`) | Bandwidth: run one provider's speed test now |
| `icon-refresh` | Circular arrow | Reload read-only snapshot |
| `icon-history` | Clock with return arrow | Past alerts, commits, events |
| `icon-compare` | Parallel periods / compare | Previous-period overlay |
| `icon-copy` | Overlapping documents | IP/MAC/CLI/line copy |
| `icon-copy-done` | Clipboard with check | Successful copy feedback |
| `icon-export` | Arrow out of document | CSV/JSON/PNG export |
| `icon-import` | Arrow into document | Local saved-view JSON only |
| `icon-document` | Plain document | Export/download item |
| `icon-image` | Image frame | PNG chart export |
| `icon-filter` | Funnel | Structured filters |
| `icon-filter-clear` | Funnel with cross | Clear local filters |
| `icon-sort` | Opposed vertical arrows | Sortable table heading |
| `icon-sort-ascending` | Up arrow with ordered lines | Ascending sort |
| `icon-sort-descending` | Down arrow with ordered lines | Descending sort |
| `icon-columns` | Vertical column divisions | Column chooser |
| `icon-view-table` | Grid of rows | Flat view / accessible chart data |
| `icon-view-tree` | Indented branching rows | Hierarchy view |
| `icon-view-chart` | Axes and line | Trend/chart view |
| `icon-zoom-in` | Magnifier plus | Chart / topology |
| `icon-zoom-out` | Magnifier minus | Chart / topology |
| `icon-fit-view` | Corners enclosing content | Fit topology / reset chart extent |
| `icon-pan` | Hand | Map movement |
| `icon-legend` | Key with swatches | Map/chart explanation; P1 |
| `icon-baseline` | Line with envelope | Baseline/anomaly toggle; P1 |

### D. Shared Status & Evidence Vocabulary — P0

Do not conflate health, activity, severity, feature availability, or link type. An idle client may be healthy; an unconfigured VPN is not a failure.

| Semantic ID | Shape / meaning | Placement |
| --- | --- | --- |
| `icon-status-ok` | Circle with check | Healthy, pass, connected |
| `icon-status-warning` | Triangle with exclamation | Degraded, warning |
| `icon-status-critical` | Square with cross / emphatic failure shape | Critical, failed |
| `icon-status-info` | Diamond with information mark | Informational notice |
| `icon-status-unknown` | Hollow circle with question | Unknown / never observed |
| `icon-status-stale` | Clock with age marker | Last-known data past cadence |
| `icon-status-unavailable` | Broken connection | Source unreachable |
| `icon-status-unsupported` | Slashed capability/module | Unsupported hardware or feature |
| `icon-status-unconfigured` | Empty outlined module | Feature available but not configured |
| `icon-status-disabled` | Slashed circle | Explicitly disabled |
| `icon-status-standby` | Outlined pause/hold marker | Backup WAN / standby role |
| `icon-status-idle` | Hollow activity marker | No recent activity; not offline |
| `icon-status-recovered` | Check with return arrow | Recovered alert / event |
| `icon-status-partial` | Half-complete evidence marker | Some collectors failed |
| `icon-read-only` | Eye / locked document | GUI safety boundary |
| `icon-redacted` | Masked document / lock | Secret omitted; never reveal |
| `icon-privacy` | Shield with identity marker | Randomized MAC / privacy mode |
| `icon-acknowledged` | Check on notification | Browser-local acknowledgment |
| `icon-threshold` | Line with boundary mark | Explicit warning/alarm limit |
| `icon-drift` | Offset parallel lines | Configured vs. running mismatch |

### E. Interfaces, Addressing & Network Objects — P1

Physical connector pictograms must be recognizable at small sizes. Port-strip drawings in section 5 are larger, separate assets.

| Semantic ID | Meaning / visual direction | Placement / note |
| --- | --- | --- |
| `icon-port-ethernet` | RJ45 socket | Copper interface type; P0 |
| `icon-port-sfp` | SFP/SFP+ cage | Fiber-capable interface / optics |
| `icon-fiber` | Fiber pair / light path | Optical medium |
| `icon-vlan` | Layer stack with tag | VLAN / SVI; P0 |
| `icon-bridge` | Connected L2 segments | Bridge master; P0 |
| `icon-bond` | Multiple links joined | Bond / LACP; P0 |
| `icon-pppoe` | Access session / plug | PPPoE interface; P0 |
| `icon-tunnel` | Dashed enclosed path | GRE, VXLAN and other tunnels |
| `icon-loopback` | Returning arrow | Loopback; P0 |
| `icon-interface-dummy` | Dashed virtual port | Dummy / control interface |
| `icon-vrf` | Separated route domains | VRF selectors / interface membership |
| `icon-address` | Address tag | IP address stack |
| `icon-mac-address` | Chip/address label | L2 identity |
| `icon-prefix` | Network block / CIDR | Prefix delegation and routes |
| `icon-gateway` | Exit node | Default gateway |
| `icon-neighbor` | Two neighboring nodes | ARP/NDP/LLDP evidence |
| `icon-download` | Downward transfer arrow | Human Download / RX where appropriate |
| `icon-upload` | Upward transfer arrow | Human Upload / TX where appropriate |
| `icon-bidirectional` | Opposing transfer arrows | RX+TX / NAT flow; P0 |
| `icon-link-connected` | Joined cable | Link up |
| `icon-link-disconnected` | Broken cable | No carrier / link down |
| `icon-link-flap` | Cable with transition mark | Link interruption event |
| `icon-link-speed` | Link with speed ticks | Negotiated speed / duplex |
| `icon-packet-error` | Packet with cross | CRC / corruption; not policy drop |
| `icon-packet-drop` | Packet leaving path | Drops / queue loss |
| `icon-optical-power` | Beam with level marker | RX/TX dBm |
| `icon-voltage` | Electrical potential mark | SFP voltage |
| `icon-current` | Current / bias indicator | Laser bias current |

Use text chips for `IPv4`, `IPv6`, `GUA`, `ULA`, `LLA`, `MTU`, `L2 member`, and `via <underlay>`. Separate custom glyphs for each abbreviation would be harder to learn.

### F. Topology & Client Device Pictograms — P1 Unless Marked

These are shared by inventory rows, search hits, details, and topology nodes. **Do not infer a device class from OUI alone.** Prefer explicit discovery evidence; otherwise use `icon-device-unknown`. P2 types extend recognition, not discovery requirements.

| Semantic ID | Device / visual direction | Coverage |
| --- | --- | --- |
| `icon-internet` | DNS services globe (Carbon `dns-services`) | Internet / ISP |
| `icon-router` | Flat router chassis | Local router / peer router; P0 |
| `icon-switch` | Ported rack switch | LLDP switch |
| `icon-access-point` | AP with radio arcs | LLDP / integrated AP |
| `icon-modem` | Access modem | DSL / cable WAN edge |
| `icon-ont` | Optical terminal | Fiber WAN edge |
| `icon-site` | Remote building | Site-to-site VPN endpoint |
| `icon-client-group` | Group of endpoint nodes | Segment / collapsed clients |
| `icon-laptop` | Hinged portable computer | Client type |
| `icon-desktop` | Monitor and base | Workstation |
| `icon-server` | Rack server | Server / container host; P0 |
| `icon-nas` | Multi-bay storage | NAS / backup traffic |
| `icon-phone` | Handset device | Mobile client; P2 |
| `icon-tablet` | Tablet | Mobile client; P2 |
| `icon-printer` | Printer | Office client; P2 |
| `icon-camera` | Security camera | IoT / surveillance; P2 |
| `icon-television` | TV | Media client; P2 |
| `icon-game-console` | Console/controller | Gaming client; P2 |
| `icon-iot-device` | Small connected appliance | Generic IoT |
| `icon-plc` | Industrial controller with I/O | OT asset |
| `icon-hmi` | Industrial operator panel | OT console; P2 |
| `icon-industrial-io` | Terminal block / I/O module | Remote I/O; P2 |
| `icon-industrial-drive` | Motor/drive module | OT drive; P2 |
| `icon-sensor` | Probe / sensing element | Field sensor; P2 |
| `icon-industrial-robot` | Articulated arm | OT robot; P2 |
| `icon-device-unknown` | Neutral endpoint outline | Unknown device; never a failure symbol |

Topology modifiers are **compositions**, not new device drawings: managed/discovered, client count, health, offload, pinned, and selected. Wired/Wi-Fi/tunnel must remain separately labelled connection properties, not guessed from a laptop/phone pictogram.

### G. Routing, Firewall, VPN & Redundancy — P1

| Semantic ID | Meaning / visual direction | Placement |
| --- | --- | --- |
| `icon-route-static` | Fixed path | Static routes |
| `icon-route-dynamic` | Branching adaptive paths | BGP / OSPF summaries |
| `icon-route-lookup` | Path with magnifier | Longest-prefix result |
| `icon-next-hop` | Node with forward arrow | Winning FIB route |
| `icon-ecmp` | Equal parallel paths | Multipath routing |
| `icon-routing-peer` | Linked routers | BGP / OSPF / BFD neighbor |
| `icon-route-churn` | Path with change ticks | Route transition events |
| `icon-policy-route` | Path through rule | PBR |
| `icon-rule-accept` | Check through barrier | Accept action |
| `icon-rule-drop` | Packet stopped at barrier | Silent drop action |
| `icon-rule-reject` | Packet returned from barrier | Reject action, distinct from drop |
| `icon-rule-log` | Document with event mark | Logging enabled compact column |
| `icon-rule-stateful` | Linked state steps | Stateful-match compact column |
| `icon-rule-unused` | Unused rule / clock | Never matched in named window |
| `icon-rule-group` | Grouped policy objects | Address/network/port/domain groups |
| `icon-nat` | Address translation path | SNAT / DNAT / NAT66; directions in text |
| `icon-flowtable` | Flow through table | Software/hardware flowtable |
| `icon-security-check` | Shield with checklist | Firewall and router posture |
| `icon-exposed-service` | Open port in shield | Unexpected WAN exposure/listener |
| `icon-dns-bypass` | DNS path around resolver | Resolver-bypass evidence |
| `icon-key-public` | Key with public marker | WireGuard public key / identity |
| `icon-handshake` | Joined peer ends | WireGuard handshake age |
| `icon-encryption` | Locked packet | IPsec crypto verification |
| `icon-rekey` | Key with circular arrow | IKE/child SA rekey timer |
| `icon-certificate` | Certificate document | TLS expiry / security evidence |
| `icon-high-availability` | Paired routers | VRRP group |
| `icon-state-sync` | Mirrored state / arrows | conntrack-sync |
| `icon-wan-failover` | Alternate WAN branch | Active vs. standby path |
| `icon-ring` | Connected ring | MRP |
| `icon-ring-open` | Broken ring | Ring-open event |
| `icon-blocked-link` | Link with stop bar | MRP intentionally blocked port |

Reuse shared status icons for pass/fail and peer states. Use text badges for `BGP`, `OSPF`, `OSPFv3`, `BFD`, `RIB`, `FIB`, `ACTIVE`, `BACKUP`, `FAULT`, `MRM`, `MRC`, `VRID`, and VPN technology names; no bespoke logo is required.

### H. Services & Source Transparency — P1

| Semantic ID | Meaning / visual direction | Placement |
| --- | --- | --- |
| `icon-container` | Container registry (Carbon `container-registry`) | Podman workloads |
| `icon-container-image` | Layered package | Image/tag identity; not lifecycle control |
| `icon-dhcp` | Address assignment | Kea DHCPv4/v6 |
| `icon-address-pool` | Partitioned address block | Pool used/free |
| `icon-lease` | Address document with clock | Lease / expiry / reservation |
| `icon-dns` | Name-to-address nodes | PowerDNS / DNS probe |
| `icon-cache` | Reused data block | DNS cache hit ratio |
| `icon-time-sync` | Clock with sync arrows | Chrony / NTP |
| `icon-precision-clock` | Clock with reference ticks | PTP / PHC offset |
| `icon-terminal` | Command prompt | SSH session / copyable CLI; P0 |
| `icon-discovery` | Neighbor broadcast | LLDP / mDNS |
| `icon-router-advertisement` | Router announcing prefix | IPv6 RA |
| `icon-dynamic-dns` | DNS with update arrows | DDNS mismatch |
| `icon-port-mapping` | Port-to-port translation | UPnP / NAT-PMP |
| `icon-metrics` | Metric sample bars | SNMP / Prometheus endpoint |
| `icon-socket` | Joined local socket ends | Control-socket availability |
| `icon-source-netlink` | Kernel-to-network link | Collection mechanism |
| `icon-source-file` | File/document | `/proc`, `/sys`, config source; P0 |
| `icon-source-api` | Connected request/response | Socket/API evidence |
| `icon-collector` | Samples entering pipeline | Collector tick / parser health |
| `icon-mcp` | Generic assistant connector | MCP status and commit source |

Technology names are text, not logos: Kea, VICI, Podman, D-Bus, PowerDNS, Chrony, Prometheus, WireGuard, IPsec, OpenVPN, Tailscale, ZeroTier, and MCP. A generic connector is not an official MCP trademark.

### I. QoS, Acceleration, System & Storage — P1

| Semantic ID | Meaning / visual direction | Placement |
| --- | --- | --- |
| `icon-cpu` | Processor | CPU/load KPI; P0 |
| `icon-memory` | Memory module | RAM KPI; P0 |
| `icon-temperature` | Thermometer | Named CPU/PCB/SFP sensor; P0 |
| `icon-fan` | Fan blades | RPM / cooling |
| `icon-storage` | Storage device | Partition usage; P0 |
| `icon-emmc` | Flash package | eMMC wear / remaining life; P0 |
| `icon-usb-storage` | USB storage device | External data path |
| `icon-datastore` | Data cylinder / ring store | `vyview.ring` self-health |
| `icon-storage-integrity` | Data block with check | Superblocks, torn slots |
| `icon-write-rate` | Storage with incoming marks | Host writes / MB per day |
| `icon-boot-image` | Bootable image/package | Installed VyOS versions; P0 |
| `icon-boot-current` | Running-image pointer | Currently running image |
| `icon-boot-next` | Next-image pointer | Default next boot |
| `icon-process` | Process/task | Top CPU/RSS processes; P0 |
| `icon-system-unit` | Service unit block | systemd status |
| `icon-kernel` | Core with modules | Kernel / drivers / firmware |
| `icon-interrupt` | Interrupt branches | IRQ/softirq distribution |
| `icon-pressure` | Compressed resource bars | Linux PSI |
| `icon-queue` | Ordered packet queue | HW queues / SW qdisc |
| `icon-shaper` | Flow through limiter | Ingress/egress shaper |
| `icon-latency` | Clock on path | Delay / RTT |
| `icon-jitter` | Uneven timing ticks | Jitter |
| `icon-packet-loss` | Missing packet in sequence | Probe loss |
| `icon-ecn` | Packet with congestion mark | ECN, distinct from drop |
| `icon-traffic-bulk` | Bulk data blocks | CAKE Bulk tin |
| `icon-traffic-best-effort` | Neutral packet | CAKE Best Effort tin |
| `icon-traffic-video` | Video frame | CAKE Video tin |
| `icon-traffic-voice` | Audio waveform | CAKE Voice tin |
| `icon-hardware-path` | Packet through chip | HW offload |
| `icon-software-path` | Packet through processor path | Kernel/SW forwarding |
| `icon-offload-bypass` | Path around queue | CAKE bypass share |
| `icon-crypto-accelerator` | Chip with lock | CAAM/QAT |
| `icon-buffer-pool` | Pool of packet buffers | BMan free / used |
| `icon-zero-copy` | Direct buffer-to-path | AF_XDP ZC |
| `icon-shunt` | Diverted branch | Suricata shunt explanation |

`ASK2`, `VPP`, `Flowtable`, `AF_XDP`, `ZC`, `CAAM`, `QAT`, `HW`, `SW`, queue IDs, CPU core IDs, and bufferbloat grades A-F remain text badges. Use generic queue/tin icons with text for additional CAKE modes, not an icon per DSCP code.

### J. Configuration, Events & Diagnostics — P1

| Semantic ID | Meaning / visual direction | Placement |
| --- | --- | --- |
| `icon-config-tree` | Config hierarchy | Configuration tree |
| `icon-code` | Code brackets | One `set` block / CLI equivalent; P0 |
| `icon-json` | Braces / structured document | JSON view / export |
| `icon-diff` | Parallel changed documents | Two-revision diff; P0 |
| `icon-diff-added` | Plus in margin | Added config line |
| `icon-diff-removed` | Minus in margin | Removed config line; not delete action |
| `icon-diff-changed` | Change marker | Modified field / masked secret changed |
| `icon-commit` | Revision node | Commit event / archive |
| `icon-commit-confirmed` | Revision with timer/check | `commit-confirm` audit evidence |
| `icon-comment` | Comment bubble | Commit reason |
| `icon-audit-source` | Source entering revision | CLI/API/MCP origin, paired with text |
| `icon-event` | Timeline marker | Curated event |
| `icon-notification` | Bell | Alert count / alert transition; P0 |
| `icon-log-line` | Timestamped text lines | Journal record / copy line |
| `icon-reboot-event` | Restart-cycle evidence | Historical reboot only, never a button |
| `icon-probe-target` | Target reticle | Fixed scheduled target |
| `icon-traceroute` | Ordered hop path | Path changes / mtr history |
| `icon-speed-test` | Speed instrument | Cached scheduled speed results |
| `icon-connectivity-chain` | Linked test steps | WAN diagnostic chain |
| `icon-first-failure` | Break at a marked step | First failed diagnostic stage |
| `icon-no-results` | Empty magnifier | Search has no matching evidence; P0 |
| `icon-no-data` | Empty chart axes | No samples in selected range; P0 |

## 4. Current Sprite Migration Map

All **25** entries from `scripts/build-icons.js` are accounted for below. The Free column records actual builder mappings, not proposed equivalents or recommendations. Preserve old IDs temporarily as aliases only during implementation; new templates should use semantic IDs.

| Current symbol | Current Free drawing | Proposed destination |
| --- | --- | --- |
| `fa-router` | `hard-drive` | `icon-router`; `icon-system` for page identity |
| `fa-gauge-max` | `gauge-high` | `icon-overview` |
| `fa-wave-pulse` | `wave-square` | `icon-health` |
| `fa-ethernet` | `ethernet` | `icon-interfaces` / `icon-port-ethernet` |
| `fa-chart-network` | `network-wired` | `icon-clients` |
| `fa-route` | `route` | `icon-routing` |
| `fa-block-brick-fire` | `shield-halved` | `icon-firewall` |
| `fa-arrows-left-right` | `arrows-left-right` | `icon-connections` / `icon-bidirectional` |
| `fa-lock-keyhole` | `lock` | `icon-vpn`; generic locked tunnel for interface type |
| `fa-sliders` | `sliders` | `icon-qos` |
| `fa-diagram-project` | `diagram-project` | `icon-topology` |
| `fa-server` | `server` | `icon-services` / `icon-server` |
| `fa-microchip` | `microchip` | `icon-acceleration` / `icon-cpu` by context |
| `fa-code-compare` | `code-compare` | `icon-configuration` / `icon-diff` |
| `fa-list-timeline` | `list` | `icon-logs`; `icon-more` for mobile More |
| `fa-radar` | `stethoscope` | `icon-diagnostics` |
| `fa-gear` | `gear` | `icon-settings` |
| `fa-link` | `link` | `icon-permalink`; `icon-bond` for Bond; `icon-link-connected` for link identity |
| `fa-layer-group` | `layer-group` | `icon-vlan` |
| `fa-plug` | `plug` | `icon-pppoe` |
| `fa-bridge` | `bridge` | `icon-bridge` |
| `fa-shield-halved` | `shield-halved` | `icon-vpn` for IPsec; `icon-security-check` for posture |
| `fa-arrows-rotate` | `arrows-rotate` | `icon-loopback`; `icon-refresh` only for reload |
| `fa-angles-left` | `angles-left` | `icon-sidebar-collapse` |
| `fa-angles-right` | `angles-right` | `icon-sidebar-expand` |

Also migrate hand-written copy glyphs to `icon-copy`, and normalize status characters to shared status components. Do **not** replace chart paths, heatmap cells, topology edges, or meaningful text labels with icons.

## 5. Visual Elements That Are Not Icons

These need component/diagram work, not an icon-library subscription. Priorities follow the same acquisition meaning as above. Render real data; examples must be explicitly labelled.

| Asset / component | Required visual vocabulary and variants | Priority / owning spec |
| --- | --- | --- |
| Product wordmark and app mark | Original vyview mark + wordmark; monochrome, dark/light, tiny-size version; do not make a library router icon the permanent brand | P1; shell |
| Favicon and installable-app artwork | SVG/ICO browser mark, 192/512 PNG and maskable app icons, touch icon; test safe area and no clipped mark | P1; v0.4 PWA |
| Physical RJ45 port tile | Recessed socket geometry, label, speed, child count, status icon+text; up/down/no carrier/standby | P0; [Interfaces](pages/02-interfaces-list.md) |
| Physical SFP/SFP+ cage tile | Cage shape distinguishable from RJ45, populated/empty, DOM availability; never imply link-up from module presence | P0; Interfaces |
| Hardware front-panel layout | Mono `eth0`-`eth2` RJ45 + `eth3`-`eth4` SFP+ layout and generic auto-layout for unknown hardware | P0; Interfaces |
| Status badge and health banner | Shape+label+color; five semantic health states plus availability/activity modifiers; count and plain-language evidence | P0; all pages |
| Source-transparency chip | CLI equivalent, mechanism, cadence, last success, parser version; copy only when meaningful | P0; [Shared widgets](dashboard-features.md) |
| KPI card | Label, value, unit, period delta, sparkline, status; normal/compact/wall, no redundant data panels | P0; Overview/System |
| Time-series chart frame | Axes/units/timezone, legend, range, empty/error state, accessible table, export | P0; shared |
| Mirrored throughput plot | Shared centerline; RX above, TX below, labels; compact row and full detail sizes | P0; Interfaces |
| Small sparklines and delta marks | Deterministic scales where comparison is intended; positive/negative/unchanged indicators with text | P0; tables/KPIs |
| Event annotation layer | Typed event marker, timestamp, tooltip, deep link, overlap clustering; commits/flaps/peer changes | P1; shared charts |
| Comparison and uncertainty layer | Dashed previous period, peak envelope, anomaly band, explicit legend; missing data are gaps, not zeros | P1; shared charts |
| Chart interaction layer | Synchronized crosshair, tooltip, brush selection, focus indication; touch and keyboard alternatives | P1; shared charts |
| Top-client stacked areas | Top 6 + Other, deterministic colors, RX/TX context, readable legend | P1; [Traffic](pages/04-traffic-clients.md) |
| Traffic-path Sankey | WAN/VPN to segments and inter-VLAN/IT-OT paths, widths by traffic, clear direction and accessible alternative | P1; Traffic, v0.4 |
| Protocol-mix visualization | Ranked bars with counts/share and Other; use protocol text, not invented brand logos | P1; Traffic/IA |
| Firewall zone matrix | Directional cells, accept/drop/reject/mixed, counters, selected filter, keyboard focus; not color-only | P1; [Firewall](pages/06-firewall-nat.md) |
| Firewall rule-hit bars | Relative hits, exact packet/byte values, last hit, default-policy evidence, never-hit marker | P1; Firewall |
| Single HW/SW split bar | One proportion bar, explicit flows/packets/bytes denominator, accessible values | P1; [Acceleration](pages/10-dataplane.md) |
| Offload and shaping path diagram | Interface to HW/SW paths, crypto/queue stages and CAKE bypass; clear unknown/unmeasured branch | P1; Acceleration/QoS |
| CPU/IRQ/queue heatmaps | Named cells, sequential scale, exact values, thresholds; never only hue | P0 CPU, P1 others; System/Acceleration |
| Resource utilization bars | Used/free and explicit denominator for RAM, disk, DHCP, conntrack and BMan; identify whether high or low is dangerous | P0 core, P1 others |
| Optical DOM range gauges | Reading plus low/high warning AND alarm bands; temperature/power/bias/voltage units and trends | P1; [Interface detail](pages/03-interface-detail.md) |
| eMMC wear and Pre-EOL panel | Type A/B wear interval, remaining-life interval, independent primary Pre-EOL alarm; unavailable values not healthy | P0; [System](pages/11-system.md) |
| Datastore retention/integrity diagram | Tier spans/fill, gaps, saved vs. expected slots, Superblocks A/B, target path and write-budget marker | P1; System/Settings |
| Boot-image list markers | Current vs. next default vs. other installed images; version/build date, room-for-image signal | P0; System |
| QoS tin/backlog/ECN visualization | All configured tins, delay series, marks distinct from drops, idle/loaded latency and grade A-F | P1; [QoS](pages/09-qos.md) |
| WAN diagnostic stepper | Link, lease, route, gateway, DNS, external probe; pass/fail/unknown/not-tested, first failure and evidence | P1; [Diagnostics](pages/15-diagnostics.md) |
| Traceroute path comparison | Hop nodes, RTT/loss, added/removed/changed hops over dated observations | P1; Diagnostics |
| Layered topology node templates | Internet, WAN edge, router, VPN site, bridge/VLAN, switch/AP, client groups; selected/focused/pinned/expanded states | P1; [Topology](pages/16-topology.md) |
| Topology edges and zone regions | Wired solid; Wi-Fi/tunnel dashed with explicit labels; speed/load modes, directional labels, zone shading and legend | P1; Topology |
| Redundancy / ring diagrams | VRRP active/backup, sync direction, WAN alternate path; actual MRP ring with intentional block vs. fault | P1; [Redundancy](pages/18-redundancy.md); MRP gated on support |
| Event and failover timelines | Severity independent of active/recovered; exact dated TZ, evidence link and event type; no duplicate timelines | P0 logs, P1 failover |
| Config tree and diff gutters | Expanders, entity links, indentation, +/-/~ markers, unified/side-by-side modes, masked secret changes | P0; [Configuration](pages/12-configuration.md) |
| Severity-stacked histogram | Count axis and dated time axis, selectable severity, notice/info distinct from warning/error | P0; [Logs](pages/13-logs-events.md) |
| Security checklist/posture summary | Pass/fail/unknown/not-applicable, evidence, coverage denominator; no decorative score implying a security guarantee | P1; [Health](pages/14-health-alerts.md) |
| Empty-state mini diagrams | No matches, no data, unconfigured module, unsupported hardware, source failure, offline shell; restrained icon+explanation | P0; shared |
| Loading skeletons | Match real layout; only before first sample; static under reduced motion and kiosk | P0; shared |
| Forms and selection primitives | Labelled inputs, checkboxes, radios, segmented groups, switch, validation, focus, selected chip and count | P0; Settings/filters/login |
| Drawer, palette and mobile sheet | Focus trap, Escape/close, selected entity, keyboard hints, full-screen phone variant | P0; shared |

### Styling Resources, Not Additional Artwork

- Keep local **IBM Plex Sans / Mono** and their OFL notice; tabular figures, sensible line lengths, monospace addresses/CLI, and strong muted-text contrast provide much of the visual polish.
- Reuse existing surface/status tokens, the 16 categorical chart slots, six heatmap levels, grid/axis/crosshair tokens, and deterministic entity colors. A theme is a token set, not a second icon pack.
- Preserve 4 px spacing rhythm, hairline dividers, square engineering geometry, consistent row density, explicit focus rings, and visible selected/active markers.
- Define chart series with labels and solid/dash patterns. Utilization colors, speed colors, and firewall zones need separate legends; their meanings must not silently change between views.
- No stock photography, mascot illustration pack, country flags, vendor logo wall, gradients-as-status, ornamental 3D assets, or Lottie animations are needed for the planned operational UI.

## 6. State & Variant Acceptance Matrix

Apply these states to components where meaningful; do not export a separate icon for each permutation.

| Dimension | Required coverage |
| --- | --- |
| Theme | Dark, light, system; `currentColor` icons and meaningful non-text contrast |
| Density / viewport | Comfortable, compact, wall; desktop, tablet, phone |
| Interaction | Default, hover, keyboard focus, pressed, selected, disabled; touched controls still labelled |
| Collection | Never collected, fresh, stale, partial failure, unavailable, recovered; retain last-good evidence and timestamp |
| Results | Nonempty, genuinely empty, filtered to zero, privacy-suppressed, unsupported, unconfigured |
| Identity | Known device, unknown device, randomized MAC; wired/Wi-Fi only when verified |
| Health | Healthy, warning, critical, info, unknown; shape+text+color |
| Activity / role | Active, idle, standby, down, master/backup/fault; not conflated with severity |
| Permissions | Authenticated read-only, session expired, access denied, MCP disabled/read-only/opt-in-write status |
| Data edge cases | Zero vs. missing, counter reset, range without history, long identifiers, many addresses, high row/node counts |
| Motion | No flashing or animated telemetry updates; reduced-motion and kiosk disable transitions; live chart scrolling follows chart spec |
| Accessibility | Decorative SVGs hidden from AT; icon-only controls have accessible names/tooltips; meaningful diagrams have names/descriptions and text/data alternative |

## 7. Carbon Import & Original Visuals

**Selected direction:** vyview's own Carbon-style SVGs, each started from a Carbon drawing and modified where needed, or drawn originally where Carbon has no adequate match, with locally embedded IBM Plex Sans and Carbon-aligned spacing, hierarchy, and interaction patterns. Follow the protanopia-safe status and chart rules in the design system.

| Source | Use | Conditions |
| --- | --- | --- |
| [IBM Carbon Icons](https://github.com/carbon-design-system/carbon/tree/main/packages/icons) | Starting point for controls, status, devices, resources and services | Pinned `@carbon/icons`; the manifest records upstream name, version, geometry hash and whether vyview modified it; retain the Apache 2.0 license. |
| Original vyview artwork | Router/switch/AP family where generic glyphs are ambiguous; RJ45/SFP/ONT, PLC/HMI/I/O, ring/block markers, product brand | Draw independently in Carbon's style; record author and Apache-2.0 license. Do not trace Pro or vendor artwork. |
| Official vendor/protocol logos | Optional, not required for functional coverage | Only import when redistribution and trademark use are checked separately; plain text is the default. Do not assume an icon pack's license grants trademark rights. |

Do not mix unrelated outline/solid/duotone families in the same toolbar or navigation surface. Do not bulk-download an entire library into the shipped sprite. Import only used drawings and keep one visual weight; compose status at larger sizes instead of squeezing illegible overlays into 12 px glyphs.

### Production Specification

- **Grid:** Every source uses a `0 0 32 32` viewBox, with 20 px navigation/status display sizing and reviewed optical sizes for dense tables.
- **Weight:** Match Carbon's optical weight (2-unit strokes, preferably converted to outlines); do not arbitrarily stretch or thin geometry. Review new and modified art beside the rest of the set at actual display sizes.
- **Geometry:** restrained corners and angular engineering forms; align optical bounds/baselines, not just file dimensions. Do not non-uniformly scale icons.
- **Color:** `currentColor`, no baked-in theme colors; multicolor belongs to data visualization or reviewed original brand artwork.
- **SVG hygiene:** enforced by the builder's allow-list: explicit `viewBox`, basic shapes and groups only, `currentColor`/`none` paint, no IDs, classes, styles, text, comments, scripts, event attributes, `use`, external references or embedded raster.
- **Delivery:** build-time subsetted sprite embedded in Go, zero CDN/runtime icon library/webfont/API/token requirement. For page-specific heavy diagrams, keep them out of the global sprite.
- **Provenance:** [`icons/manifest.json`](../../icons/manifest.json) records, per semantic ID, the Carbon name, version, upstream geometry hash and whether vyview modified it, or the author and license of original art. The build rejects an undeclared modification and lists modified Carbon-derived icons in the sprite's notice.
- **Quality gate:** the build fails on a referenced ID without a source and on a source the UI does not use; review the `npm run icons:sheet` dark/light contact sheet at actual sizes; keyboard/AT labels; phone/compact/wall samples; preserved `< 150 KB` initial payload budget.

### Adding Coverage

1. Seed the semantic ID from the closest Carbon drawing (`node scripts/build-icons.js carbon <icon-id> <carbon-name>`), or accept original artwork from an editor (`node scripts/build-icons.js import <icon-id> <file.svg> --author "Name"`). Modify a seeded drawing the same way; see [`icons/README.md`](../../icons/README.md).
2. Reference the ID from the UI, run `make icons`, and stage the source, manifest and generated sprite together.
3. Acquire P0 coverage, then P1 by the owning roadmap milestone; P2 remains optional. Never add unsupported hardware UI just because an icon exists.
4. Verify symbol references, accessible names, dark/light contrast and non-color status/series cues. Public and private router builds use the same subset.
5. Keep [Design System iconography](design-system.md#4-iconography) and [asset licensing](../architecture/security-and-mcp.md#7-embedded-asset-licensing-controls) aligned. Preserve historical comparison evidence and private-artwork exclusions.

## 8. Coverage Map

This table ties asset groups to **every page specification** and distinguishes illustrations/components from icon needs.

| Specification | Icon groups | Essential non-icon visuals |
| --- | --- | --- |
| [01 Overview](pages/01-overview.md) | A-D, E, F, I, J | WAN card, 7 KPIs, throughput, top talkers, dated events |
| [02 Interfaces](pages/02-interfaces-list.md) | A-E | RJ45/SFP front panel, hierarchy, addresses, mirrored row charts |
| [03 Interface Detail](pages/03-interface-detail.md) | D-I | Mirrored throughput, counter sparks, DOM warning/alarm ranges, queue paths |
| [04 Traffic & Clients](pages/04-traffic-clients.md) | C-H | Top-6+Other, protocol mix, Sankey, client inventory, NAT translations |
| [05 Routing](pages/05-routing.md) | C-E, G | VRF pills, RIB/FIB distinction, route lookup, neighbor/churn history |
| [06 Firewall & NAT](pages/06-firewall-nat.md) | C-E, G | Zone matrix, ordered grouped rules, hit bars, audit checks |
| [07 VPN](pages/07-vpn.md) | D, E, G, I | Peer/tunnel state, handshake age, HW/SW crypto evidence |
| [08 Services](pages/08-services.md) | D, H, I | Daemon/socket strip, container table, pools, DNS/time trends |
| [09 QoS](pages/09-qos.md) | C, D, E, I | All tins, ECN vs. drops, grade, idle/loaded delay, bypass |
| [10 Dataplane](pages/10-dataplane.md) | D, E, G, I | Capability tree, single split bar, heatmap, pool thresholds, path reasons |
| [11 System](pages/11-system.md) | D, H, I | CPU/IRQ heatmaps, wear/Pre-EOL, boot markers, integrity and usage |
| [12 Configuration](pages/12-configuration.md) | C, D, H, J | Tree, one CLI block, redacted +/- diff, audited revisions |
| [13 Logs & Events](pages/13-logs-events.md) | C, D, J | Severity histogram, journal rows, pending count, event timeline |
| [14 Health & Alerts](pages/14-health-alerts.md) | D, G-J | Plain-language banner, active/past alerts, security checklist |
| [15 Diagnostics](pages/15-diagnostics.md) | D, E, H-J | WAN chain, first failure, latency/jitter/loss, hop diffs |
| [16 Topology](pages/16-topology.md) | B-G, I | Layered graph, nodes, zones, labeled edge modes, MRP ring |
| [17 Settings](pages/17-settings.md) | B-D, H, I | Separate preference groups, retention, read-only integration state |
| [18 Redundancy](pages/18-redundancy.md) | D, E, G | VRRP pair, sync path, WAN takeover, actual ring and transitions |
| Shell / login / search / mobile / kiosk / PWA | A-D, J | Wordmark, app mark, drawer/palette/sheets, forms, install icons |

**Not in this acquisition scope:** post-v0.4 federation/fleet art, GeoIP/country flags, packet-capture tooling, outbound notification-channel logos, or icons suggesting router mutation in the browser.

## 9. Interactive HTML Library Comparison

Generate the local comparison with Node.js and `tar` (no additional npm dependencies are needed for generation):

```sh
npm run build:icon-gallery:community
```

The [community comparison source](../icon-comparison.html) is self-contained, including fonts, artwork, license texts and interaction code, and makes no runtime network requests. GitHub displays the source file as code; the interactive version is hosted at **[hw-offload.github.io/vyview](https://hw-offload.github.io/vyview/)**. To refresh it, the build downloads checksum-pinned public source archives into ignored `.tools/icon-gallery/`, then writes the open-library-only page to `docs/icon-comparison.html`. The default `npm run build:icon-gallery` instead writes a local working copy to ignored `dist/`.

The community matrix has every semantic slot from section 3 and columns for **IBM Carbon**, **VS Code Codicons**, **Material Symbols Sharp weight 300**, **Remix Icon line**, **Primer Octicons**, **Radix Icons**, and **Tabler outline**. Search by slot, meaning, placement or upstream name; filter by category or mapping gaps, toggle columns, and compare 12/16/20/24/32 px on dark/light surfaces. JSON export contains mappings and checksums, not artwork.

**Candidate quality:** `scripts/icon-gallery/candidates.txt` defines explicit ordered upstream-name candidates; `sources.js` pins library archives, license files and integrity hashes. Each public SVG is read from the actual source package, not redrawn. The resolver preserves the original family/style and geometry, prefers the smallest available Carbon native drawing and 16 px Octicons, and reports the actual source viewBox. A matching name is not proof of semantic equivalence; related metaphors and reused generic drawings require review. Unmapped cells are not a claim that the full library lacks a suitable icon. Library counts are mapped candidates, not verified coverage.

**Version differences matter:** the pinned Codicons release contains varying native dimensions; the gallery does not assume every glyph is 16 px. Material's coordinate viewBox does not imply a particular optical size. Remix is deliberately pinned to **4.8.0**, whose included license is Apache-2.0; this is not a license determination for later releases. All selected versions and full upstream licenses appear inside the page.

### Private Font Awesome Pro Comparison

The community page deliberately excludes Pro artwork: it must not redistribute proprietary SVGs. A license declaration or API token is not a right to publish the artwork. For a private local review, use licensed SVGs and keep the result out of tracked files and public hosting.

Download **Font Awesome Pro 7.3.1** using your licensed account, extract its **`svgs/sharp-light`** directory locally, then run:

```sh
npm run build:icon-gallery -- --pro-dir /absolute/path/to/svgs/sharp-light
```

Provide the assistant that directory path if you want it to regenerate the private copy. **Do not paste a license/API token into chat or commit it.** This importer does not require the Font Awesome CLI or upload files. Rebuild the community page with `npm run build:icon-gallery:community`; it excludes Pro artwork and must be the only variant published.

### Checks

```sh
npm run test:icon-gallery
npm run test:icon-gallery:browser
```

Browser checks use the repository's existing Playwright and axe dependencies (`npm ci --ignore-scripts`, then `npx playwright install chromium` if missing). They open the generated file directly and cover all rows/columns, SVG decoding, no runtime HTTP requests, search/filter/column/size/theme controls, mapping download, mobile overflow, and dark/light accessibility. The checked-in browser test expects a public build without Pro.
