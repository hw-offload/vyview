# Information Architecture

> One read-only navigation stack contains four cross-tree lenses, operational views, Configuration, AI Diagnostics, and Settings. Configuration browses the saved VyOS tree; the CLI palette uses installed command metadata. The contract below also describes release goals; see [migration status](#5-evidence-and-migration-status).

---

## 1. Navigation Contract

vyview should use the vocabulary operators already know from VyOS. The configuration tree is the browseable map; a small set of cross-tree lenses answers common questions that do not belong to one configuration subtree.

### Binding Principles

1. **Keep the VyOS map.** Configuration roots use the exact lowercase, hyphenated tokens from `show configuration`; alphabetical order is the proposal's target and must be checked against the supported image. Expand configured branches to their actual path and values, for example `interfaces › ethernet › eth0 › vif 20`.
2. **Four cross-tree lenses.** `overview`, `wan`, `hosts`, and `logs` sit above the tree. They are summaries, not a second taxonomy of every router subsystem.
3. **Configuration is a destination, not a mode.** The navigation stack stays available while browsing saved configuration. Expanding or collapsing a branch changes only the display. There is no edit buffer, commit, save, discard, rollback, or other router mutation control.
4. **Discover from the image.** Show only configured roots and children that are supported by the installed image and have valid backing sources. `interfaces`, `protocols`, and `system` may have useful runtime views without explicit configuration. Never turn an absent sensor or unsupported accelerator into a placeholder or zero.
5. **Navigate vertically; adjust locally.** Pages and subviews belong to one hierarchy. Use op-mode vocabulary for a subview that corresponds to an installed `show` leaf and hide unsupported leaves. Keep chart ranges and table filters next to the data they affect. Vyview-only derived views identify their source and derivation.
6. **Keep data sources native.** The configuration tree and op-mode definitions can supply navigation metadata; they are not permission to execute VyOS wrappers. Collectors continue to use native kernel interfaces, `/proc`, `/sys`, and approved local sockets as specified in the [Collector Source Map](../architecture/collector-source-map.md).
7. **Read-only by construction.** The web UI has no arbitrary command runner and no action that changes router state. Its only persisting writes go to vyview's own `settings.json`: the signed-in user's display preferences ([Security & MCP §1.1](../architecture/security-and-mcp.md#11-preferences-write-exception)) and the speed-test provider switches ([§1.2](../architecture/security-and-mcp.md#12-speed-test-provider-switches)). A displayed or copied CLI command is never executed by vyview.
8. **Avoid fixed inventories.** Root counts, op-mode nouns, tabs, hardware, and sensors differ by image and release. Detect from the current image and validate on every supported VyOS family rather than encoding a rolling-branch count as product truth.

### Activity Rail

- **Destinations:** The visible labels are lowercase: `overview`, `wan`, `hosts`, `logs`, backed operational views, `configuration`, `ai diagnostics`, and `settings`. Configuration opens the saved tree. Saved roots without an operational view belong inside Configuration, not in the rail.
- **Layout:** A divider after the `system` branch starts a section for `configuration` and `ai diagnostics`, in that order. If System is unavailable, the section follows the available operational views. Only `settings` is docked at the bottom, without a divider above it. On short windows the rest of the rail scrolls independently of Settings.
- **Rail toggle:** An icon-only control is fixed below Settings at the bottom edge, with a 48 px hit area and the `[` keyboard shortcut. There is no branded rail header. Switching rail width preserves the open branch; expanding or closing a branch updates both layouts.
- **Root order:** Alphabetical is the target proposed by the report; verify its behavior against the installed image before claiming CLI parity. Only configured roots appear, except runtime roots explicitly allowed by the binding principles above.
- **Branches:** Expand saved nodes and tag values in place on the Configuration page. Use the same path for the selected branch label, object identity, and copied configuration paths.
- **Desktop:** The rail lists operational sections and their available subviews, e.g. `wan › Bandwidth`. Only the selected destination is marked as the current page. Existing `?tab=` deep links continue to select the same views. Commands remain searchable through the palette.
- **Width:** The widest root label, `configuration`, sets the expanded rail width. Root icons and labels have 16 px outer side gaps. Collapsed, the rail is one 64 px icon column plus its 1 px border; root icons keep their x position. Long child labels wrap instead of widening the rail.
- **Icons and disclosure:** Every rail node has a named Carbon icon. Child rows are at least 40 px tall (44 px for coarse pointers) and hang from one slim branch guide 8 px from the rail's left edge, in both expanded and collapsed modes. The selected child's indicator is centred on that guide. A third level indents another 12 px. In the collapsed rail, activating a branch reveals its smaller icons centred below the root without widening the rail or leaving the page. Activating it again closes it. Leaf icons remain ordinary links.
- **Single-view roots:** A root with only one view links straight to that view and has no child row (for example `container` opens the containers page). Its subviews, if any, appear directly under the root.
- **Interfaces:** The `interfaces` root opens `/interfaces`, not the saved-tree index. Its children are `topology` first, then detected interfaces by name (including VLANs and tunnels), followed by configured VRRP virtual IPs even when not bound locally. Each interface and VIP is a leaf with its own detail page. Saved configuration alone does not create device links; kernel-internal interfaces remain hidden as in the inventory.
- **Mobile:** Bottom navigation has `overview`, `wan`, `hosts`, `logs`, and `more`. The current page's **View:** disclosure opens the same vertical list of named subviews and works without JavaScript. More lists operational views and dashboard tools, including Configuration, AI Diagnostics, and Settings. It links to a standalone view index when JavaScript is off.
- **Settings:** The `settings` item opens dashboard preferences directly, with no child entries.

```mermaid
flowchart TD
    M[Read-only navigation] --> L[lenses]
    M --> R[Operational views]
    M --> D[Dashboard tools]
    D --> T[configuration]
    D --> AI[ai diagnostics]
    L --> O[overview]
    L --> W[wan]
    L --> H[hosts]
    L --> G[logs]
    T --> I[interfaces]
    T --> P[protocols]
    T --> S[service]
    T --> Y[system]
    I --> ID[Configured interface paths]
    P --> PD[Configured routing paths]
    S --> SD[Configured service paths]
    Y --> YD[Installed system views]
    M --> SET[settings]
```

### Header and Page Actions

- Keep router identity (hostname, VyOS and kernel versions, uptime, last refresh) visible in the header. Show HA role only when a valid source reports it.
- The header shows the running vyview build as a version chip; a release tag links to its release notes, and `dev` or untagged builds are plain text. When the server-side update check finds a newer release, a `vX.Y.Z available` chip with `icon-update` links to that release's notes in a new tab. Both chips only inform: the UI never downloads or installs a build. The check is described in [Deployment & Packaging](../architecture/deployment-and-packaging.md#5-build-release--upgrade-hygiene).
- The health verdict links to its evidence on Overview and to the full [Health & Alerts](pages/14-health-alerts.md) view.
- The page heading identifies the current page. Use the sidebar for parent, sibling, and subview navigation, not a horizontal breadcrumb trail or duplicate row of tabs. Keep the vertical **View:** disclosure on mobile and page-local controls next to the data they affect. A copy control copies text only.
- Object identity is the actual configuration path or stable runtime identifier, not a display-only shorthand.

---

## 2. CLI-Shaped Command Palette

`Ctrl/Cmd-K` accepts VyOS op-mode syntax and common aliases. Completion and help may be derived from the op-mode definitions installed on the router, read as data at startup and never executed. Parse only the metadata required for safe suggestions; if definitions are missing or invalid, report that state and do not invent a release-independent command tree.

`Tab` completes an installed token, `?` lists supported children and their VyOS help text, and the up arrow recalls palette history. These are local UI interactions; they do not send commands to the router.

| Input | Resolution |
| --- | --- |
| `show interfaces` | The interfaces summary and its copyable command |
| `show dhcp server leases pool LAN` | The matching lease view, filtered to pool `LAN`, when that view and source exist |
| `run show ...` | The same read-only view, for operators typing from a configuration-mode habit |
| `configure`, `edit service dhcp-server` | Open Configuration at the current or named saved branch; these aliases never start an edit session |
| `top`, `up`, `exit` | Open the configuration root, its selected branch's parent, or the corresponding operational view index, respectively |
| `monitor log priority err` | A supported live log view, if the installed definitions and source support it |
| `... \| match <re>`, `\| no-match`, `\| count` | Filter or summarize the current table locally |
| A supported `show` command with no vyview view | Explain that no view exists and offer a copyable command; never show a success-shaped empty result |

The palette must not run `ping`, `traceroute`, `mtr`, packet capture, arbitrary `show` commands, or any `set`/`commit` command. A command without a corresponding safe view can be copied for use in the router CLI, but is never launched by the web UI. Search indexes and answer cards include only currently supported data sources.

**Preview boundaries.** The server indexes `show` and optional `monitor/log` definitions under `/opt/vyatta/share/vyatta-op/templates` once per handler lifetime. It reads literal help and notes whether a run directive exists; it never stores the directive body or evaluates dynamic completions. Restart after an image change. Missing, unreadable and oversized definitions have an explicit unavailable or partial-index state.

Palette input stays in the browser. History retains only literal installed command names in the current tab session, not pasted text, argument values, configuration paths or table patterns. Table operations use rendered record rows; `match` and `no-match` accept literal text, `^`, `$`, `.`, and one `.*` wildcard, not an unrestricted regular expression. Live evidence indexing uses saved configuration, ring data and fresh existing snapshots; opening the palette does not start a collector. The fixture has individual DHCP leases; the live DHCP pool-utilization table is **not** a lease list. An installed command without indexed backing remains documentation, not a link.

### CLI Equivalence and Derived Values

- Every data view states its CLI equivalent as a prompt line with a copy button. Composite views list each source command separately.
- Match CLI column names, order, and status codes only after they have been verified against the supported image. Put vyview-only columns after a visible divider.
- A value with no equivalent CLI output (for example first-seen time, outage history, or share of WAN capacity) is marked as a vyview-derived value and explains its source/calculation.
- CLI output and configuration paths are copyable. A future `strip-private` presentation mode may mask addresses, MACs, hostnames, and keys for sharing; it must not alter stored data or imply that secrets are safe to expose.

---

## 3. Lens and Tree Mapping

The lenses and tree are presentation concepts; they do not require new HTTP endpoints. Preserve existing route and query contracts until an implementation deliberately migrates them. A UI label such as `WAN` can map to the existing `/internet` route.

### Existing Page Mappings

| Navigation entry | Purpose and current page mapping |
| --- | --- |
| `overview` `/` | Verdict and cross-tree summaries, with full checks at [Health & Alerts](pages/14-health-alerts.md); [Overview](pages/01-overview.md) |
| `wan` | Status, quality, usage, outages, public address, scheduled speed tests, and exposure checks; [WAN](pages/20-internet.md) currently uses `/internet` |
| `hosts` | Device lookup and talkers; [Traffic & Clients](pages/04-traffic-clients.md) currently uses `/clients` |
| `logs` | Curated events, journal and audit views; [Logs & Events](pages/13-logs-events.md) currently uses `/logs` and `/events` |
| `interfaces` | Opens the interface inventory; children list `topology`, then detected interfaces and configured VRRP virtual IPs with their own detail pages. Interface state, counters, neighbors, ports, optics, and supported tunnels; [Interfaces](pages/02-interfaces-list.md), [Interface Detail](pages/03-interface-detail.md), [VPN](pages/07-vpn.md), and [Topology](pages/16-topology.md) |
| `protocols` | Configured routing protocols and their supported operational views; [Routing](pages/05-routing.md) |
| `service` | Configured services such as DNS, DHCP, NTP, and related service state; [Services](pages/08-services.md) |
| `container` | Podman containers, their networks and published ports, shown when `container` is configured or Podman reports containers, with a page per container; [Containers](pages/21-containers.md) |
| `firewall`, `nat`, `nat66` | Firewall policy and translation views, gated by their configuration and available counters; flowtable status may link to `system › offload`; [Firewall & NAT](pages/06-firewall-nat.md) |
| `qos` | Configured shaping and queue views; [QoS](pages/09-qos.md) |
| `system` | Opens `/system` directly to the core-vitals overview; no separate Resources entry. The [System component tree](pages/11-system.md#component-pages) links to the available **CPU**, **Memory**, **Storage**, **OS**, **Thermals**, and **Offload** pages. The [System root scope](pages/11-system.md#system-root-scope-and-cli-evidence) maps `show system` evidence to its owner and keeps `set system` configuration out of health cards. See [legacy link behavior](pages/11-system.md#route-migration). Conntrack and NAT keep their standalone URLs and are not component pages. |
| `high-availability`, `load-balancing`, `vrf`, `vpn`, `vpp`, and other roots | Appear only when configured or explicitly allowed as runtime roots and when a supported view has valid data; [Redundancy](pages/18-redundancy.md) maps to `high-availability` where available |
| `configuration` | Expandable [saved configuration tree](pages/12-configuration.md), redacted set commands, diff, and commit history. |
| `ai diagnostics` | Advisory reviews of router evidence; [AI Diagnostics](pages/19-ai-diagnostics.md) at `/ai-diagnostics` |
| `settings` | UI preferences and read-only integration status; [Settings](pages/17-settings.md), separate from the VyOS configuration tree |

This table maps existing page concepts, not a promise that every named VyOS root, tab, or feature exists on every image. `Diagnostics` maps to the WAN lens, `Redundancy` to `high-availability` where supported, and `Topology` to `interfaces › topology`. These are navigation paths, not fabricated configuration subtrees.

### Target Navigation Catalogue

This catalogue adopts the supplied hierarchy as **target scope**, not as an implementation inventory or a verified command reference for every VyOS release. The [activity rail](#activity-rail) defines ordering, docking, and responsive behavior. Paths below name navigation destinations; they do not introduce HTTP routes or rename saved configuration nodes.

- **System component pages** follow the [System component tree](pages/11-system.md#component-pages). Other System rows below catalogue operational evidence, not additional component-page URLs.
- **`◦` means vyview-derived or supplemental.** It marks history, aggregation, visualization, or a check without a direct CLI equivalent. A mark on a value applies to that value, not necessarily its whole page. It is not a delivery-status indicator.
- **Commands are reference mappings only.** `<x>`, `<wan>`, `<n>`, `<m>`, `<hook>`, and `<chain>` are placeholders. Options name proposed subviews or filters, not executable command strings. Verify exact spelling, combinations, help, and output against the installed image before offering a CLI-equivalent copy control.
- **Gate each destination independently.** Configuration/runtime eligibility, an implemented safe view, and valid backing sources are required. CLI-backed views also require installed command metadata; supplemental views need verified sources and derivations, not fabricated CLI leaves. Do not render the whole catalogue as empty pages. Saved roots without a matching operational view remain browsable in Configuration.
- **Monitor mappings are not launch controls.** Log, bridge, NDP, and protocol monitors map to supported read-only event views. `monitor traceroute <x>` is only a CLI reference; the UI never starts it. Scheduled probes, exposure scans, DNSSEC checks, and RBL lookups retain the opt-in, off-page-load contract in [Settings › Checks](pages/17-settings.md). Speed tests are on by default but keep the off-page-load contract: they run on their schedule once an internet connection is detected. The one exception: on an empty ring, opening WAN › Vitals before the initial sweep starts it now, unless vyview is waiting for an internet connection; it never adds or moves a run, so with retained history the first test waits for the next full hour.
- **Sensitive output stays redacted.** Configuration, PKI, SNMP, VPN, login, and audit views follow the [server-side redaction contract](../architecture/security-and-mcp.md#4-server-side-secret-redaction--privacy). A command mapping does not authorize publishing raw secrets or private keys.

#### Cross-Tree Lenses

| Navigation path | CLI reference | Options or supplemental evidence |
| --- | --- | --- |
| `overview` | `show version`, `show interfaces`, `show vrrp`, `show log` | Composite summary; expose each supported source separately |
| `wan › status` | `show interfaces <wan>`, `show dhcp client leases`, `show interfaces pppoe <x>` | Per-uplink link, address, lease, and tunnel state |
| `wan › quality` ◦ | `monitor traceroute <x>` | Gateway, ISP-hop, and anycast probe results; scheduled path evidence |
| `wan › usage` ◦ | No single CLI equivalent | Per-uplink totals; plan % using configured QoS rate where valid |
| `wan › outages` ◦ | No single CLI equivalent | Persisted probe transitions |
| `wan › address` | `show dns dynamic status` | Public-IP history ◦ and CGNAT assessment ◦ |
| `wan › speedtest` ◦ | No single CLI equivalent | Scheduled results, not an on-demand action |
| `wan › exposure` ◦ | No single CLI equivalent | Scheduled scan diff and RBL results |
| `hosts › all` | `show dhcp server leases`, `show dhcp server static-mappings`, `show ip neighbors`, `show ipv6 neighbors` | Merged device inventory |
| `hosts › new` ◦ | No single CLI equivalent | First-seen MACs |
| `hosts › talkers` ◦ | `show flow-accounting interface <x> top <n>` | Conntrack accounting and source-labelled aggregation |
| `hosts › usage` ◦ | No single CLI equivalent | Per-host daily/monthly bytes |
| `logs › events` ◦ | No single CLI equivalent | Curated timeline |
| `logs › all` | `show log all`; tail: `monitor log` | Category chips discovered from installed `show log` metadata |
| `logs › firewall` | `show log firewall ipv4\|ipv6\|bridge <hook> <chain> rule <n>` | Family, hook, chain, and rule filters |
| `logs › network-event` | `show log network-event` | Network-event log |
| `logs › audit` | `show log audit`, `show log authorization` | Audit and authorization sources remain distinguishable |

#### Operational Roots

| Navigation path | CLI reference | Options or supplemental evidence |
| --- | --- | --- |
| `container` | `show container` | `json`; per-container `log <x>` is the Logs tab of `/containers/{name}` |
| `container › images` | `show container image` | Image inventory |
| `container › networks` | `show container network` | Network inventory |
| `container › interfaces` | `show container interface` | Container interfaces |
| `firewall › summary` | `show firewall summary` | Policy summary |
| `firewall › statistics` | `show firewall statistics` | Rule and policy counters |
| `firewall › ipv4` | `show firewall ipv4` | Family index |
| `firewall › ipv4 › forward filter` | `show firewall ipv4 forward filter` | `detail`; `rule <n>` |
| `firewall › ipv4 › input filter` | `show firewall ipv4 input filter` | Detail and rule drill-down where supported |
| `firewall › ipv4 › output filter` | `show firewall ipv4 output filter` | Detail and rule drill-down where supported |
| `firewall › ipv4 › prerouting raw` | `show firewall ipv4 prerouting raw` | Detail and rule drill-down where supported |
| `firewall › ipv4 › named chains` | `show firewall ipv4 name <x>` | Named-chain drill-down |
| `firewall › ipv6` | `show firewall ipv6` | Family index |
| `firewall › ipv6 › forward filter` | `show firewall ipv6 forward filter` | `detail`; `rule <n>` |
| `firewall › ipv6 › input filter` | `show firewall ipv6 input filter` | Detail and rule drill-down where supported |
| `firewall › ipv6 › output filter` | `show firewall ipv6 output filter` | Detail and rule drill-down where supported |
| `firewall › ipv6 › prerouting raw` | `show firewall ipv6 prerouting raw` | Detail and rule drill-down where supported |
| `firewall › ipv6 › named chains` | `show firewall ipv6 name <x>` | Named-chain drill-down |
| `firewall › bridge` | `show firewall bridge` | Family index |
| `firewall › bridge › forward filter` | `show firewall bridge forward filter` | `detail`; `rule <n>` |
| `firewall › bridge › input filter` | `show firewall bridge input filter` | Detail and rule drill-down where supported |
| `firewall › bridge › output filter` | `show firewall bridge output filter` | Detail and rule drill-down where supported |
| `firewall › bridge › prerouting raw` | `show firewall bridge prerouting raw` | Detail and rule drill-down where supported |
| `firewall › bridge › named chains` | `show firewall bridge name <x>` | Named-chain drill-down |
| `firewall › zone-policy` | `show firewall zone-policy` | Zone relationships |
| `firewall › groups` | `show firewall group` | `detail` |
| `firewall › flowtables` ◦ | No single CLI equivalent | nft flowtable counters |
| `high-availability › vrrp` | `show vrrp`; `monitor log vrrp` | `detail`, `statistics`; state-event history |
| `high-availability › virtual-server` | `show virtual-server` | Virtual-server state |
| `high-availability › failover` ◦ | No single CLI equivalent | Hub for conntrack-sync, config-sync, WAN failover, and DHCP HA |
| `interfaces › summary` | `show interfaces` | `summary`, `detail`, `counters`, `kernel` |
| `interfaces › neighbors` | `show ip neighbors`, `show ipv6 neighbors`, `show arp`; `monitor ndp` | Neighbor state and supported events |
| `interfaces › lldp` | `show lldp neighbors` | `detail` |
| `interfaces › ports` ◦ | No single CLI equivalent | Front-panel strip from verified port identity |
| `interfaces › map` ◦ | No single CLI equivalent | Topology |
| `interfaces › bonding` | `show interfaces bonding` | `detail`, `lacp`, `slaves` |
| `interfaces › bridge` | `show interfaces bridge`, `show bridge`; `monitor bridge` | `vlan`, `spanning-tree`, `vni`; bridge events |
| `interfaces › ethernet` | `show interfaces ethernet <x>` | `brief`, `physical`, `offload`, `statistics`, `transceiver` |
| `interfaces › openvpn` | `show interfaces openvpn` | `client`, `server`, `site-to-site`, `detail` |
| `interfaces › pppoe` | `show interfaces pppoe <x>` | `detail`, `statistics`, `logs` |
| `interfaces › tunnel` | `show interfaces tunnel` | Also `vti`, `geneve`, `l2tpv3`, `vxlan`, with image-specific command mappings |
| `interfaces › wireguard` | `show interfaces wireguard <x>` | `summary`, `peers`, `endpoints`, `allowed-ips` |
| `interfaces › wireless` | `show interfaces wireless` | Wireless state |
| `interfaces › wwan` | `show interfaces wwan` | `detail` |
| `interfaces › other types` | Image-specific interface leaves | `dummy`, `loopback`, `macsec`, `pseudo-ethernet`, `virtual-ethernet`, `sstpc`, `input` |
| `load-balancing › wan` | `show wan-load-balance` | `status`, `connection` |
| `load-balancing › haproxy` | `show haproxy` | HAProxy state |
| `nat › source` | `show nat source` | `rules`, `statistics`, `translations` |
| `nat › destination` | `show nat destination` | `rules`, `statistics`, `translations` |
| `nat › cgnat` | `show nat cgnat allocation` | Allocation state |
| `nat66` | `show nat66 source`, `show nat66 destination` | `rules`, `statistics`, `translations` |
| `netns` | `show netns` | Network namespaces |
| `pki › certificates` | `show pki certificate <x>` | Expiry assessment ◦ |
| `pki › ca` | `show pki ca <x>` | CA metadata |
| `pki › crl` | `show pki crl <x>` | Revocation-list metadata |
| `policy › route` | `show policy route <x>` | IPv4 policy routing |
| `policy › route6` | `show policy route6 <x>` | IPv6 policy routing |
| `policy › route-map` | `show route-map <x>` | Route maps |
| `protocols › routes` | `show ip route`, `show ipv6 route` | `summary`, by protocol, `table`, `vrf`, `forward <x>` |
| `protocols › nexthops` | `show ip nht`, `show ipv6 nht` | Nexthop tracking |
| `protocols › babel` | `show babel` | `interface`, `neighbor`, `route` |
| `protocols › bfd` | `show bfd` | `peers`, `static` |
| `protocols › bgp` | `show bgp summary`, `show ip bgp ...`; `monitor protocol bgp` | Installed BGP subviews and protocol events |
| `protocols › isis` | `show isis` | `summary`, `neighbor`, `interface`, `database`, `route`, `topology` |
| `protocols › mpls` | `show mpls` | `ldp`, `pseudowire`, `table` |
| `protocols › multicast` | `show ip multicast`, `show ip pim`, `show ip igmp`, `show ipv6 mld`, `show ipv6 pim` | Family-specific multicast views |
| `protocols › nhrp` | `show ip nhrp` | `cache`, `nhs`, `shortcut` |
| `protocols › openfabric` | `show openfabric` | OpenFabric state |
| `protocols › ospf` | `show ip ospf`; `monitor protocol ospf` | `neighbor`, `interface`, `database`, `route` |
| `protocols › ospfv3` | `show ipv6 ospfv3` | `neighbor`, `interface`, `database`, `route` |
| `protocols › rip` | `show ip rip`, `show ipv6 ripng` | RIP and RIPng |
| `protocols › rpki` | `show rpki` | `cache-connection`, `cache-server`, `prefix-table` |
| `protocols › segment-routing` | `show segment-routing` | `srv6`, `traffic-engineering` |
| `protocols › static` | `show ip route static`, `show protocols static arp` | Static routes and ARP |
| `qos › shaper` | `show qos shaper` | `interface <x>`, `detail` |
| `qos › cake` | `show qos cake interface <x>` | CAKE state |
| `service › conntrack-sync` | `show conntrack-sync` | `status`, `statistics`, `cache` |
| `service › console-server` | `show console-server` | `ports`, `user` |
| `service › dhcp-server` | `show dhcp server` | `leases`, `static-mappings`, `statistics`, `vrf <x>` |
| `service › dhcpv6-server` | `show dhcpv6 server` | `leases`, `static-mappings`, `statistics` |
| `service › dns › forwarding` | `show dns forwarding statistics` | Latency ◦ and DNSSEC ◦ |
| `service › dns › dynamic` | `show dns dynamic status` | Dynamic DNS state |
| `service › ipoe-server` | `show ipoe-server` | `sessions`, `statistics` |
| `service › monitoring` | `show monitoring frr` | FRR monitoring |
| `service › ntp` | `show ntp` | `activity`, `sources`, `system` |
| `service › pppoe-server` | `show pppoe-server` | `interfaces`, `sessions`, `statistics` |
| `service › snmp` | `show snmp` | `community`, `mib`, `v3`; redact credentials |
| `service › ssh` | `show ssh` | `dynamic-protection`, `fingerprints` |
| `service › webproxy` | `show webproxy` | `blacklist`, `logs`, `update-log` |
| `system › OS › version` | `show version`, `show host`, `show date`, `show system uptime` | Version: `all`, `kernel`, `frr` |
| `system › cpu` | `show system cpu`, `show hardware cpu` | CPU state and inventory |
| `system › memory` | `show system memory`, `show hardware memory` | Memory state and inventory |
| `system › Storage` | `show system storage`, `show disk <x>`, `show raid <x>`, `show hardware storage` | Storage state and inventory |
| `system › Thermals` | `show environment sensors`, `show hardware` | Valid sensor readings only; `dmi`, `pci`, `usb` where supported |
| `system › CPU / Memory › processes` | `show system processes` | Process lists by CPU and RSS on their respective pages |
| `system › connections` | `show system connections` | System socket connections, distinct from conntrack |
| `system › routing-daemons` | `show system routing-daemons` | Routing-daemon state |
| `system › OS › kernel` | `show system kernel-messages`, `show kernel modules`, `show system kdump` | Kernel logs, modules, and dump status |
| `system › conntrack` | `show conntrack` | `table ipv4`, `table ipv6`, `statistics` |
| `system › flow-accounting` | `show flow-accounting interface <x>` | `host`, `port`, `top` |
| `system › sflow` | `show sflow` | sFlow state |
| `system › Offload` | `show system acceleration qat` | `status`, `interrupts`; FDO (formerly ASK2) ◦ where a verified source exists |
| `system › OS › images` | `show system image` | `details`; inspection only |
| `system › OS › updates` | `show system updates` | Update status only; no update action |
| `system › login` | `show system login users`, `show login`, `show users` | Login and session views |
| `system › secure-boot` | `show secure-boot` | `detail`, `keys`; public metadata only |
| `system › license` | `show license`, `show system activation` | License and activation status only |
| `vpn › ipsec` | `show vpn ipsec` | `sa`, `connections`, `state`, `policy`, `status`, `remote-access` |
| `vpn › ike` | `show vpn ike` | `sa`, `status` |
| `vpn › openconnect` | `show openconnect-server sessions` | OpenConnect sessions |
| `vpn › l2tp` | `show l2tp-server` | `sessions`, `statistics` |
| `vpn › pptp` | `show pptp-server` | `sessions`, `statistics` |
| `vpn › sstp` | `show sstp-server` | `sessions`, `statistics` |
| `vpp` | `show vpp`, `show interfaces vpp` | `acl`, `ipfix`, `nat`, `runtime`, `sflow` |
| `vrf` | `show vrf` | `vni` |

#### Configuration and Settings

| Navigation path | CLI reference | Options or supplemental evidence |
| --- | --- | --- |
| `configuration › tree` | `show configuration` | `all` includes defaults only when a verified source supplies them |
| `configuration › commands` | `show configuration commands` | Redacted command representation |
| `configuration › json` | `show configuration json pretty` | Native JSON only when available; label any other representation |
| `configuration › history` | `show system commit` | `diff <n>`; `file <n> compare <m>` |
| `configuration › saved vs running` ◦ | No single CLI equivalent | `/config/config.boot` against a verified running snapshot |
| `configuration › secondary sync` | `show configuration secondary sync` | Config-sync peer state |
| `settings` ◦ | No direct CLI equivalent | Read-only `service dashboard` overrides where supported; per-user display preferences in vyview's `settings.json` |

#### Interpretation and Validation Boundaries

- **QoS and plan %.** QoS may provide a configured per-uplink rate, not an ISP billing allowance or proof of purchased speed. Label that denominator and direction; use `100 × measured rate / configured rate` only for a valid positive rate. Byte totals and billing quotas are separate quantities; do not derive a quota from shaping configuration.
- **Log categories.** The supplied inventory's `45 show log categories` is an unverified count, not a fixed chip count. Discover categories and family/hook/chain/rule combinations on each supported image.
- **Firewall families.** The repeated five-screen family layout is requested scope, not evidence that every family supports every hook. In particular, verify bridge and raw-chain mappings independently; do not synthesize a leaf just because IPv4 has one.
- **Accounting.** Host totals, talkers, and WAN totals identify their measurement source, interval, resets, and offload coverage. First-seen MACs mean first observed by vyview, not necessarily new devices. Follow the [two-plane accounting contract](../architecture/system-architecture.md#2-two-plane-hardware-offload-model).
- **Configuration provenance.** `tree`, `commands`, and `json` label saved versus running data. The current saved snapshot and path-to-values JSON map are not native running configuration or a saved/running comparison. Native JSON, defaults, and semantic diffs need verified sources; a timestamp/hash heuristic must not be presented as a configuration diff. See [Configuration](pages/12-configuration.md).
- **Shared evidence, separate destinations.** The failover hub links service/config-sync/WAN/DHCP evidence; WAN address can reuse dynamic-DNS evidence; host talkers can reuse flow-accounting evidence. These links do not create duplicate collectors or new configuration nodes. `service dashboard` remains image-dependent and read-only here, not a newly invented settings schema.

### Route and State Contract

- URL paths identify stable views and entities; use real entity IDs and configuration paths. The current routes remain listed in the [route map](../reference/appendices.md#route-map).
- Query parameters may preserve shareable state such as `range`, `from`, `to`, `filter`, `sort`, `tab`, `sel`, `zone`, and `cmp`. Do not encode credentials, prompts, secrets, or transient AI state in a URL.
- Store personal presentation preferences (theme, density, units, timezone, default range, rail state and selected columns) per signed-in user in vyview's `settings.json` ([Storage Format §8](../architecture/storage-format.md#8-preferences-file-settingsjson)), never in router configuration. Without a signed-in identity, keep them in browser storage. Pinned views and other per-device state stay in browser storage.
- A link into Configuration may select a saved path. If the path disappears, show a notice and its nearest saved parent. Expanding a tree node does not navigate away.

---

## 4. Configuration and Safety Boundary

Configuration is a read-only inspector, not a web editor. It may show the saved/running configuration in supported formats (hierarchical, `set`-command, or JSON forms only when available), copied `set` lines, and a labelled diff or history. It must not stage edits, submit changes, or expose buttons named `commit`, `save`, `discard`, `rollback`, or equivalent.

The product's optional MCP write model remains separate and not implemented in the current binary. Any future MCP configuration change must follow VyOS's native `set → commit-confirm → save` workflow, with rollback protection and audit logging; this does not relax the web UI boundary. See [Security & MCP](../architecture/security-and-mcp.md).

---

## 5. Evidence and Migration Status

The [target navigation catalogue](#target-navigation-catalogue) specifies the supplied hierarchy. [VyOS-Native IA Research](../reviews/vyos-native-ia-research.md) supports its overall direction, but its sample references to rolling op-mode definitions do not validate every catalogue command or replace fixtures from each supported image. Before release, test the installed definition loader, configured-root ordering, tab support, CLI columns, and status codes on representative 1.5 LTS and rolling images. Adding an entry to this specification does not implement its navigation, collector, storage, or route.

`/tree?node=…` lists operational evidence; `/config?node=…` inspects the redacted **saved** configuration at a branch. Both are ordinary destinations in the same read-only UI. Missing CLI definitions, a missing saved configuration, or an unavailable collector do not justify substituting fixture data. The earlier [Operate IA Research](../reviews/operate-ia-research.md) still informs the questions the lenses answer.
