# Settings

> **Primary Question:** *"How should vyview display themes, units, timezones, and what are its active thresholds, retention, and integrations?"* · **Route:** `/settings`

---

## Layout & Key Views

Preferences belonging strictly to vyview itself (never VyOS router configuration), organized into **separate labelled controls** (WCAG 2.2 AA, consistent capitalization — never mixing independent settings inside one tab bar):

- **Appearance:** Theme is a labelled dropdown (`Dark` / `Light` / `System`), applied on selection; System follows the device's appearance. Without JavaScript, an Apply theme button submits the preference. Density (`Comfortable` / `Compact` / `Wall`), Reduced motion toggle.
- **Tools:** Link to [AI Diagnostics](19-ai-diagnostics.md) when it is available. Navigation only; it changes nothing on the router.
- **Display & Formatting:**
  - **Units:** Rates in bits/s vs. bytes/s, traffic in SI vs. IEC, temperature in `°C` vs. `°F`
  - **Time Zone & 24-Hour Clock:** Drives unambiguous dated timestamps across Overview, Configuration, Logs & Events, and Diagnostics
  - **Defaults & Kiosk:** Default time range, live update cadence, hidden-tab stream suspension, kiosk rotation interval, and pinned views (JSON export/import)
- **Checks (Read-Only Summary):** Scheduled and active checks configured in vyview's runtime configuration, never editable in the GUI. For each check: what it tests, target, schedule, last run, next run, and last result. Covers reachability probe targets, speedtest, public-IP echo, DNSSEC, external exposure scan with its expected-ports allowlist, and RBL lookups, plus plan speed and verdict thresholds in plain words. Checks that send traffic off the router state their destination. Bandwidth tests run by default once an internet connection is detected; the other checks are disabled unless configured.
- **Operational Visibility (Read-Only Summary):**
  - **Warning Thresholds** displayed in plain words (configured outside the GUI)
  - **Data Retention:** Active `vyview.ring` profile, tier spans, fill `%`, storage path (`eMMC` vs. USB), and Superblock A/B status.
  - **History Data:** A Settings card with the `vyview.ring` path, profile and size, and the span of each tier. Under **Clear history** it shows a copyable `install.sh --reset-data --data-dir '<dir>'` command for the running datastore ([install guide §9.1](../../install.md#91-clear-history)), explains that clearing removes every retained metric and that the initial bandwidth sweep follows when tests are on. There is no clear button: the dashboard stays read-only. When the installer copy is missing, because vyview was not installed by `install.sh`, the card shows the manual steps instead of a command. Without a datastore the card says history is kept in memory only, with the reason when `vyview.ring` could not be opened, and shows no command.
  - **Integrations Status:** Prometheus `/metrics` endpoint status (enabled/disabled) and **MCP access status** (disabled / read-only / opt-in write via `commit-confirm`)

---

## Data Sources & Cadence

- Signed-in users' display preferences (Appearance and Display & Formatting) are stored per user in `settings.json` beside `vyview.ring` and saved through the narrow preferences endpoint ([Security & MCP §1.1](../../architecture/security-and-mcp.md#11-preferences-write-exception), [Storage Format §8](../../architecture/storage-format.md#8-preferences-file-settingsjson)), so they persist across browsers, service restarts and image upgrades. *Planned*; until then, and whenever there is no signed-in identity (`-auth off`), they persist in browser `localStorage`. Pinned-view export/import stays browser-local.
- Operational summaries read once on page load from vyview runtime config and `vyview.ring` metadata.

---

## UX & Consistency Constraints

- Never imply that changing a setting on this page modifies VyOS router configuration. Saved preferences change only vyview's own `settings.json`.
- Show where preferences are kept: saved for the signed-in user on this router, saved in this browser (no identity), or kept until vyview restarts (no persistent data directory). A rejected or failed save says so and keeps the previous value.
- Original field table: [brief-extracted.txt](../../reference/brief-extracted.txt) (p. 24).
