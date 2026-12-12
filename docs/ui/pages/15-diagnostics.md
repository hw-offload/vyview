# Diagnostics

> **Primary Questions:** *"Why is my internet not working?"* and *"Is the path to the internet healthy over time?"* · **Route:** `/diagnostics`

> **Navigation:** The step-by-step chain is a `WAN` lens view, alongside [WAN](20-internet.md). Multi-target reachability (ISP first hop plus at least two anycast targets per family) feeds both this chain and the Overview verdict, so the chain can say whether the first failing step is local, ISP, or upstream.

---

## Layout & Key Views

Built around scheduled, fixed-target cached probes (keeping the web GUI strictly read-only; ad-hoc on-demand `ping`/`traceroute` run via the opt-in **MCP** interface):

- **Step-by-Step WAN Connectivity Chain (Top):** Diagnostic chain using canonical healthy/warning/critical tokens with distinct Carbon status symbols and text, highlighting the **first failing step** without relying on red/green discrimination:
  ```text
  Link Up → DHCP / IP Lease → Default Route → Gateway Reachable (RTT/Loss) → DNS Resolving → External Internet Probe
  ```
  Paired directly with recent WAN events and the latest configuration commit so outages correlate with changes immediately.
- **Explicit Probe Context & Historical Trends:** Every probe card states **exactly what it tests** (target IP/host, DNS query name and resolver), the **threshold** it is judged against, **consistent units** (`ms`, `%`, `Mb/s`), **full dated timestamps with timezone**, and **historical trend charts** (latency, jitter, and packet loss over time — never isolated single-point numbers).
- **Path Diffs (`mtr`) & Speed Tests:** Displays `30 d` traceroute hop changes. Scheduled speed-test results live on [WAN → Vitals](20-internet.md) (off by default, hourly when enabled, `90 d` of medians).

---

## Data Sources & Cadence

- **ICMP / UDP RTT & loss (`10 s`; target `1 s` for the Overview reachability probes, pending `A72` measurement):** Unprivileged Go ICMP datagram sockets (`ping_group_range`), hard rate-limited (`≤ 1 probe/target per 10 s`, max `8` configured targets).
- **DNS resolution (`60 s`):** Fixed configured test query against local/upstream resolvers.
- **Traceroute (`15 min`):** Allowlisted `mtr --json` against fixed configured targets only (never user-supplied inputs).

### Scheduled WAN speed measurements

Implemented on [WAN → Vitals](20-internet.md); setup is in the [Install guide](../../install.md#12-optional-bandwidth-tests). vyview runs the `netspeed` executable from [mihakralj/ookla-cli](https://github.com/mihakralj/ookla-cli) through an allowlisted exec instead of linking its workers. The providers sit under Go's `internal/` boundary, and a child process returns its transfer buffers to the system when it exits instead of growing vyview's heap. Provider protocols and statistics stay upstream.

| Decision | Requirement |
| --- | --- |
| Providers | `ookla`, `fast`, `fastly`, `cloudflare`, `mlab`, and `waveform` by default, selectable with `-speedtest-providers`. Each result names its provider; vyview never substitutes one provider for another. |
| Execution | Off unless `-netspeed` names the binary by absolute path. The first run starts `5 min` after vyview starts, or as soon as WAN › Vitals is opened if that comes first, then every `-speedtest-interval` (default `1 h`) from the start of the first run, independently of the reachability loop. One provider and one run at a time. Byte and duration caps are passed where netspeed offers them, and each provider has a `3 min` timeout that ends it with `SIGTERM`. Apart from moving that first run earlier, opening a page only reads cached results. vyview never passes `--share`, but M-Lab publishes every NDT7 measurement with the client IP; leave `mlab` out where results must not be published. |
| Results | Per provider: download and upload in bits per second, latency in `ms`, bytes transferred, and `complete`, `partial` with netspeed's stop reason (still counted), or failed with the error. Provider medians are the only history: `wan:speedtest:down_bps`, `up_bps`, and `latency_ms`, `90 d` in RAM and in the `vyview.ring` rollups. A run with no usable download reads *No provider measured it*, not `0 Mb/s`; a valid upload is kept. |
| Acceptance | Tests use a fake executor and recorded instrumentation, never public bandwidth tests, and cover partial results, missing directions, timeouts, and cancellation. netspeed runs in the dashboard's cgroup with `GOMEMLIMIT=64MiB` and `oom_score_adj` `1000`; the unit sets `OOMPolicy=continue`, so an out-of-memory kill fails only that provider. Peak memory measured per provider: `13–20 MB`, except `waveform` (about `250 MB` without the limit). With the limit, the unit peaked at `148 MB` during a full run on a 1 Gb/s link; the installer sizes `MemoryMax` for it. |

---

## UX & Consistency Constraints

- Never accept arbitrary user-typed hostnames or flags in the web GUI.
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (pp. 23–24).
