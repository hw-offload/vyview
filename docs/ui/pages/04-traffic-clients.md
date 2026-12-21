# Traffic & Clients

> **Primary Questions:** *"Who is using bandwidth?"* and *"What devices are visible to my router?"* (OT asset inventory) · **Routes:** `/clients`, `/clients/{id}`, `/conntrack`, `/nat`

> **Navigation:** The device index, new devices, top talkers, and usage live in the `hosts` lens. Connection tracking and NAT are separate `system` sub-items: `conntrack` (`/conntrack`) and `nat` (`/nat`). `conntrack` and the observed translations require the connection-tracking source; the configured NAT rules on the `nat` page come from the saved configuration ([Firewall & NAT](06-firewall-nat.md)).

---

## Layout & Key Views

### Hosts Lens (target views)

- **One merged device index.** Kea leases and reservations, netlink ARP/NDP neighbours, local DNS names, and OUI vendors are merged into one record per device. Show lease state and neighbour state separately; a lease's *online* flag is not reliable on its own. The same index powers the [CLI-shaped command palette](../information-architecture.md#2-cli-shaped-command-palette) and the table filter.
- **All Devices:** Searchable table with IP (v4/v6), hostname, MAC and vendor, VLAN, lease remaining or `static` / `ARP only`, first seen, last seen, live rate, and `24 h` usage.
- **Device Detail** (`/clients/{id}`): IP, MAC, vendor, hostname, VLAN, first seen, last seen, live rate, `24 h` and `30 d` usage, top flows, and firewall hits.
- **New Devices:** MACs first seen in the last `24 h` (and a longer review window), with the DHCP or ARP source that revealed them.
- **Top Talkers:** Live ranking as a `%` of WAN capacity with raw rates secondary; windows `10m` / `1h` / `24h`; per-period totals from the same conntrack source so live and historical values reconcile.
- **Usage History:** Per-device daily byte totals for `30 d` and the billing cycle.
- Report `Wi-Fi` only when a local Wi-Fi or AP integration is the source. Wi-Fi management and device pausing are out of scope.

### Top talkers tab

The tab answers *"who is using bandwidth right now, and with whom?"*, from the live conntrack table only: vyview keeps no flow history, so there is no time-window switch.

- **Order:** summary cards, then a band with the Sankey and the biggest active flows, then the talker records.
- **Sankey (`Top talkers → top destinations`):** server-rendered SVG. Left: the top `6` local talkers plus `other (N)`; right: the top `8` destinations plus `other (N)`; band width is bytes. A destination is `IP:port` for what a talker opened, and `IP (inbound)` for a connection a remote end opened (port forward). Remote ends are never named: no DPI, no reverse DNS, no DNS logging.
- **Biggest active flows:** the `20` largest flows by bytes with source, source port, destination, destination port, L4, state and bytes; local ends carry their DHCP or hosts name. Conntrack has no start time, so no "first seen" column.
- **Sample:** built from up to `1000` flows (`Built from N of M active flows`); talker records and counts still cover the whole table. The router's own connections are left out of the Sankey, the flows and the map, as they are of the records.
- Without byte accounting (`nf_conntrack_acct=0`) the band is omitted rather than drawn from zeros.

### Host map tab

A tab of its own (`/clients?tab=map`) that answers *"who talks to whom, and where are they?"*. It replaces the radial map; the layered L2 view stays on [Topology](16-topology.md).

- **Layout:** this router on the left; a box per interface (with its connected subnets and host count) holding the hosts on it, four per row; hosts behind a tunnel or an OSPF router in a box `via <router>`. Gateways first, then OSPF routers, BGP peers and groups, site tunnels, and one multicast/broadcast node, in a column on the right. Positions are stable between refreshes.
- **Arrows:** every flow between two drawn nodes merged into one arrow, pointing away from the side that opened the connections; width is bytes. Internet endpoints are drawn to the gateway (or the peer or tunnel their route leads to), multicast and broadcast to the one multicast node.
- **Lines and shapes:** squares are routers or gateways, circles hosts, rounded boxes BGP groups and multicast. Lines only join a node or box to the router it sits behind: dotted violet through a tunnel, dashed blue where the hop count is unknown (BGP, unreachable OSPF). Hop counts and the other facts are in each node's details.
- **Interaction:** hover shows every fact; click, tap or Enter pins them under the map and highlights the node's arrows and the nodes at their other end; Escape clears. Fit, zoom (buttons, wheel, pinch) and pan change only the browser's view; live updates keep the zoom and the pinned node. Without JavaScript the fitted map still renders.
- **Left out:** the router's own addresses as clients; endpoints counted on a gateway or peer are listed as its `Remote endpoints`.

