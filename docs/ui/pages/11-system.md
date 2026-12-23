# System

> **Primary Question:** *"Is the router hardware — CPU, memory, thermals, flash endurance, boot images, and vyview itself — healthy?"* · **Route:** `/system`

## System Overview Contract

`/system` is the root page for router component health. Clicking **System** opens the overview directly; **Resources** stays retired. The overview answers whether the router is failing or saturating, gives the operator enough evidence to identify the likely component, then links to that component's page. Present confirmed errors first, saturation second, and utilization third. Explain the source and consequence of a warning; do not turn an unexplained score into a health verdict.

Show router identity, platform, uptime and measurement freshness only when known. Give each available component one linked summary using the compact WAN KPI sizing and spacing, with proportional IBM Plex Sans and tabular numerals. Keep process tables, per-core charts, and mount and hardware breakdowns on their owning pages.

The System console is designed first for VyOS operators who already understand the CLI. Keep the root an evidence-led scan surface: whole-card component links, verbatim numeric readings and visible status labels, with shared-range CPU and memory histories when available. Parent and sibling links in the sidebar and the mobile **View:** disclosure preserve the selected time range. Place actionable warnings first, then group other readings by diagnostic task instead of presenting one generic table. Storage plots just one named device at a time; the other devices remain in its evidence tables. Keep Offload's protocol and hardware drill-downs on the Offload page. The OS page should show verified running-system facts rather than invent a boot, service or configuration timeline.

### System Root Scope and CLI Evidence

The root is the quick health surface, not a mirror of `show system` or the `set system` configuration tree:

- **CPU:** Show the raw Linux **Load average** at **1 / 5 / 15 minutes** to two decimal places. The state uses the one-minute load divided by the logical CPU count: **Idle** (`<0.50`, ample headroom), **Warm** (`0.50–<0.80`, rising demand), **Hot** (`0.80–<1.00`, near nominal capacity), or **Full-tilt** (`≥1.00`, at or above nominal capacity). Linux load includes runnable tasks and tasks in uninterruptible sleep, so this is a demand cue, not proof of CPU saturation. Without a known CPU count, show the measured numbers without a band; without load data, show measured CPU activity if available.
- **Storage:** Show each mounted block filesystem once as `disk:partition` (or just the disk for an unpartitioned device), with whole-percent fullness and a secondary line for used/total capacity and free/total inodes from `statfs`. Use decimal `k` and `M` for thousands and millions of inodes, omit unavailable inode counts, and keep exact counts on the Storage detail page. Skip overlays, squashfs boot images, duplicate bind mounts, and unmounted partitions; do not infer capacity.
- **OS:** Show the full running VyOS version, kernel version, and uptime in compact body text. Keep Debian metadata and package inventory on the OS detail page.
- **Thermals:** Show **Temp average** at **1 / 5 / 15 minutes**, using the highest reported sensor temperature in each sample and averaging available samples within each window. Allow partial windows during startup and hide the averages if sensors stop reporting. Use the signed-in user's `temperatureUnit` in `settings.json` (`c` or `f`), with Celsius as the default. Device-limit alerts still reflect current sensor readings, not the averages.
- **Memory** and **Offload** keep their existing summaries. Detailed inventories stay on their owner page; configuration stays in Configuration. Do not add cards for DNS servers, domain, timezone, login accounts, console, sysctl, proxy, logging, task-scheduler, or other `set system` completions.

Map `show system` evidence to its owning page: `cpu` → CPU; `memory` → Memory; `storage` and `image` → Storage and OS; `uptime` → System summary and OS; `acceleration` → Offload; `kernel-messages` → Logs & Events; `commit` → Configuration history; and `routing-daemons` → Routing. `kdump` belongs in OS only when the kernel exports readable crash-kernel state. `processes` belongs on CPU/Memory detail when process-level collection is available, not as a root table. Active connections belong with connection/conntrack views. `activation` and `login` inventories are not root vitals and need their own verified detail sources before display. `updates` must not be inferred from apt caches. The OS package table reports exact installed versions from dpkg only; it does not claim update availability or compare against possibly stale apt metadata.

