# HW Offload

> **Primary Question:** *"How much of my traffic does the hardware forward without the CPU, and if not all of it, why not?"* · **Navigation:** [System › Offload](11-system.md#component-pages) (`/system/offload`) · **Legacy route:** `/offload`

---

## Scope

This view collects every data point the FDO hardware flow offload engine (formerly ASK2) and the NXP DPAA1 blocks around it report on the LS1046A: FMan, QMan, BMan, MURAM, CAAM and the WireGuard DPAA fast path. It also shows the generic offload sources available on any router: conntrack offload state, configured flowtables, NIC offload features and per-CPU softnet load. It is deliberately comprehensive and expected to be trimmed. [Dataplane / Acceleration](10-dataplane.md) defines the overview; the tabs below define the drill-down on that same destination after the [route migration](11-system.md#route-migration).

The page is listed when `vyview-probe` answers `GET /v1/offload` or the VyOS configuration defines a flowtable. Every tab is hidden when it has no readings, so a router without DPAA hardware shows only the generic tabs.

```mermaid
flowchart LR
    subgraph probe["vyview-probe (root, read-only)"]
        Y["ynl --family fdo<br/>get-info, get-muram,<br/>get-port-stats, dump-flows, dump-sas"]
        M["/sys/module/fdo/parameters"]
        D["debugfs: fman_pcd/0/fe_port,<br/>CAAM ctl counters, dpaa_wgfp/stats"]
        E["ethtool -S / -k,<br/>/sys/class/net/*/fqids, bpids"]
        P["/proc/interrupts, /proc/net/softnet_stat,<br/>/proc/crypto"]
    end
    Y & M & D & E & P --> O["GET /v1/offload"]
    O --> L["live provider<br/>(stale-while-revalidate, 10 s)"]
    C["conntrack snapshot"] --> L
    F["VyOS config: flowtables"] --> L
    L --> PG["/offload tabs"]
```

---

## Tabs

| Tab | Shows | Source |
| --- | --- | --- |
| Summary | Hardware share of packets and bytes on FDO ports (a rate over the last sample interval when two samples exist, otherwise cumulative since module load), one hardware-vs-CPU split bar for packets, engine revocation state, FDO flows against `max_flows`, flows installed in silicon vs. pending, total fallbacks, MURAM use, and the share of conntrack connections offloaded | FDO `get-port-stats`, `get-info`, `dump-flows`, `get-muram`; conntrack |
| Engine | Driver and microcode versions, answering genetlink family and version, decoded capability bits, policy epoch, revocation state with its meaning, unresolved flows, and every readable `fdo` module parameter with an explanation | FDO `get-info`; `/sys/module/fdo/parameters` |
| Ports | Per interface: hardware share of packets and bytes since load, hardware and CPU bit rates, and whether the FMan RX port is armed for offload | FDO `get-port-stats`; `fman_pcd/0/fe_port` |
| Top flows | The 20 largest FDO flows by bytes: path, NAT, bytes, packets, age and idle time, FMan port, installed or pending | FDO `dump-flows` (every 15 s) |
| Flow mix | Flow counts and shares by state, address family, NAT, protocol and FMan port | FDO `dump-flows` |
| Fallbacks | Flows FDO kept in software, by reason, since load and per second | FDO `get-info` fallback counters |
| MURAM | FMan MURAM used, free, flow-table bytes and per armed port pool and management bytes, with meters | FDO `get-muram`; `fe_port` |
| Punt & classes | Punt policer green/yellow/red counters per port, and FMan KeyGen UDP/ESP/L2 class IDs with scheme and profile counters | `punt_rate_stats`, `g4_stats` module parameters |
| QMan & BMan | Per `dpaa_eth` port: seeded buffer count, congestion state and time, QMan enqueue rejects by cause, RX frame errors, drops, interrupt rate, frame-queue IDs and buffer pool ID | `ethtool -S`; `/sys/class/net/<if>/fqids`, `bpids` |
| Portals & IRQs | QMan and BMan portal, FMan, error and CAAM job-ring interrupts with per-CPU counts and rates | `/proc/interrupts` |
| Softnet | Per-CPU packets processed by the kernel, rate, backlog drops, time squeezes, RPS and flow-limit counts | `/proc/net/softnet_stat` |
| Crypto | Registered generic software, x86 AES-NI/VAES and Arm CPU instruction drivers, and dedicated AMD CCP, Intel QAT and NXP CAAM drivers. Where measured: CAAM controller request and byte counters, hardware ESP SAs, and WireGuard fast-path counters. | `/proc/crypto`; CAAM debugfs `ctl/*`; FDO `dump-sas`; `dpaa_wgfp/stats` |
| NIC offloads | Per physical interface: driver and the enabled, disabled and fixed offload features | `ethtool -k` |
| Kernel offload | Conntrack connections in hardware, flowtable fast path and slow path with one split bar, configured flowtables, and conntrack table occupancy | conntrack snapshot; VyOS configuration; `/proc/sys/net/netfilter` |

---

## Collection rules

- `vyview-probe` runs only allowlisted, read-only commands: `ynl` with the `fdo` family (falling back to the legacy `ask` family) and only the `get-info`, `get-muram`, `get-port-stats`, `dump-flows` and `dump-sas` operations; `ethtool -S` and `ethtool -k` on validated interface names. Every other `ynl` operation is refused.
- Collection is serialized, so at most one Python `ynl` child runs at a time under the probe's `MemoryMax`. Snapshots are cached for 2 s, about the rate at which FDO refreshes its silicon counters; flow and SA dumps run at most every 15 s. A truncated flow dump is reported as such instead of being listed partially.
- `fault_*` and write-only module parameters are never read. CAAM key-blob files (`kek`, `tkek`, `tdsk`) are never opened, and FDO does not export SA key material.
- The Crypto tab can show recognized `/proc/crypto` driver families without the probe. Registration does not prove a workload used that driver, measure throughput, or describe user-space implementations. CPU instructions accelerate work on the CPU; they are not device offload. An absent driver does not prove absent hardware.
- The live provider serves the last snapshot immediately and refreshes it in the background, so navigation never waits for the probe; only the first `/offload` request does.

---

## Additional Vitals Backlog

These additions refine the page above. Each one appears only after its source has been verified on a router kernel; a driver or debugfs directory is not evidence that a counter exists. They change no existing tab contract, and absent sources stay hidden rather than showing zero.

### Mainline sources

| Addition | Tab | Source | Display rule |
| --- | --- | --- | --- |
| MAC statistics: frames, bytes, FCS errors, undersize, oversize, jabber, fragments and the frame-size histogram | Ports | `ethtool` standard statistics groups on the FMan MAC | Separate wire-level MAC counters from FDO hardware-forwarded counters; never add them into the offload share |
| Pause frames sent and received | Ports | `ethtool` pause statistics | Show only when the driver reports pause counters; describe them as link-partner backpressure, not packet loss |
| Rates for fallback reasons and WireGuard fast-path failures | Fallbacks, Crypto | Successive FDO `get-info` and `dpaa_wgfp/stats` samples | Show per-second rates between valid samples next to totals since load; hide the rate after a counter reset or a missing sample |
| Change markers | Summary, Fallbacks | FDO policy epoch and revocation state; error-counter increments | Draw a labelled vertical marker when a measured value changes; never infer a cause |
| MURAM peak and composition | MURAM | FDO `get-muram` | Show the peak measured during the selected range. "Other" is total − free − flow table and must be labelled **computed** |

### NXP SDK sources only

Show these only on kernels that expose the corresponding files. The current qbman driver exposes none of them.

| Addition | Tab | Source | Display rule |
| --- | --- | --- | --- |
| QMan free frame-descriptor records (PFDR) and BMan free buffer-pointer records (FBPR) | QMan & BMan | SDK QMan/BMan sysfs | Show a gauge against the reported capacity only |
| Hardware free-buffer count and depletion state per BMan pool | QMan & BMan | SDK BMan pool-state query | This is the only valid source for BMan occupancy or a "running out of buffers" status; driver `bpool` seeded counts are not a substitute |
| FMan port drops by cause and FMan internal load: tasks, open DMAs, FIFO use and FIFO stalls | Ports | SDK FMan port sysfs | Label each drop by the cause the hardware reports |
| Work-queue and channel depths; CEETM queue occupancy | QMan & BMan | SDK QMan debugfs queries | Show as a heatmap only when queue identities are stable |
| Parser, KeyGen and policer counters beyond the FDO module parameters | Punt & classes | SDK FMan debugfs or sysfs | Show only the counters the driver names |
| QMan and BMan single-bit ECC error counts and error status | QMan & BMan | SDK QMan/BMan sysfs | Show increments as hardware-health warnings with their source |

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
- FDO flows are unidirectional and are not conntrack entries; the conntrack share on the Summary and Kernel offload tabs is a separate measure and is labelled as connections.
- First-seen and last-seen times use `CLOCK_MONOTONIC` and are shown as ages.
