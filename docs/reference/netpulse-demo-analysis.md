# NetPulse Demo Analysis

> Source: public demo at https://demo.netpulse.cloudless.club/ (NetPulse v2.50.0 UI, build `105f9101`), captured 2026-12-11 at 1440×900 in dark theme. All data is simulated by the demo. NetPulse ([gnacho/netpulse](https://github.com/gnacho/netpulse)) is a third-party AGPL-3.0 product; this note records design observations only and copies no code or artwork. The review screenshots named below (`overview.png` and others) stay outside the repository; open the demo to see each screen.

## 1. What it is

NetPulse is a self-hosted React/Vite PWA (dark-first, `i18next` locales EN/ES/ZH/RU) that monitors a home **OpenWrt** router fleet. Unlike vyview, it is not read-only: it has firmware flashing, an optional per-router agent, ntfy/Telegram notifications, MQTT publishing, Proxmox and AdGuard integrations, and an MCP endpoint for AI assistants. Its demo mode shows a persistent banner ("changes are not applied to the system") and disables mutating settings.

## 2. Information architecture

Left rail, collapsible, with live badges and a `LIVE` stream indicator and build hash at the foot:

| Route | Page | Notes |
| --- | --- | --- |
| `/` | Overview | Health score, alerts, WAN chart, fleet cards, service cards, top clients |
| `/routers`, `/routers/:id` | Fleet / unit detail | Cards, comparison table, per-unit performance and ports |
| `/devices` | Clients | KPI strip + filterable table |
| `/topology` | Topology | Force-directed live map + links table |
| `/wifi/channel-plan` | Channels | Spectrum occupancy and channel suggestion (informational) |
| `/firmware-upgrades` | Firmware upgrades | Admin-only; optional via Settings "Labs" |
| `/alerts` | Alerts | Severity counters, filters, snooze |
| `/reports` | Reports | Availability by minute coverage, 7–60 d |
| `/settings`, `/help`, `/whatsnew` | Settings, guide, release notes | Help quotes real UI labels |

Header: page title, refresh, theme toggle, alert bell with unread count; `Ctrl/Cmd-K` command palette.

## 3. Page patterns worth noting

- **Overview hero** (`overview.png`): greeting + alert count, latency and client count, a ring gauge 0–100 with a verbal grade ("EXCELLENT") and four sub-scores (WAN, Wi-Fi, Infra, Services) as thin bars. One number summarises state; the breakdown is one glance away.
- **WAN traffic**: live-badged area chart, `Curve`/`Bars` toggle, `1h/24h/7d/30d` range, then four stat tiles (peak, average, total, loss now). A visually hidden data table ("Traffic data (24h)") backs the chart for accessibility.
- **Fleet cards**: score ring, CPU/RAM/temp/clients, sparkline, uptime and status chip; a warning unit gets an amber border and an inline reason ("High temperature: 71 °C · ventilation recommended"). A comparison table and an agent-status table sit below the cards.
- **Unit detail** (`routers-flint2.png`): health ring, 1h/24h/7d performance chart with peak annotation ("peak 61 % at 21:00"), info block (firmware with up-to-date chip, last reboot with reason), WAN panel (public IP masked `84.122.x.x`, ISP, daily total, latency), service panels, and an **Ethernet ports** map (WAN/LAN speeds, what is plugged in).
- **Clients** (`devices.png`): KPI strip (online, new 7 d, weak signal, protected by DNS filter, roaming 24 h) above a filterable table with type, IP/MAC, lease, unit, band, signal dBm, traffic, first/last seen. Weak-signal filter is a threshold selector (`≥ -70/-80/-90 dBm`).
- **Topology** (`topology.png`): force-directed map with Internet → gateway → APs → switches/hypervisor → clients, link colour by band/connection, dashed purple for VPN tunnels, red dashed for down peers, zoom/fit controls, `Labels` toggle, a legend, and a text **links table** with per-link sparkline so the map is not the only access path.
- **Alerts** (`alerts.png`): severity counters ("0 critical — touch wood"), category chips (Router, Internet, Clients, Signal, VPN, System), grouped by day, per-row read / snooze (1 h … 7 d) / details actions. Snoozing keeps the alert in the log and continues monitoring.
- **Settings**: units (Mbps vs MB/s, °C/°F, decimal notation), refresh interval (3/5/10 s/paused), thresholds with hysteresis and "samples to close the alert", theme (Dark/Light/System), four palettes (NetPulse, Warm NOC, Phosphor, Electric), density (Comfortable/Compact), animation off switch, feature toggles ("Labs"), notification channels.

## 4. Visual language

Dark navy surfaces with a single teal/cyan accent, amber for warning, violet for VPN, red for offline. Monospace uppercase micro-labels with letter spacing for metrics (`LATENCY`, `PEAK IN RANGE`), larger proportional numerals for values, rounded cards with soft glow on state. Rounded geometry and gradient glow contrast with vyview's flat square geometry (`docs/ui/design-system.md`).

## 5. Data/API surface observed

Read endpoints (JSON, polled): `/api/health`, `/api/system/info`, `/api/collector/metrics`, `/api/devices`, `/api/presence/roaming`, `/api/routers/:id/ports/wan/series`, `/api/wifi-sles`, `/api/wifi/channel-plan`, `/api/topology/overrides`, `/api/dns/overview?window=24h`, `/api/speedtest/{status,history}`, `/api/reports/availability`, `/api/firmware-upgrades`, `/api/firmware/releases`, `/api/announcement`, `/api/auth/me`, `/api/tokens`, and `/api/settings/*` (thresholds, speedtest, wanspeed, services, integrations, ntfy, telegram, orchestration, history-limit, alerts-lang). Two demo pages failed to load (`/firmware-upgrades` JSON parse error, `/reports` "Could not load"), showing that every route needs a real empty/error state.

## 6. Takeaways for vyview

Adopt or evaluate (all compatible with read-only):

1. A single **0–100 health score with named sub-scores** on Overview (`docs/ui/pages/01-overview.md`).
2. **Visually hidden data table behind each chart** for screen readers and CSV copy; matches the WCAG goals in the design system.
3. **Text links table beside the topology map** with per-link sparkline, speed and status.
4. **Inline reason text on warning cards** instead of colour only.
5. **Hysteresis and "samples to close"** wording for alert thresholds in the alert page spec.
6. **Peak annotation and four summary tiles** (peak, average, total, loss now) under range charts.
7. **Ports map per unit**: speed, link partner, in-use/free.
8. **Masked public IP** (`84.122.x.x`) by default, consistent with vyview's redaction stance.
9. **Demo banner pattern** for vyview's own demo server.
10. **Help page that quotes exact UI labels**, kept in sync with the build.

Avoid or defer: mutating features (firmware flashing, settings writes, notification config, snooze state), decorative glow and rounded geometry, and four palettes (conflicts with the single flat design system).

Gaps vs vyview scope: NetPulse has no routing (FRR/BGP/OSPF), firewall/NAT counters, VPN beyond WireGuard, QoS/CAKE, or hardware-offload telemetry; those are vyview differentiators.
