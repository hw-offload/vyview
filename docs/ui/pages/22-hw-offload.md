# Offload

> **Primary Question:** *"Which port is on Kernel, FDO or VPP, how much of its traffic does the hardware forward, and if not all of it, why not?"* · **Navigation:** [System › Offload](11-system.md#component-pages) (`/system/offload`) · **Legacy route:** `/offload`

---

## Scope

This view collects every data point the FDO hardware flow offload engine (formerly ASK2) and the NXP DPAA1 blocks around it report on the LS1046A: FMan, QMan, BMan, MURAM, CAAM and the WireGuard DPAA fast path. It also shows the generic offload sources available on any router: conntrack offload state, configured flowtables, NIC offload features and per-CPU softnet load. It is deliberately comprehensive and expected to be trimmed. [Dataplane / Acceleration](10-dataplane.md) defines the overview; the views below define the drill-down on that same destination after the [route migration](11-system.md#route-migration).

The page is listed when `vyview-probe` answers `GET /v1/offload` or the VyOS configuration defines a flowtable. Every view is hidden when it has no readings, so a router without FDO or VPP shows only the generic views.

```mermaid
flowchart LR
    subgraph probe["vyview-probe (root, read-only)"]
        Y["ynl --family fdo<br/>get-info, get-muram,<br/>get-port-stats, dump-flows, dump-sas"]
        M["/sys/module/fdo/parameters"]
        D["debugfs: fman_pcd/0/fe_port,<br/>CAAM ctl counters, dpaa_wgfp/stats"]
        E["ethtool -S / -k,<br/>/sys/class/net/*/fqids, bpids,<br/>device tree FMan ports"]
        P["/proc/interrupts, /proc/net/softnet_stat,<br/>/proc/crypto"]
    end
    Y & M & D & E & P --> O["GET /v1/offload"]
    O --> L["live provider<br/>(stale-while-revalidate, 10 s)"]
    C["conntrack snapshot"] --> L
    F["VyOS config: port offload, VPP, flowtables"] --> L
    L --> PG["/system/offload views"]
```

---

## Port modes

VyOS Frontier runs each Ethernet port in one of three modes. The overview shows them first.

| Mode | Code | Saved configuration | Running check |
| --- | --- | --- | --- |
| Kernel | S0 | Neither of the lines below; every port boots here | Not in the FMan armed-port list |
| FDO | S1 | `interfaces ethernet ethN offload ipv4` and/or `ipv6` | FMan RX port armed in `fman_pcd/0/fe_port` |
| VPP | S2 | `vpp settings interface ethN` | Not collected; the page says so |

- VyOS refuses FDO and VPP on the same port.
- `fe_port` lists FMan port IDs, not interface names. The probe names them from the device tree: the first `fsl,fman-ports` phandle of the interface's MAC node is its RX port, and that port's `cell-index` is the ID. This follows a renamed interface, which a fixed board map would not. While any armed port has no name, the other ports read **Not known** instead of **Kernel**.
- When the configuration and the running state differ, the port shows both, for example "Set to FDO, running Kernel".

## Views

The views are child links under **System › Offload**. The overview is the bare page path.

| View | Shows | Source |
| --- | --- | --- |
| Overview | Mode per port; hardware and CPU share of bytes on FDO ports (a rate over the last sample interval when two samples exist, otherwise cumulative since module load); one row per FDO port; fallback reasons since load and per second; flow table, MURAM and offloaded connections; readings the backend does not collect | VyOS configuration; FDO `get-port-stats`, `get-info`, `get-muram`, `dump-flows`; `fe_port`; conntrack |
| One view per FDO port (`?tab=ethN`) | Families, armed state, received and sent share, the port's flows among the router's 20 largest, queue and error counters, reserved MURAM, CPU policer drops, NIC features | As above; `ethtool -S` / `-k`; `/sys/class/net/<if>/fqids`, `bpids`; `punt_rate_stats` |
| Flows | The 20 largest FDO flows by bytes with path, NAT, age and idle time; flow counts by state, address family, NAT, protocol and FMan port | FDO `dump-flows` (every 15 s) |
| Engine | Driver and microcode versions, capability bits, policy epoch, revocation state, unresolved flows, every readable `fdo` module parameter; MURAM composition; punt policer and KeyGen class counters per FMan port | FDO `get-info`, `get-muram`; `/sys/module/fdo/parameters` |
| CPU path | Conntrack connections in hardware, flowtable and slow path, configured flowtables, conntrack occupancy; softnet per CPU; QMan, BMan, FMan and CAAM interrupts; queue counters and NIC features of ports without their own view | conntrack snapshot; VyOS configuration; `/proc/net/softnet_stat`, `/proc/interrupts`; `ethtool` |
| Crypto | Registered generic software, x86 AES-NI/VAES and Arm CPU instruction drivers, and dedicated AMD CCP, Intel QAT and NXP CAAM drivers. Where measured: CAAM controller request and byte counters, hardware ESP SAs, and WireGuard fast-path counters | `/proc/crypto`; CAAM debugfs `ctl/*`; FDO `dump-sas`; `dpaa_wgfp/stats` |

Kernel and VPP ports have no view of their own. Their traffic is not in the FDO share.

---

## Collection rules

- `vyview-probe` runs only allowlisted, read-only commands: `ynl` with the `fdo` family (falling back to the legacy `ask` family) and only the `get-info`, `get-muram`, `get-port-stats`, `dump-flows` and `dump-sas` operations; `ethtool -S` and `ethtool -k` on validated interface names. Every other `ynl` operation is refused.
- Collection is serialized, so at most one Python `ynl` child runs at a time under the probe's `MemoryMax`. Snapshots are cached for 2 s, about the rate at which FDO refreshes its silicon counters; flow and SA dumps run at most every 15 s. A truncated flow dump is reported as such instead of being listed partially.
- `fault_*` and write-only module parameters are never read. CAAM key-blob files (`kek`, `tkek`, `tdsk`) are never opened, and FDO does not export SA key material.
- The Crypto view can show recognized `/proc/crypto` driver families without the probe. Registration does not prove a workload used that driver, measure throughput, or describe user-space implementations. CPU instructions accelerate work on the CPU; they are not device offload. An absent driver does not prove absent hardware.
- The live provider serves the last snapshot immediately and refreshes it in the background, so navigation never waits for the probe; only the first `/offload` request does.

---

## Additional Vitals Backlog

These additions refine the page above. Each one appears only after its source has been verified on a router kernel; a driver or debugfs directory is not evidence that a counter exists. They change no existing view contract, and absent sources stay hidden rather than showing zero.

### Mainline sources

| Addition | View | Source | Display rule |
| --- | --- | --- | --- |
| Hardware and CPU throughput history per port | Overview, FDO port | Stored FDO `get-port-stats` samples | Stack hardware and CPU; leave gaps where a sample is missing |
| Largest flows per port | FDO port | FDO `dump-flows` | Keep the largest flows of each port instead of 20 for the router |
| VPP running state per port | Overview | VPP service state and its AF_XDP sockets | Show VPP as running only when both confirm it |
| Hardware shaper and policer drops | FDO port | `tc` class and filter statistics | Show only counters marked as hardware-offloaded |
| MAC statistics: frames, bytes, FCS errors, undersize, oversize, jabber, fragments and the frame-size histogram | FDO port | `ethtool` standard statistics groups on the FMan MAC | Separate wire-level MAC counters from FDO hardware-forwarded counters; never add them into the offload share |
| Pause frames sent and received | FDO port | `ethtool` pause statistics | Show only when the driver reports pause counters; describe them as link-partner backpressure, not packet loss |
| Rates for WireGuard fast-path failures | Crypto | Successive `dpaa_wgfp/stats` samples | Show per-second rates between valid samples next to totals since load; hide the rate after a counter reset or a missing sample |
| Change markers | Overview | FDO policy epoch and revocation state; error-counter increments | Draw a labelled vertical marker when a measured value changes; never infer a cause |
| MURAM peak and composition | Engine | FDO `get-muram` | Show the peak measured during the selected range. "Other" is total − free − flow table and must be labelled **computed** |

### NXP SDK sources only

Show these only on kernels that expose the corresponding files. The current qbman driver exposes none of them.

| Addition | View | Source | Display rule |
| --- | --- | --- | --- |
| QMan free frame-descriptor records (PFDR) and BMan free buffer-pointer records (FBPR) | FDO port | SDK QMan/BMan sysfs | Show a gauge against the reported capacity only |
| Hardware free-buffer count and depletion state per BMan pool | FDO port | SDK BMan pool-state query | This is the only valid source for BMan occupancy or a "running out of buffers" status; driver `bpool` seeded counts are not a substitute |
| FMan port drops by cause and FMan internal load: tasks, open DMAs, FIFO use and FIFO stalls | FDO port | SDK FMan port sysfs | Label each drop by the cause the hardware reports |
| Work-queue and channel depths; CEETM queue occupancy | FDO port | SDK QMan debugfs queries | Show as a heatmap only when queue identities are stable |
| Parser, KeyGen and policer counters beyond the FDO module parameters | Engine | SDK FMan debugfs or sysfs | Show only the counters the driver names |
| QMan and BMan single-bit ECC error counts and error status | FDO port | SDK QMan/BMan sysfs | Show increments as hardware-health warnings with their source |

Queries that issue management commands to QMan or BMan must run in `vyview-probe`, be serialized with the other offload collectors, and be refreshed at most every 30 s. Never read raw registers or `/dev/mem`.

### Elsewhere, not on this page

- **DDR EDAC errors and LS1046A thermal zones:** under [System › Thermals](11-system.md#component-pages).
- **SFP and PHY optics, and link flaps:** on [Interface detail](03-interface-detail.md).
- **Kernel-log ECC messages:** on [Logs](13-logs-events.md), linked from a hardware-health warning.
- **Time-to-full MURAM projection:** rejected for now; extrapolating flow growth would introduce an unvalidated prediction.

---

## Caveats

- The `bpool` counter from `dpaa_eth` is the number of buffers the driver seeded into its BMan pool, not the hardware free-buffer count. The NXP qbman driver exposes no PFDR, FBPR or pool-depletion counters, so those are not shown.
- Port shares count FDO ports only. Traffic on interfaces FDO does not manage is not in the percentage.
- FDO flows are unidirectional and are not conntrack entries; the conntrack share on the Overview and CPU path views is a separate measure and is labelled as connections.
- First-seen and last-seen times use `CLOCK_MONOTONIC` and are shown as ages.