### Leases tab

A tab of its own (`/clients?tab=leases`), shown only when `service dhcp-server`, `service dhcpv6-server` or `service router-advert` is configured. It answers *"what is the address of this device, what do we know about this address, and since when?"*.

- **One row per device:** keyed by MAC (from the DHCPv4 lease, the DHCPv6 lease's hardware address, or an Ethernet DUID-LL/DUID-LLT), else by DUID. Columns: name, status, IPv4 with a `static` tag, every IPv6 address with its source, MAC, pool, granted and expires. A static mapping without a lease is listed as a `reservation`. Ended leases (expired, released, declined) are hidden until `Include ended leases`.
- **Status:** `Online` when the ARP/NDP entry is reachable, delay or probe or the device has a live conntrack flow; `Idle` when the entry is stale; `Offline` otherwise. A lease alone never makes a device online.
- **IPv6 sources:** `DHCPv6` and `delegated prefix` from Kea; `SLAAC` for a global or ULA address in the NDP table on an interface whose router advertisement allows SLAAC (`NDP` otherwise). Link-local addresses are left out. SLAAC addresses have no lease, so their last communication and expiry read `not tracked`. Kea keeps no grant time for DHCPv6, only the last communication.
- **EUI-64:** a global (not ULA) SLAAC address whose interface ID is the modified EUI-64 of the neighbor's MAC gets an `EUI-64` tag; the device detail explains why ([RFC 8064](https://www.rfc-editor.org/rfc/rfc8064)) and what to use instead ([RFC 7217](https://www.rfc-editor.org/rfc/rfc7217), [RFC 8981](https://www.rfc-editor.org/rfc/rfc8981)). The router cannot tell a stable opaque address from a temporary one, so neither is labelled.
- **Find and filter (server-side GET form):** `q` searches name, IP, MAC, client ID and DUID; a search with one match opens that device. `fam` (`v4`, `v6`), `st` (`online`, `idle`, `offline`), `pool`, `all=1` and `eui=1` narrow the list; `dev` selects a device and `dev=-` keeps the details closed.
- **Cards:** DHCPv4 pool use, IPv6 leases (with delegated prefixes and SLAAC devices), online now, expiring within `1 h`, and MAC-based IPv6 devices (warning above `0`). The IPv6 cards appear only with DHCPv6 or router advertisements.
- **DHCP pools:** per subnet, usage against the configured ranges (warn `85 %`, critical `95 %`), leases, free, lease time, and the router, DNS and domain options handed out; high availability mode and peer when configured. Prefix-delegation pools count delegated prefixes.
- **IPv6 router advertisements (configuration only, radvd has no status source):** per interface, the M and O flags in plain words (for example `SLAAC and DHCPv6 addresses`), each prefix with its A and L flags and lifetimes, RDNSS, DNSSL, router lifetime, preference, MTU and interval, with VyOS's defaults where unset.

### Traffic and Conntrack Views

Uses **one rich inventory table plus purpose-built visualizations** — never repeating client data 3× across separate "Client identity evidence", "At a glance", and "Records" blocks:

- **Top Talkers Chart:** True **per-client stacked area chart** (top 6 clients + `other`) with Y-axis values and time labels, synchronized strictly to the page time range.
- **Client & OT Asset Inventory Table:** Displays **both RX and TX** rates/totals (uploads, backups, and exfiltration matter as much as downloads), IP/hostname, MAC + OUI vendor, privacy-randomized MAC badge, **connection type** (Wired vs. Wi-Fi, kept separate from online/idle status and disclosing its source such as AP integration or LLDP), switch port / AP, identity source (`DHCP`, `ARP`, `NDP`, `LLDP`), **first seen & last seen**, trend sparkline, **detected protocols** (including OT protocols: Modbus TCP, PROFINET, OPC UA, EtherNet/IP), hardware-offload indicator, and top destinations. Always state explicit cardinality counts (e.g., `"Showing top 50 of 47 active clients"`).
- **Traffic Paths (Sankey):** Lazy-loaded ECharts Sankey showing `WAN / VPN ↔ per-segment/VLAN` (`LAN`, `IoT`, `Guest`, `Lab`) **and inter-VLAN / IT↔OT flows** directly correlated with firewall zones. Omit meaningless constant status columns like `"Observed"`.
- **Conntrack table (`/conntrack`):** Dense virtualized flow table (refreshes every `5 s` **only while open**; no kill/flush controls) with validated quick filters (client, protocol, state, path, port), top-N by traffic, **client/DNS name resolution** (`nas-01 → github.com`), packets/bytes/age/timeout, hardware offload shown as **`%`** (`"80% via hardware"`) with explicit path (`HW` / `SW-flowtable` / `VPP` / `kernel`), link to the **matching firewall rule**, both `early_drop` and `insert_failed` table-pressure counters, and a plain-language **"Why isn't this flow offloaded?"** explanation (e.g., short-lived UDP below `hardware-offload-delay 500 ms`). Flags direct external DNS flows bypassing the router's resolver for the Firewall Security Check. NAT translation details live on the separate NAT page.
- **NAT translations (`/nat?tab=translations`):** Lists only SNAT/DNAT translations observed in conntrack entries, with a link back to the corresponding flow. The translation count comes from the full table; displayed records are limited by the probe snapshot. Configured rules are on the separate **Rules** tab and are never inferred from this list.

---

## Data Sources & Cadence

- **Two-Plane Per-Client Accounting (`10 s`):** Aggregates `CTNETLINK` `NEW`/`DESTROY` events and periodic stats, reconciled with the ASK2 hardware flow table (`ynl --family ask`) by client IP so hardware-offloaded flows are never under-reported.
- **Top talkers band and Host map (`3 s` conntrack cache):** up to `1000` flows from `vyview-probe` (the conntrack and NAT pages list the first `200`).
- **Host map routing (`5 s` cache):** the FRR routing table, `show bgp summary json`, and for OSPF `show ip ospf neighbor json`, `show ip ospf database router json`, `show ipv6 ospf6 neighbor json`, `show ipv6 ospf6 database router detail json` and `show ipv6 ospf6 json` (the OSPF queries only when that version has neighbors). Every `vtysh` runs one at a time, and pages that ask at the same moment share one refresh: each `vtysh` costs about 8 MB inside vyview's memory limit; WireGuard peers from `vyview-probe`; IPsec peers from the saved configuration. Without `vtysh` access the map falls back to connected subnets and the kernel default route.
- **Bounded Cardinality:** Tracks top `50` clients + `other` via a constant-RAM **Space-Saving / Heavy-Hitter Top-K sketch**.
- **Leases tab (on request; Overview counts cached `30 s`):** Kea memfile leases replayed from `/config/dhcp/dhcp{4,6}[-<vrf>]-leases.csv.2` then `.csv`, static mappings, pools and router advertisements from the saved configuration, and `RTM_GETNEIGH`.
- **Identity Enrichment (`5–10 s` for the device index, `30–60 s` for LLDP):** Kea control socket leases and reservations, `RTM_GETNEIGH`, lldpd, and the OUI database.
- **Persisted stores:** first-seen MACs and per-host daily byte totals, within the `vyview.ring` retention budget.
- **Cost:** `nf_conntrack_acct=1` and per-host aggregation must be profiled on the LS1046A `A72` before the `1–2 s` Overview top-talker cadence is committed.

---

## UX & Consistency Constraints

- Respect `privacy.per_client = off | aggregate | full` (no DNS query logging).
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (p. 17).
