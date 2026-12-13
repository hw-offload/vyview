# WAN

> **Navigation lens:** `WAN` · **Primary Questions:** *"Is it me or the ISP?"*, *"How much have I used?"*, and *"Am I getting the speed I pay for?"* · **Route:** `/internet` (preview); `/internet/{subview}` is a target.

The live preview opens on **Vitals**: WAN and public addresses, upstream DNS resolvers, NTP sources and clock offset, and the medians of the latest bandwidth run; **Bandwidth** lists each speed-test provider. It also shows the scheduled connectivity chain, probe targets and history, and the kernel default-route interface's measured RX/TX when available. `/diagnostics` remains a direct route to the checks. Billing totals, outage history, and public-address history below are targets, not measurements supplied by this preview.

---

## Layout & Key Views

The section groups everything that describes the path to the internet. It answers the ISP-versus-local question first, then usage and history. The [target navigation catalogue](../information-architecture.md#target-navigation-catalogue) names its subviews `status`, `quality`, `usage`, `outages`, `address`, `speedtest`, and `exposure`; these names do not introduce routes by themselves. Sub-views:

- **Vitals (default tab):** Eight key cards, then two tables. The page renders placeholders (`—`, *Loading…*) and fetches `/fragments/wan/vitals` after it opens; SSE re-renders never replace the loaded fragment. While a bandwidth test is measuring, the fragment carries `data-async-refresh="15"` and the open page fetches it again every `15 s` until the run ends; unchanged responses are not re-announced, and a failed refresh keeps the last good content and retries.
  - **WAN IPv4 / WAN IPv6:** the first IPv4 address and first non-tentative global IPv6 address on the interface that holds the IPv4 or IPv6 default route, with gateway and DHCP metadata. A WAN IPv4 in `100.64.0.0/10` is flagged *CGNAT address*; RFC 1918 space is flagged *behind upstream NAT*. Without a default route for a family the card reads `—` with *No IPv4 default route* or *No IPv6 default route*.
  - **Public IPv4 / Public IPv6:** the address that an external echo service sees over a forced address family, with the answering service and whether it matches the WAN address. Services are tried in order: ipify (`api.ipify.org`, `api6.ipify.org`), ident.me (`4.ident.me`, `6.ident.me`), SeeIP (`ipv4.seeip.org`, `ipv6.seeip.org`); 3 s per service, no redirects or proxies. With no route for a family the card reads *No IPv4 connectivity* or *No IPv6 connectivity*.
  - **DNS:** latency of the fastest answering upstream (catch-all forwarder, then system resolver, then the router's recursor), the resolver mode, protocols, and how many upstreams answered. The **DNS resolvers** table lists every resolver with role, server, zone, protocol (`DNS`, `DoT`, or a local proxy port), latency, and state. DoT latency is the TCP connect time to port 853, labelled as such; DoH and DoQ cannot be detected from the recursor configuration and show as a local proxy when one is in front.
  - **Clock offset:** chrony's system offset (*slow*/*fast*), stratum, reference, and frequency error. Under `100 ms` is healthy, under `1 s` is a warning, more or *Not synchronised* is critical. The **Time sources** table lists every chrony source with mode, stratum, poll, reach (`n/8`), last sample, offset, error, and selection state.
  - **Download / Upload:** medians across providers of the latest scheduled bandwidth run, its time, and provider count. With `-speedtest=false` the cards read *Speed tests are turned off*. Before the first run, while no provider endpoint accepts a connection, they read *Waiting for an internet connection*. Per-provider results are on **Bandwidth**.
- **Bandwidth (`?tab=bandwidth`):** One row per configured speed-test provider, always all six by default, in run order. The page render reads tester state and stored history only and never starts a run or touches the network; SSE re-renders keep it current. A status line above the table gives the time of the latest run and the next one, which provider is measuring, or why there is no result (*Speed tests are turned off*, *First run in progress*, *waiting for an internet connection*). Each row shows:
  - **Provider and result:** *Complete*, *Partial* with the stop reason (still counted), *Failed* with the error, *Measuring*, or *Pending* before the provider's first result, each with a status icon and word, and the bytes transferred in the latest run.
  - **Download, Upload, Ping, Jitter:** the provider's latest run. A value the provider did not report reads `—`; `fast` and `mlab` report no jitter, and `fast` measures download only.
  - **History:** a mirrored sparkline of up to the newest `96` runs in which the provider produced a result, upload above the centerline (`UL`, dashed) and download below it (`DL`, solid), with the largest value of each. It sits on the same scale per row, not across providers. A provider with no stored result reads *No history yet*. A failed run is skipped, so an outage shows as a gap in the timeline, not as zero.
- **Reachability & Quality:** IPv4 and IPv6 per-target results for the **ISP first hop**, **anycast A**, and **anycast B**, with loss, RTT, jitter, and the loaded-latency delta when utilization is above `70 %`. The attribution line states *local*, *ISP*, or *upstream* and the evidence behind it. Starting thresholds: latency `200 ms` warn / `500 ms` down; loss `10 %` warn / `20 %` down. The step-by-step chain from [Diagnostics](15-diagnostics.md) is embedded here.
- **Throughput & Usage:** Live RX/TX as `%` of the configured plan, then `24 h`, `30 d`, and billing-cycle totals. Windows `10m` / `1h` / `24h`; `30d` is a drill-down.
- **Outage History:** `24 h` outage strip, `30 d` outage list with start, end, duration, and attributed scope, exportable as CSV for ISP disputes. Outage intervals are persisted probe state transitions.
- **Public IP:** Current IPv4 and IPv6 external addresses and the **CGNAT** flag are on Vitals. Target: last-changed timestamp, change history, ISP and ASN, reverse DNS, and a persisted public-IP change log.
- **Speed Tests:** On by default: hourly runs of six built-in providers in turn (`ookla`, `fast`, `fastly`, `cloudflare`, `mlab`, `waveform`) once an internet connection is detected, results **router-originated** with per-provider down/up, latency, and bytes, plus the medians on Vitals. On-box results read low when the router CPU is the bottleneck. No on-demand test button. Installation, data volume, and privacy notes: [Install guide](../../install.md#12-bandwidth-tests).
- **Link:** DHCPv4 and DHCPv6-PD lease remaining versus total, PPPoE uptime and last reconnect, or WAN tunnel state.
- **Exposure:** Scheduled scan differences and RBL results, reusing the evidence and limits in [Firewall & NAT](06-firewall-nat.md). External exposure needs an outside vantage point; opening the view never starts a scan or lookup.

---

## Data Sources & Cadence

- **Reachability:** Own ICMP/UDP probes; target `1 s` per target, subject to `A72` profiling (the current Diagnostics limit is `10 s`).
- **Throughput:** `RTM_GETLINK` `IFLA_STATS64`, `1 s`; totals from the ring tiers.
- **WAN addresses:** Netlink addresses and the IPv4 and IPv6 default routes from the `1 s` interface sample.
- **Public IP, DNS, NTP:** collected when the Vitals tab opens, at most once a minute (concurrent viewers share one collection, `12 s` budget). Public IP: one HTTPS GET per family. DNS: `/etc/resolv.conf`, and when the PowerDNS recursor runs, `/run/pdns-recursor/recursor.conf` and its forward-zones file; one `vyos.io A` query per resolver (an `SOA` query for zone forwarders, a TCP connect for DoT). NTP: `chronyc -n -c tracking` and `chronyc -n -c sources`.
- **Speed test:** in-process Go providers in `internal/speedtest`, on unless `-speedtest=false`, one provider at a time, first run `5 min` after start or on the first Vitals visit, whichever is earlier, then every `-speedtest-interval` (default `1 h`). A due run first needs a TCP connection to one of the selected providers' endpoints on port `443` (`5 s` per endpoint, `15 s` in total); without one it waits and checks again every minute. Results come from each provider's final instrumentation snapshot; the history is the provider medians plus each provider's download and upload.
- **Link:** `RTM_GETADDR` lease metadata, the Kea or DHCP client state, PPPoE interface state; event-driven plus `5 s`.
- **Persisted stores:** bandwidth medians (`wan:speedtest:down_bps`, `up_bps`, `latency_ms`) and each provider's rates (`wan:speedtest:<provider>:down_bps`, `wan:speedtest:<provider>:up_bps`, 12 series for six providers; latency and jitter are not kept per provider); targets: outage intervals and public-IP changes, within the `vyview.ring` retention budget.
- All sources follow the [Collector Source Map](../../architecture/collector-source-map.md); nothing shells out to VyOS wrappers.

---

## UX & Consistency Constraints

- Probe targets, schedules, plan speed, and thresholds are configured outside the GUI and shown read-only in [Settings › Checks](17-settings.md).
- Every figure reconciles with the Overview Internet tile (**One Truth**).
- Bandwidth tests are scheduled. Page load never adds a run; it only starts the first scheduled run early when the Vitals tab opens before it and vyview is not waiting for an internet connection. The small Vitals lookups (one HTTPS request per family, one DNS query per resolver) run when the Vitals tab opens, at most once a minute; unrun checks read *Not checked*.
- A single failed target never produces a `Down` verdict; attribution requires disagreement or agreement across targets.
- Evidence and caveats: [Operate IA Research](../../reviews/operate-ia-research.md).
