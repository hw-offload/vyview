# Logs & Events

> **Primary Question:** *"What errors or state changes happened recently, and which router object was affected?"* · **Routes:** `/logs`, `/events`

---

## Layout & Key Views

Live `journald` stream and curated 30-day event timeline with **no duplicate Event timeline across tabs**:

- **Source cards:** The journal tab opens with one card per journal source (`SYSLOG_IDENTIFIER`) that wrote entries in the selected window. Each card shows the source name and its **Info** (priority 5–6), **Warnings** (4) and **Other** counts. Other is critical (0–2), error (3) and debug (7) together, with a breakdown line when it is non-zero. A severity symbol and the card's left edge carry its worst severity: critical for any error or critical entry, warning for any warning, info otherwise. Cards are ordered by critical, error, warning and total count, then by name.
- **Window switch:** `1 min`, `10 min`, `1 h` (default), `24 h` and `7 d` sit above the cards as the `window` query parameter. There is no volume chart.
- **Multi-source filter:** Selecting a card adds its source to the `sources` query parameter (comma-separated, at most 16) and limits the journal table to those sources. Selecting it again removes it. Selected cards are marked by `aria-current` and a visible **Filtering** tag, not by colour alone, and **Clear filter** returns to all sources. The window and filter survive search, sort and tab links. A selected source with no entries in the window keeps its card at zero.
- **Structured Filtering:** Free-text search and sort apply within the selected sources. The CLI-scoped `?priority=err` view stays available from the palette.
- **Clear Columns & Full Timestamps:** Separate **Severity** (`Critical`, `Warning`, `Info`) from **State** (`Active`, `Recovered`). Always show **full date + time + timezone** (honoring the user's Settings timezone/24 h preference) so timestamps stay unambiguous across 7 d / 30 d windows.
- **No Magic Numbers + Actionable Deep Links:** Replace vague messages like `"Handshake older than threshold"` or `"91% allocated"` with exact context (`"Handshake 18 m old (warn > 3 m)"`, `"LAN DHCP pool 91% used (182/200, 18 free)"`), link every event straight to its target object (`DHCP pool → Services`, `peer → VPN`), and include a brief `"what to do next"` hint.

---

## Data Sources & Cadence

- **Journal table:** The newest 150 entries of the window, `journalctl -o json -n 150 --since -<window>`, with one `SYSLOG_IDENTIFIER=<source>` match per selected source (journalctl ORs matches on one field). Cached for 5 s per window and source set.
- **Source counts:** One streaming `journalctl -o cat --since -<window> -p <band> --output-fields=SYSLOG_IDENTIFIER` scan per exact priority band (`0..2`, `3..3`, `4..4`, `5..6`, `7..7`; `-p N` alone would include every more severe level). Each entry prints one identifier line, so nothing is buffered or JSON-decoded. Entries without `SYSLOG_IDENTIFIER` print nothing and are not counted. At most 128 distinct sources are tracked; the rest, and identifiers that are not safe journalctl matches, fold into an unselectable `(other sources)` card.
- **Count cost and caching:** On the test router (about 1 M entries a week), a 24 h count takes about 0.5 s of CPU and a 7 d count about 3.5 s, so an uncached 7 d view takes about 6 s to load. Counts are cached per window (1 min: 5 s, 10 min: 10 s, 1 h: 15 s, 24 h: 60 s, 7 d: 5 min), and only one scan runs at a time across all visitors. The page shows the journal tail without counts if the scan slot is still busy after 10 s. If the scan reaches its shared 20 s budget, the page keeps the counts read so far and labels them as lower bounds.
- **Planned live tail:** Single long-lived allowlisted `/usr/bin/journalctl -o json -f` child process (event-driven, keeps `CGO_ENABLED=0`).
- **Curated events (`30 d`):** Stored in `vyview.ring` Region 6 (commits, reboots, link flaps, VRRP/MRP failovers, BGP/OSPF/BFD transitions, DHCP/WG/systemd alerts).

---

## UX & Consistency Constraints

- Live log appends never animate or steal scroll focus when paused or scrolled up.
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (pp. 22–23).
