# Review of issue icon picks

> **Disposition:** Review evidence only. The shipped icon contract is vyview's
> Carbon-style set in [`icons/`](../../icons/README.md), defined by the [Design System](../ui/design-system.md#4-iconography).
> This note recommends semantic choices; it does not add artwork or supersede
> the [Visual Asset & Icon Inventory](../ui/visual-asset-inventory.md).

## Sources and findings

Reviewed the complete pick list and rationale in [issue #3](https://github.com/hw-offload/vyview/issues/3)
and the complete pick list in [issue #4](https://github.com/hw-offload/vyview/issues/4),
plus the partial list in [issue #2](https://github.com/hw-offload/vyview/issues/2).
Issue #3 includes a six-page [semantics rationale PDF](https://github.com/user-attachments/files/36042699/Icon.semantics.rationale.-.Daegara.pdf).
Issue #2 covers 67 slots; issues #3 and #4 each cover 260.

The two complete lists use the same icon name for 173 of 260 slots, but differ
on the other 87. That is useful agreement on many metaphors, not agreement on
visual style: issue #4 specifies Font Awesome Pro Sharp Thin throughout. The
partial issue #2 list agrees by name with issue #3 on 23 of its 67 slots and
with issue #4 on 19. Issue #3's rationale is the strongest evidence for the
differences; issue #2 and #4 provide candidate alternatives, not a majority
decision.

The current comparison gallery has 260 semantic slots, but only 13 IDs
directly overlap the older issue lists. Do not copy their tables into templates
or assume their names still identify current slots. The gallery's Carbon
column classifies 41 candidates as name matches, 217 as related, and two as
unmapped. Related matches need a visual and meaning check before adoption.

## Best choices

The best result is to keep one icon family and take the strongest semantic
ideas from the issue proposals. Start from a Carbon drawing when it expresses
the meaning, modify it where it nearly does, and draw original, simple network
or OT pictograms where it does not. Do not ship the proposed Font Awesome Pro or mix unrelated outline,
solid, and thin styles. These constraints follow the current design contract
and licensing boundary, not the proposals' preferred source libraries.

Names in the choice column describe the proposed glyph or shape; they do not
approve artwork from that proposal's library. Resolve every choice to a Carbon
drawing in the comparison gallery, modified as needed, or to independently
authored original art.

| Issue slots | Recommended choice | Why |
| --- | --- | --- |
| `icon-router`, `icon-switch` | Carbon `router` and `switch-layer-2`, with distinct silhouettes. | Prevents two core topology node types from collapsing into generic hardware. |
| `icon-port-ethernet`, `icon-port-sfp` | Show an RJ45-like connector for Ethernet; use an original `sfp-cage` drawing when Carbon has no clear match. | A generic `plug` does not communicate the physical difference between port types. |
| `icon-plc`, `icon-svc-container`, `icon-svc-image` | Prefer an industrial controller/I/O drawing, not the generic CPU `microchip`; use original art if Carbon is still ambiguous. Keep running container distinct from image. | Keeps OT equipment distinct from router dataplane and system silicon; runtime and artifact differ. |
| `icon-firewall`, `icon-zone` | Carbon `firewall` for policy; a neutral `security` shield for a zone, without a checkmark. | A generic shield can confuse firewall policy with security posture or imply a zone is approved. |
| `icon-ring`, `icon-neighbor` | Use a distinct `topology-ring` motif for an MRP ring; represent a neighbor with connected/adjacent nodes, not a person. | Keeps OT topology recognizable without conflating peers with users or generic diagrams. |
| `icon-lag`, `icon-if-bond`, `icon-link`, `icon-fw-state-established` | Use aggregation/parallel lines for LAG and bond; reserve a single `link` for link identity and state. | Avoids reusing one generic link drawing for distinct physical and logical relationships. |
| `icon-if-vlan`, `icon-if-bridge`, `icon-if-tunnel`, `icon-if-veth` | Use `layers` for VLAN, a bridge/join for bridge, a tunnel for tunnel, and a peer relationship for veth. | Makes virtual interfaces visually distinct from physical Ethernet and one another. |
| `icon-if-ipv4`, `icon-if-ipv6` | Use one `ip` address glyph for IPv4 and IPv6; let the text label distinguish them. | Avoids suggesting different address semantics through decoration. |
| `icon-if-optical-rx`, `icon-if-optical-tx`, `icon-qos-ingress`, `icon-qos-egress` | Use paired `down`/`up` arrows for RX/TX and ingress/egress, with labels. | Direction remains explicit and does not rely on color or a secondary icon font. |
| `icon-route-rib`, `icon-route-fib`, `icon-route-vrf`, `icon-route-next-hop`, `icon-route-ecmp` | Distinguish RIB (`book`) from FIB (`table`); use `layers` for VRF, an arrow for next hop, and a split for ECMP. | These are different routing concepts; avoid using one table, branch, or network glyph for all. |
| `icon-route-bgp`, `icon-route-ospf`, `icon-route-bfd`, `icon-route-policy` | Use distinct exchange, topology, heartbeat, and filter metaphors. | Preserves useful protocol distinctions; no vendor logos are needed. |
| `icon-fw-matrix`, `icon-fw-chain`, `icon-fw-state-established`, `icon-fw-conntrack` | Use `grid` for the zone matrix; distinguish a `chain` from an established connection and a conntrack `list-details` view. | These related terms must not all look like a chain or generic table. |
| `icon-fw-accept`, `icon-fw-drop`, `icon-fw-reject` | Use `circle-check` for accept, `ban` for drop, and a hand/stop gesture for reject. | The three outcomes should remain distinct and understandable at table size. |
| `icon-nat-source`, `icon-nat-destination` | Use opposite `transfer-out` / `transfer-in` arrows. | Direction is clearer than duplicate doorway icons. |
| `icon-vpn-wireguard`, `icon-vpn-ipsec`, `icon-vpn-openvpn` | Give WireGuard and IPsec distinct, neutral protocol metaphors; use a recognizable OpenVPN mark only if trademark and redistribution checks allow it. | Prevents conflation while avoiding an unreviewed vendor mark in the public sprite. |
| `icon-vpn-peer`, `icon-vpn-endpoint` | Use a remote-device symbol for the peer, not a user; use `location-dot` for the endpoint. | Separates identity from network location. |
| `icon-vpn-handshake-stale`, `icon-vpn-keepalive`, `icon-vpn-certificate`, `icon-vpn-expiry`, `icon-vpn-cipher` | Use a clock for stale handshake/expiry, heartbeat for keepalive, and distinct certificate/key/cipher symbols. | Age, liveness, credential material, and encryption are different states or objects. |
| `icon-svc-dhcp`, `icon-svc-lease`, `icon-svc-pool`, `icon-svc-reservation`, `icon-svc-dns`, `icon-svc-ntp`, `icon-svc-ptp` | Use service-specific DNS and clock glyphs; distinguish lease, pool, and reservation. | Avoids collapsing local allocation, remote resolution, and time synchronization into a generic server. |
| `icon-svc-cache-hit`, `icon-svc-cache-miss`, `icon-svc-dnssec` | Use check/question for hit/miss and `shield-check` for DNSSEC, without using the shield as a generic firewall icon. | Reuses familiar status cues while keeping them specific to their service context. |
| `icon-svc-socket`, `icon-svc-unit` | Use separate socket and system-unit symbols. | A communication endpoint and service definition are not interchangeable. |
| `icon-qos-cake`, `icon-qos-tin`, `icon-qos-queue`, `icon-qos-backlog`, `icon-qos-ecn`, `icon-qos-drop`, `icon-qos-latency`, `icon-qos-jitter`, `icon-qos-priority`, `icon-qos-limit` | Use layers for CAKE and distinct queue, backlog, ECN/drop, latency, jitter, priority, and limit metaphors. | Keeps operational evidence distinct instead of overloading a generic sliders icon. |
| `icon-dp-fast`, `icon-dp-slow`, `icon-dp-ask2`, `icon-dp-vpp`, `icon-dp-flowtable`, `icon-dp-xdp`, `icon-dp-caam`, `icon-dp-qat` | Use a bolt for fast path, chip for CPU/software path, and distinct symbols for each engine when needed; give ASK2 a subtle hardware-path distinction. | Makes acceleration path and mechanism explicit without treating every engine as a chip. |
| `icon-metric-flows`, `icon-metric-avg`, `icon-metric-baseline`, `icon-chart-live`, `icon-chart-sparkline`, `icon-chart-heatmap`, `icon-chart-histogram`, `icon-chart-sankey`, `icon-chart-crosshair` | Prefer chart marks: average, baseline, histogram, heatmap, sparkline, Sankey, and crosshair should read as their data shape. | A purpose-built chart is clearer than decorative library icons for quantitative data. |
| `icon-sys-core`, `icon-sys-frequency`, `icon-sys-temp`, `icon-sys-fan`, `icon-sys-memory`, `icon-sys-storage`, `icon-sys-read`, `icon-sys-write` | Use distinct chip/core, sine wave, thermometer, fan, memory, storage, and read/write symbols; draw an original fan if needed. | Prevents a single microchip or database glyph from standing in for every resource. |
| `icon-ha-vrrp`, `icon-ha-master`, `icon-ha-backup`, `icon-ha-vip`, `icon-ha-failover`, `icon-ha-failback`, `icon-ha-heartbeat`, `icon-ha-split` | Use paired paths for redundancy, distinct master/backup roles, directional failover/failback, heartbeat, and a visibly broken split-brain path. | HA status is safety-relevant; related states must not share an ambiguous copy or link glyph. |
| `icon-cfg-tree`, `icon-cfg-diff`, `icon-cfg-added`, `icon-cfg-removed`, `icon-cfg-commit`, `icon-cfg-audit`, `icon-cfg-redacted` | Use a tree for config hierarchy, code/diff for changes, timestamped document/history for audit, and eye-off/lock for redaction. | Communicates structure, modification, provenance, and hidden data separately. |
| Shared status | Pair every status glyph with text; use distinct silhouettes for healthy, warning, critical, info, unknown, stale, and unavailable. | Preserves accessibility and prevents color or icon-family changes from carrying the only meaning. |
| Actions and navigation | Use familiar single-family symbols for search, settings, close, refresh, copy, export, and theme. | These common controls benefit more from consistency than novelty. |

### Remaining issue slots

The remaining slots follow the same rules. Common controls use familiar
single-family symbols; the domain choices below avoid conflating related
networking concepts.

| Issue slots | Recommended choice |
| --- | --- |
| `icon-nav-overview`, `icon-nav-interfaces`, `icon-nav-interface-detail`, `icon-nav-traffic`, `icon-nav-routing`, `icon-nav-firewall`, `icon-nav-vpn`, `icon-nav-services`, `icon-nav-qos`, `icon-nav-dataplane`, `icon-nav-system`, `icon-nav-config`, `icon-nav-logs`, `icon-nav-health`, `icon-nav-diagnostics`, `icon-nav-topology`, `icon-nav-settings`, `icon-nav-redundancy`, `icon-nav-palette`, `icon-nav-home` | Choose one page-identity glyph per root (dashboard, connector, inspection, chart, route, firewall, locked tunnel, service stack, queue/sliders, chip, chassis, code/document, timeline, health, probe, graph, gear, paired paths, terminal, house). Reuse it consistently in rail, palette, and page identity. |
| `icon-action-search`, `icon-action-filter`, `icon-action-sort`, `icon-action-expand`, `icon-action-collapse`, `icon-action-back`, `icon-action-forward`, `icon-action-refresh`, `icon-action-pause`, `icon-action-resume`, `icon-action-copy`, `icon-action-export`, `icon-action-download`, `icon-action-share`, `icon-action-zoom-in`, `icon-action-zoom-out`, `icon-action-fullscreen`, `icon-action-theme`, `icon-action-pin`, `icon-action-close` | Use conventional search, funnel, sort arrows, chevrons, directional arrows, refresh, pause/play, copy, export/download, share, magnifiers, expand, theme, pin, and close drawings. Keep their weight and optical size consistent. |
| `icon-access-point`, `icon-host`, `icon-phone`, `icon-camera`, `icon-cloud`, `icon-subnet`, `icon-trunk` | Use radio/wireless equipment, endpoint, phone, camera, cloud, grouped-address boundary, and layered-trunk metaphors. Keep a subnet distinct from a single host. |
| `icon-if-physical`, `icon-if-loopback`, `icon-if-pppoe`, `icon-if-wireless`, `icon-if-mac`, `icon-if-mtu`, `icon-if-duplex`, `icon-if-autoneg`, `icon-if-carrier`, `icon-if-crc`, `icon-if-drops` | Use connector, loop arrow, PPPoE connection, Wi-Fi, address/fingerprint, ruler, opposing direction arrows, refresh, signal, error, and filtered-drop meanings respectively. Use text labels for protocol and measurement detail. |
| `icon-route-static`, `icon-route-default`, `icon-route-connected`, `icon-route-blackhole`, `icon-route-as-path`, `icon-route-prefix`, `icon-route-distance`, `icon-route-metric`, `icon-route-map`, `icon-route-community`, `icon-route-lookup` | Use pin, globe, connected plug, ban, ordered path, network prefix, ruler, gauge, map, tags, and search/locate. Do not overload the generic route symbol for every route attribute. |
| `icon-fw-rule`, `icon-fw-counter`, `icon-fw-forward`, `icon-fw-inbound`, `icon-fw-outbound`, `icon-fw-local`, `icon-fw-state-new`, `icon-fw-state-related`, `icon-fw-state-invalid`, `icon-fw-log` | Use a distinct ACL/rule mark, hash/count, arrow, directional entry/exit, local/home, plus, branch, warning, and document. Keep rule action symbols separate from packet direction and state. |
| `icon-nat-masquerade` | Use a transformation/identity-mask metaphor, not the source/destination direction marks. |
| `icon-vpn-handshake`, `icon-vpn-overlay`, `icon-vpn-allowed`, `icon-vpn-rekey`, `icon-vpn-key`, `icon-vpn-auth-failed`, `icon-vpn-ike`, `icon-vpn-child-sa`, `icon-vpn-rx`, `icon-vpn-tx` | Use handshake, overlay graph, allow-list, rotation, key, failed identity, control sliders, branch/child association, and download/upload directions. Avoid reusing one lock for all VPN concepts. |
| `icon-svc-ddns`, `icon-svc-ssh`, `icon-svc-lldp`, `icon-svc-snmp`, `icon-svc-restart`, `icon-svc-listener` | Use refresh-plus-domain, terminal, broadcast discovery, chart/telemetry, restart arrow, and ear/listener. Do not use the broadcast glyph for Wi-Fi. |
| `icon-metric-rx`, `icon-metric-tx`, `icon-metric-pps`, `icon-metric-bytes`, `icon-metric-topn`, `icon-metric-client`, `icon-metric-protocol`, `icon-metric-port`, `icon-metric-peak`, `icon-metric-anomaly` | Use directional arrows, a rate gauge, storage/database, ranking, person/client, protocol chart, plug/port, peak, and warning. Keep series units and labels visible. |
| `icon-sys-cpu`, `icon-sys-boot`, `icon-sys-power`, `icon-sys-voltage`, `icon-sys-swap`, `icon-sys-pressure`, `icon-sys-process`, `icon-sys-uptime`, `icon-sys-flash`, `icon-sys-wear`, `icon-sys-retention`, `icon-sys-ring` | Use processor, boot/start, power, voltage bolt, exchange, gauge, process gears, stopwatch, flash card, wear/battery, history clock, and storage-ring metaphors. Distinguish current boot from next boot. |
| `icon-ha-priority`, `icon-ha-preempt`, `icon-ha-sync`, `icon-ha-wan`, `icon-ha-track` | Use rank, upward promotion, synchronized arrows, WAN globe, and tracking/eye. Keep these separate from master/backup roles and actual failover events. |
| `icon-ot-manager`, `icon-ot-client`, `icon-ot-blocked`, `icon-ot-recovery`, `icon-ot-hmi`, `icon-ot-sensor`, `icon-ot-clock` | Use a ring manager, networked client, ban, recovery timer, operator display, sensor, and precision clock. Prefer original OT artwork when generic Carbon symbols obscure the equipment. |
| `icon-chart-history` | Use a clock with return/history cue, distinct from the live/record indicator. |
| `icon-log-journal`, `icon-log-tail`, `icon-log-event`, `icon-log-debug`, `icon-log-info`, `icon-log-warning`, `icon-log-critical`, `icon-alert-active`, `icon-alert-muted`, `icon-alert-resolved`, `icon-alert-threshold`, `icon-alert-unknown` | Use book, terminal, event flag, bug, info, warning, critical mark, bell, muted bell, resolved check, threshold sliders, and unknown question. Pair severity and alert states with text; never rely on color alone. |
| `icon-cfg-rollback` | Use a clear reverse/restore arrow, distinct from forward commit and ordinary refresh. |
| `icon-uplink`, `icon-downlink` | Use labeled directional arrows; don't imply that a link is healthy merely because it points up. |

## Implementation guidance

1. Treat the [current 260-slot comparison gallery](../icon-comparison.html)
   and [semantic inventory](../ui/visual-asset-inventory.md) as the current
   slot vocabulary, not the older issue tables.
2. Select the Carbon glyph by inspecting its actual drawing at 16–20 px in the
   gallery. A matching name is not proof of semantic fit. Promote a `related`
   match only when it passes that review.
3. Modify a seeded Carbon drawing when it nearly fits; draw original artwork
   when none communicates the object clearly. Keep it simple, independently
   authored, and never traced from another library's licensed artwork. The
   workflow is in [`icons/README.md`](../../icons/README.md).
4. Keep status text and labels; do not encode state with color, icon weight, or
   a second icon family.

This is a recommendation list, not an implementation checklist. The current
sprite remains limited to symbols actually used by shipped UI.