`set system` completions describe configuration, not live health. Keep them in the saved Configuration tree and do not promote them to System root vitals. A runtime view may link to its configured counterpart, but must not imply that configuration presence proves service health. HA/VRRP is a redundancy concern, not a System hardware component; keep it in the Redundancy view when a trustworthy runtime source exists.

## Component Pages

These are child pages, not tabs on `/system`. Show available children beneath System in this order on desktop and mobile. The same destinations are linked from the overview. Each child has its own URL and page title, with no horizontal breadcrumbs or sibling tab strip. Render only sections backed by valid data; omit unsupported children, not measured zeros.

| Child page | Operator question | Detail owned by this page |
| --- | --- | --- |
| **CPU** (`/system/cpu`) | Which cores are busy, and what is using them? | Per-core utilization and CPU modes; load relative to core count; CPU pressure; per-CPU IRQ/softirq distribution; top processes by CPU. |
| **Memory** (`/system/memory`) | Is memory tight, and what is consuming it? | `MemAvailable` headroom; anonymous, cache and kernel memory; reclaimable vs. unreclaimable memory and validated slab detail; pressure, swap activity and observed OOM events; top processes by RSS. |
| **Storage** (`/system/storage`) | Do persistent volumes have room, and is the media healthy? | Persistent, volatile and read-only mounts; byte and inode capacity; supported block-I/O and flash health; vyview datastore integrity and host write rate. |
| **OS** (`/system/os`) | Which VyOS/Linux base, kernel and image are actually running? | VyOS release, Debian release/codename/version, architecture, kernel, uptime and the current Boot ID (from `/proc/sys/kernel/random/boot_id`, when available); active and installed images; kernel taint mask, crash-kernel loaded/reserved state, loaded-module count and largest modules; exact installed versions of curated VyOS, kernel, dataplane, base, security, networking, storage and operator-tool packages. Package versions are installed-state evidence, not update comparisons. Link to Services, Configuration or Logs for their owned detail. |
| **Thermals** (`/system/thermals`) | Is the hardware too hot or reporting a fault? | Named temperature sensors with device-provided limits and trends; fan RPM and power rails with operating context; supported power-supply, PCIe and ECC health. Link to Interface Detail for optics and PHY readings. |
| **Offload** (`/system/offload`) | Which traffic reaches the CPU, and why? | One entry point for the [Dataplane / Acceleration summary](10-dataplane.md) and [HW Offload detail](22-hw-offload.md): source-labelled path splits, fallback reasons, port and queue pressure, softnet, pools, MURAM and crypto where supported. Do not duplicate counts between summary and detail or infer an unmeasured split. |

### Route Migration

- `/system?tab=resources` opens the overview. `/system?tab=storage` redirects to `/system/storage` while preserving the range and other view parameters. Old Storage links selecting the OS or kernel record redirect to `/system/os`.
- **System › Offload** uses the detailed offload view when available and falls back to the existing dataplane view. `/dataplane` and `/offload` still serve their legacy views so bookmarks retain their selected tabs. They are no longer separate entries in the System component tree.
- `/conntrack` and `/nat` do not become component pages. Offload can link to Conntrack for individual flows and to NAT for translations where those views are supported.

### MVP Telemetry

The System pages reuse the host snapshot and bounded in-memory history; they do not add router writes, shell calls or privileged hardware access. CPU shows utilization, per-core activity, CPU modes, load, PSI, runnable/blocked task counts, process/thread counts, and reported cpufreq/topology/cache data when the kernel exposes it. Memory shows `MemAvailable` headroom, kernel memory composition, huge pages, zram, memory PSI, and measured swap/fault/OOM counters and rates when their sources exist. Storage shows filesystem/inode capacity, eMMC wear, block-device geometry and partition sizes, and read/write/busy/latency readings derived from `/proc/diskstats`. Thermals shows named sensor readings and device-provided limits, cooling-device states, throttle counters, board power rails, CPU policy and idle-state residency. The idle-state percentages describe relative residency, not watts; CPU frequency is the cpufreq driver's reported value, not a guaranteed instantaneous clock. Offload shows the supported accelerator and kernel views.

