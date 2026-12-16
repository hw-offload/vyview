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
- **Path Diffs (`mtr`) & Speed Tests:** Displays `30 d` traceroute hop changes. Scheduled speed-test results live on [WAN](20-internet.md) (on by default, hourly once an internet connection is detected, `90 d` of medians).

---

## Data Sources & Cadence

- **ICMP / UDP RTT & loss (`10 s`; target `1 s` for the Overview reachability probes, pending `A72` measurement):** Unprivileged Go ICMP datagram sockets when `ping_group_range` admits vyview, otherwise raw ICMP echoes sent by `vyview-probe` (`CAP_NET_RAW`, default gateways and `1.1.1.1` only); hard rate-limited (`≤ 1 probe/target per 10 s`, max `8` configured targets).
- **DNS resolution (`60 s`):** Fixed configured test query against local/upstream resolvers.
- **Traceroute (`15 min`):** Allowlisted `mtr --json` against fixed configured targets only (never user-supplied inputs).

### Scheduled WAN speed measurements

Implemented on [WAN](20-internet.md); setup is in the [Install guide](../../install.md#12-bandwidth-tests). The six providers are Go packages under `internal/speedtest`, adapted from the `netspeed` CLI in mihakralj/ookla-cli, and run inside the vyview process: no helper binary is installed or executed. Each package exposes a `Measure` function that reports to an instrumentation sink; the registry in `internal/speedtest/speedtest.go` fixes each provider's caps and timeout, and `internal/wan` schedules them. Only the measurement code is included: no CLI output formats, flags, or result sharing.

| Decision | Requirement |
| --- | --- |
| Providers | `ookla`, `fast`, `fastly`, `apple`, `mlab`, and `cloudflare` by default, in that initial-sweep and table order; explicit provider lists keep their configured order. `waveform` only runs when named in `-speedtest-providers`. `mlab` runs at most every `6 h` plus a random `0` to `3 h` after its last attempt or its newest stored result, per M-Lab's limit of four automated tests a day. Each result names its provider; vyview never substitutes one provider for another. |
| Execution | On by default; `-speedtest=false` or `-speedtest-interval 0` turns it off, and `-netspeed <path>` is deprecated and ignored. Each due run waits for an internet connection: vyview opens a TCP connection to port `443` of the selected providers' endpoints in order (`5 s` each, `15 s` in total), closes it at the first success, and otherwise checks again every minute, showing *Waiting for an internet connection* with the reason; the schedule continues from the delayed run. Empty bandwidth history starts an immediate initial sweep: attempt each provider once, with `2 min` from completion to the next start, including after failed attempts. Normal rotation resumes one `-speedtest-interval` (default `1 h`) after the final attempt completes. With retained bandwidth the first run starts `5 min` after vyview starts, or as soon as the WAN page is opened if that comes first and vyview is not waiting for a connection. Regular runs follow the interval from the start of the previous run, independently of the reachability loop. Provider minimum intervals apply throughout. One provider and one run at a time. Each provider runs with built-in byte and duration caps and a `3 min` timeout that cancels its context; a panic on the provider's calling goroutine becomes that provider's error. Apart from moving that first run earlier, opening a page only reads cached results and cannot bypass a cooldown. vyview never uploads results to Fastly or Waveform, but M-Lab publishes every NDT7 measurement with the client IP; leave `mlab` out where results must not be published. |
| Results | Per provider: download and upload in bits per second, latency and jitter in `ms`, bytes transferred, and `complete`, `partial` with the provider's stop reason (still counted), or failed with the error. Each result is published when its provider finishes, not at the end of the run. `cloudflare` ends `partial` with `rate_limited` at once when an HTTP `429` asks it to wait past the end of its run. `waveform` counts a transfer answered outside `2xx` as failed, not as throughput, and that stream stops; a phase whose streams all stop that way ends with `rate_limited` (`429`) or `http_status`. History is the provider medians (`wan:speedtest:down_bps`, `up_bps`, and `latency_ms`) and each provider's download, upload, latency, and jitter (`wan:speedtest:<provider>:down_bps`, `:up_bps`, `:latency_ms`, and `:jitter_ms`), `90 d` in RAM and in the `vyview.ring` rollups. vyview restores that history into RAM at startup, so the last results show until the next run completes. Jitter is reported by `ookla`, `cloudflare`, `fastly`, and `waveform`; it is `0` when a provider reports none. A run with no usable download reads *No provider measured it*, not `0 Mb/s`; a valid upload is kept. |
| Acceptance | Scheduler tests use fake providers and recorded instrumentation, and provider tests use loopback servers, never public bandwidth tests; together they cover partial results, missing directions, timeouts, cancellation, provider panics, and waiting for an internet connection. While speed tests are on, vyview sets a `96 MiB` Go soft memory limit unless `GOMEMLIMIT` is set, and the installer sets `MemoryMax=256M` on the unit. Six-provider runs peaked at about `110 MiB` of cgroup `memory.peak` on an arm64 router (`1 Gb/s` link) and at `169` to `180 MiB` on an amd64 router (about `5 Gb/s` link), with no OOM event. |

---

## UX & Consistency Constraints

- Never accept arbitrary user-typed hostnames or flags in the web GUI.
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (pp. 23–24).
