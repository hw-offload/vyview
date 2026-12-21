# Logs & Events

> **Primary Question:** *"What errors or state changes happened recently, and which router object was affected?"* · **Routes:** `/logs`, `/logs?tab=events`

---

## Layout & Key Views

**Logs** opens the journal directly, without a separate Journal tab. Timeline remains a separate view.

- **Source cards:** One card per journal source (`SYSLOG_IDENTIFIER`) that wrote entries in the selected window. Each card shows a separate nonzero count for every level the **Maximum priority** threshold includes, from `emerg`, `alert`, `crit`, `err`, `warning`, `notice`, `info` to `debug`, over the whole window. Sources with no entries at those levels drop out. Counts of 1 000 or more are compact on one line (`9.4k`, `294k`, `1.3M`); hovering shows the exact value, for example `294 266 info entries`. Cards are ordered by the most urgent counts, then total count and name.
- **Window switch:** `1 min`, `10 min`, `1 h` (default), `24 h` and `7 d` sit above the cards as the `window` query parameter. There is no volume chart.
- **Multi-source filter:** Selecting a card adds its source to the `sources` query parameter (comma-separated, at most 16) and limits the journal table to those sources. Selecting it again removes it. Selected cards are marked by `aria-current` and a visible **Filtering** tag, not by colour alone. **Clear filter** returns to all sources. A selected source with no entries in the window keeps its card.
- **Kernel firewall card:** VyOS firewall rules with `log` write one kernel line per packet, prefixed `[<family>-<hook>-<chain>-<rule>-<action initial>]` (for example `[ipv4-NAM-INT-LOC-99-D]`), and can be most of the kernel source. They get their own `kernel-firewall` card; the `kernel` card counts only the remaining kernel messages. The split costs one extra kernel-only scan per band the kernel wrote to, inside the same count budget; it classifies the message prefix in vyview rather than with `--grep`. If that scan cannot finish, the cards show one whole `kernel` source. Selecting `kernel-firewall` narrows the journal with an anchored `journalctl --grep` on the prefix; selecting `kernel` alone applies the inverse grep; both together read the whole kernel source. `kernel-firewall` combines with other sources only while `kernel` is also selected, because the grep applies to the whole query; selecting a non-kernel source drops it, and the server rejects other combinations. A page whose `--grep` matches nothing is an empty page, not an error.
- **Journal picker:** A **Journal** menu before the window switch reads either the running image (default) or the persistent journal of an inactive VyOS image under `/usr/lib/live/mount/persistence/boot/<image>/rw/var/log/journal/`, newest first. The running image is taken from `vyos-union=` in `/proc/cmdline`. `image=<name>` reads that directory with `journalctl -D`, and the window is anchored at the last entry that image wrote, not at now; the scope line names the image and that end time. Counts and pages are cached per image, and an inactive image's counts for 24 h. Unknown or unsafe image names return 404.
- **Not added as sources:** rsyslog's `/var/log/messages` and `auth.log` are plain-text copies of the journal written through `imjournal`, without severity, and VyOS configures no remote targets by default. The kernel ring buffer (`dmesg`) is small, wraps within minutes under firewall logging, and every line is already in the journal with its `0`–`7` priority. Both would only duplicate counts. Older images' `/var/log` journals are read through the journal picker instead.
- **Priority and paging:** **Maximum priority** is a segmented control beside the window switch, from `emerg` (`0`, most urgent only) through `debug` (`7`, all entries, default). Choosing a level includes it and every more urgent level to its left, which stay highlighted; the chosen level carries the accent underline. Each level is a link that swaps the journal view in place. `?priority=err` remains a valid palette link. Previous and Next move through up to 100 newest-first entries per page. Changing the window, source or priority returns to the newest page; free-text search and sort apply to the current page.
- **Filter updates:** With JavaScript, the existing controls and rows stay visible until the new view is ready. Filters and page positions are shareable and browser history works. Without JavaScript, links and GET forms still work.
- **Clear Columns & Full Timestamps:** Show the exact priority on journal rows and use full date, time and time zone on live records.
- **No Magic Numbers + Actionable Deep Links:** Replace vague messages like `"Handshake older than threshold"` or `"91% allocated"` with exact context (`"Handshake 18 m old (warn > 3 m)"`, `"LAN DHCP pool 91% used (182/200, 18 free)"`), link every event straight to its target object (`DHCP pool → Services`, `peer → VPN`), and include a brief `"what to do next"` hint.

---

## Data Sources & Cadence

- **Journal table:** `journalctl -o json -n 101 --since -<window>` reads at most 100 displayed entries plus one lookahead. It applies the priority and source matches before paging, and uses `--after-cursor` (with `--reverse` for older entries) to continue from a page boundary. An opened entry (`sel=j-<cursor>`) that newer lines pushed off the newest page is shown by reading back from it with `--cursor` (itself included), not answered with `404`. Page results are cached for 5 s.
- **Source counts:** One streaming `journalctl -o cat --since -<window> -p <N>..<N> --output-fields=SYSLOG_IDENTIFIER` scan for each of the eight exact priorities; `-p N` alone would include every more urgent level. Entries without `SYSLOG_IDENTIFIER` are not counted. At most 128 distinct sources are tracked; the rest, and identifiers that are not safe journalctl matches, fold into an unselectable `(other sources)` card.
- **Count cost and caching:** Counts are cached per image and window (1 min: 5 s, 10 min: 10 s, 1 h: 15 s, 24 h: 60 s, 7 d: 5 min), and only one scan runs at a time. The page never waits for a scan: on a cold or expired window it renders the journal at once, starts one background scan and shows `Counting entries in the last <window>…` (or the previous counts while refreshing), then the page refetches and swaps in only the source cards when the counts are cached. A failed scan is retried after 10 s. If the scan reaches its shared 20 s budget, the page labels the counts read so far as lower bounds.
- **Planned live tail:** Single long-lived allowlisted `/usr/bin/journalctl -o json -f` child process (event-driven, keeps `CGO_ENABLED=0`).
- **Curated events (`30 d`):** Stored in `vyview.ring` Region 6 (commits, reboots, link flaps, VRRP/MRP failovers, BGP/OSPF/BFD transitions, DHCP/WG/systemd alerts).

---

## UX & Consistency Constraints

- Live log appends never animate or steal scroll focus when paused or scrolled up.
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (pp. 22–23).