Unsupported fields are hidden. The current implementation does not collect top-process rankings, disk SMART/NVMe health, RAPL energy requiring privileged access, RAM module/DMI details, or a fabricated per-process energy score. Memory charts show used percentage and measured PSI `some` average; storage charts show per-device read/write throughput and busy-time samples from diskstats deltas. Storage evidence cards flow down columns without shared rows; keep each card intact and use one column on narrow screens. The full-width **Largest files found** section comes last and wraps long paths and column headings without horizontal scrolling. It lists the largest allocated files found in a bounded scan of `/opt/vyatta/images`, `/var/log`, `/var/lib/containers/storage`, and `/var/lib/vyview`. The scan skips symlinks and nested filesystems, inspects at most 10,000 entries or 750 ms, caches results for five minutes, and labels partial results; it reads metadata only and may not account for space elsewhere. The OS page inventories active and installed image names, but does not identify the next/default boot image without an authoritative source. Failed systemd units and systemd service-state inventory remain follow-on work.

## Research Synthesis and Guardrails

The [Gemini System Vitals Dashboard design](https://share.gemini.google/C7FQCqjd2xHk) is an idea catalogue, not verified VyOS behavior or a replacement for the existing architecture and page contracts. Adopt its error → saturation → utilization triage order, capability-aware summary-to-detail structure, kernel-specific CPU/memory/storage context, and warning about the visibility gaps in accelerated dataplanes. Apply those ideas only when vyview has a trustworthy, directly readable source and a clear user question.

The [Router System Dashboard Design proposal](https://share.gemini.google/a7rOe7Id23ya) reinforces dense comparisons, fixed percentage scales, compact aligned graphics and direct component navigation. Adapt those recommendations to the existing six routes and existing renderers; do not mirror the proposal's alternative route tree. Preserve the distinction between concurrently measured quantities and unrelated inventory values. Do not mix units on one axis, stack overlapping memory categories, infer active offload from a registered driver, or show running/saved drift or commit-confirm state without an authoritative read-only source. Two high-value visualizations are a useful page budget, not a reason to synthesize history or a threshold when the source provides neither.

- Use fixed, meaningful scales for percentages; show units and source context, and use sparklines only when there are real samples. Do not duplicate a measurement in multiple overview cards or imply a hardware/software split when no source measures it.
- Do not transplant generic thresholds from the research. Retain device-provided warning/critical limits where valid; otherwise define and verify metric-specific thresholds, duration, and platform applicability before displaying a health state. A high `MemFree`-based "used" percentage, `0 RPM` without fan context, and an always-full read-only squashfs mount are not, by themselves, faults.
- The routes above define navigation, not a promise of new collectors. Treat the research's polling cadences, cross-platform thermal/CPU/memory bands, and undocumented exporter or daemon dependencies as unverified. The host sampler reads fast `/proc` counters at its configured interval (1 s by default); CPU topology, cpufreq metadata, cache geometry, idle-state data and block-device metadata refresh in the existing 5 s slow snapshot. Keep collection within the existing probe/collector boundaries and validate source semantics, cost, reset behavior, and hardware support before adding a metric.
- This page remains read-only. Do not add a **Confirm** control, commit/revert action, service restart, image switch, shell command, or configuration write. Configuration governance is status/evidence only and appears only when a reliable, read-only source exists; changes stay in VyOS's native workflow.

---

## Component Display Details

- **CPU and Memory:** Use a sequential magnitude fill and separate labelled threshold status for the per-core CPU heatmap. Collect and display the top 10 processes by CPU or RSS only while the corresponding detail page is open. No kill/signal actions.
- **CPU:** Label `scaling_cur_freq` as a driver-reported frequency. CPU PSI is pressure evidence, not a utilization percentage. Process and thread counts are sampled without collecting names or per-process usage.
- **Memory:** `Cached` plus `Buffers` is shown as cache and buffers; `AnonPages` is only a kernel-level proxy for application memory. `Committed_AS` is virtual-memory commitment, not resident RAM. Huge-page reservations are separate from `MemAvailable`. PSI averages have no generic health threshold. Swap, major-fault and reclaim rates are counter deltas; after a counter reset they remain hidden until a fresh baseline exists. OOM events are cumulative since boot.
- **Storage:**
  - Block I/O rates, busy time, and average request time are derived from monotonic `/proc/diskstats` deltas; discard the rate on counter reset. Busy time is not a saturation verdict, especially on parallel SSDs. Totals are explicitly since boot.
  - Device model, geometry, removable/read-only flags, and partition sizes are shown only when exported by sysfs. Do not collect serial numbers, read raw partition tables, or infer mount roles from device names. NVMe SMART data is not collected because it requires a privileged ioctl; use the privileged probe only after a separately reviewed, fixed read-only reader is designed.
  - **eMMC Wear & Health:** Framed unambiguously as **"eMMC wear"** (`%` worn) and **"Remaining life"** with visual bars translating all three `EXT_CSD` registers into plain language:
    - **Wear Type A (MLC/SLC)** and **Wear Type B:** translate hex `0x01`–`0x0B` (e.g., `0x03` → `"20–30% worn (70–80% life remaining)"`), early advisory warning at `> 50%` worn (`≥ 0x06`), high warning at `≥ 0x08`.
    - **Pre-EOL Info (primary alarm):** `0x01` → `"Normal"`, `0x02` → `"Warning (80% of reserved blocks consumed)"` (critical token + symbol + text), `0x03` → `"Urgent (90%+ reserved blocks consumed)"` (critical token + symbol + text).
  - **Datastore Self-Health (`vyview.ring`):** Reports **health of both Superblock A and Superblock B**, **torn-slot count**, **saved vs. expected nominal slots** per tier, configured storage target (`eMMC` vs. USB `--data-path`), and real host write rate from `/proc/self/io` (`MB/day` vs. `< 50 MB/day` budget).
  - **Disk Usage:** Per-partition used/free bars (`/`, `/usr/lib/live/mount/persistence`, `/config`, and custom `--data-path` mounts) with an explicit **"Room for new VyOS image"** indicator (warn `> 85%`).
- **OS › Boot Images:** List **all installed VyOS images** (not just the active one), marking which is currently running, which boots next (`default`), version, and build date. No image-switch or update actions.
- **Thermals:** Sensor warning/critical context comes only from positive, reported limits. Thermal-zone trip points and cooling-device states are kernel-reported control state, not measured fan RPM. Throttle event counts can include power-limit/PROCHOT events; do not call them thermal slowdown unless a duration or other validated evidence supports that interpretation. CPU idle-state residency is not a power measurement. Do not add a separate Energy page until a trustworthy, appropriately permissioned watt source exists.
- **Offload › Crypto:** Show recognized registered kernel driver families even without the probe, separately from measured offload activity. Distinguish generic software, CPU instruction acceleration, and dedicated crypto hardware. See [HW Offload](22-hw-offload.md) for the source contract.

---

## Data Sources & Cadence

- **CPU & softirq:** `200 ms` (`/proc/stat`, `/proc/softirqs`).
- **System fast metrics:** Configured system sampler interval (`1 s` by default): `/proc/meminfo`, `/proc/vmstat`, `/proc/pressure/*`, `/proc/diskstats`, CPU thermal-throttle counters, and thermal cooling-device states.
- **System slow metadata:** `5 s`: CPU topology/frequency/cache and idle-state metadata, process count, block-device geometry, hwmon and thermal-zone limits, fan/power sensors, and eMMC wear.
- **eMMC `EXT_CSD` (`1 h`):** Read directly from unprivileged Linux sysfs (`/sys/block/mmcblk*/device/life_time` and `pre_eol_info`) — **`mmc-utils` is not required**.
- **Processes (`5 s` while open) & units (`30 s`):** Direct `/proc/<pid>` reads (no `ps` fork) and D-Bus `ListUnits`.

---

## UX & Consistency Constraints

- Never offer process kill, systemd restart, reboot, or VyOS image-switch actions in the web GUI.
- Keep uptime in the **System** summary and **OS** detail, not inside individual boot-image rows.
- Omit unavailable sensors, optional rail voltage/current, unsupported storage wear fields, and their charts. A failed reading disappears on the next collection/render and returns only with valid data; zero is still a valid reading. Do not describe a temperature as CPU/PCB without source evidence.
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (pp. 21–22).
