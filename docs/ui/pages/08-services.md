# Services

> **Primary Question:** *"Are local router services, containers, and control sockets healthy?"* · **Route:** `/services`

---

## Layout & Key Views

- **Service & Control-Socket Health Strip (Top):** Displays live operational status for each enabled service alongside **explicit per-daemon control-socket health** (`Kea`, `VICI`, `Podman`, `D-Bus`, `vyview-probe`) so localized daemon failures surface immediately as clear degraded badges rather than empty tables.
- **Containers (Podman):** Read-only inventory of VyOS `set container` workloads with image, state and network; each row links to the [Containers](21-containers.md) page for the network map, health and resource use (strictly zero start/stop/exec controls).
- **DHCP (Kea IPv4 & IPv6):** Pool utilization bars (warn `> 90%`) with exact used/free counts, active leases, and static reservations.
- **DNS (PowerDNS Recursor):** Query rate, cache hit ratio, SERVFAIL/NXDOMAIN rates, and upstream forwarders (zero per-client DNS query logging).
- **Local DNS (preview):** Names defined under `system static-host-mapping`, with their IPv4 and IPv6 addresses and aliases, from the saved configuration. A note says who can resolve them: VyOS writes them to the hosts file, which the DNS forwarder serves to clients unless `ignore-hosts-file` is set. Records under `authoritative-domain` are not listed.
- **Time Sync (Chrony NTP & PTP):** Synchronized stratum, offset, jitter, sources (warn unsynchronized `> 10 min`), plus **PTP clock offset and sync state** when `ptp4l`/`phc2sys` is present.
- **Additional Router Services (shown when configured):** Active SSH sessions (read-only; no session kill), LLDP neighbor table, mDNS repeater, IPv6 Router Advertisements, Dynamic DNS (warn mismatch `> 15 min`), UPnP/NAT-PMP mappings, and SNMP summary (communities/secrets redacted).

*Configured service views map to `service`; routing to `protocols`; VPN interfaces to `interfaces`; and VRRP / `conntrack-sync` to `high-availability` where the installed image and sources support them. The [Redundancy](18-redundancy.md) page is the detail view for that root, not a separate invented config section.*

---

## Data Sources & Cadence

- **Podman:** The live Services page requests `GET /v1/containers` from `vyview-probe` over its private UNIX socket. The probe serves the snapshot that `vyview-podman` writes from `/run/podman/podman.sock` every `10 s`, and cannot reach the socket itself; `podman.socket` must be active for runtime data, and a snapshot older than `30 s` counts as unavailable. An unavailable probe or container list falls back to saved `container` configuration, not an inferred running state. An empty live inventory stays empty. The snapshot can include one-shot stats, but the current Services table displays image, state, network and source.
- **Kea (`30 s`):** JSON UNIX sockets (`/run/kea/dhcp4-ctrl.sock`, `dhcp6-ctrl.sock`).
- **PowerDNS (`30 s`), Chrony (`60 s`), LLDP (`60 s`), PTP (`1 s` when present):** Allowlisted read-only sockets/commands (`rec_control`, `chronyc`, `lldpcli`, `pmc`/`phc2sys`).
- **SSH sessions (`30 s`):** `/run/utmp` / `sshd` journal events (no `w` subprocess).

---

## UX & Consistency Constraints

- Never expose container lifecycle, lease-revocation, or SSH session-kill actions.
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (pp. 19–20).
