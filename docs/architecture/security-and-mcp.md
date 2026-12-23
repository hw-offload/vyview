# Security, Privacy & Opt-In MCP Model

> Defines vyview's threat model, structural read-only enforcement on the web GUI, authentication and CSP rules, server-side secret redaction, privacy controls, embedded asset licensing, and the opt-in MCP write-safety model.

> **Status:** The web UI's read-only boundary and current authentication/probe mechanisms are implemented in part; the MCP interface and all configuration writes described here are target design only. Do not treat this document as evidence that MCP is available in the current binary.

---

## 1. Security Posture & Privilege Boundaries

Browser input is treated as untrusted; OS access is confined to compile-time allowlisted read operations.

### Structural Read-Only Guarantees (Web GUI)
1. **HTTP route enforcement:** Router telemetry routes accept only `GET` and `HEAD`. The permitted `POST` exceptions are `/login` and `/logout` (protected by CSRF tokens), `/api/ai/models` and `/api/ai/review` for explicit read-only AI requests carrying transient credentials and prompts, `/api/ai/oauth/start`, `/api/ai/oauth/finish`, `/api/ai/oauth/cancel` and `/api/ai/disconnect`, which manage an AI provider sign-in held only in memory for the requesting dashboard session, `/api/speedtest/run`, which asks the speed-test scheduler to run one named provider now, `/api/speedtest/providers`, which switches one provider's scheduled tests on or off ([§1.2](#12-speed-test-provider-switches)), and the planned `/api/preferences` ([§1.1](#11-preferences-write-exception)). The speed-test request takes only a provider name, changes no configuration or file, runs through the single scheduler loop under the same provider minimum interval and `Retry-After` limits as scheduled runs, and is audit-logged with the requesting identity. AI and speed-test requests inherit dashboard authentication and require same-origin JSON/custom-header checks; cookie sessions additionally require their CSRF token. None of them can change router state or execute commands. Route/authentication tests cover these narrow exceptions and rejection of other write methods.
2. **Exec runner confinement:** A static check fails CI if `os/exec` is imported outside `internal/exec`. The runner executes only compiled absolute `argv` templates (no `/bin/sh`) with typed entity placeholders, minimal `LANG=C`/fixed `PATH`, timeouts, and output caps.
3. **Netlink allowlist:** `vyview-probe` permits only read-only `*_GET*` and subscribe netlink message types (`DumpNft`, `DumpConntrack`, `SubscribeConntrack`, `WGDevices`, `EthtoolModule`, `DumpXfrm`, `Ask2Netlink`, `ReadHardwareStats`).
4. **Two-process split:** The installer gives `vyview.service` an empty capability set and `vyview-probe.service` a bounding set of `CAP_NET_ADMIN`, `CAP_DAC_READ_SEARCH` and `CAP_NET_RAW` (with `RestrictAddressFamilies=AF_UNIX AF_NETLINK AF_INET AF_INET6`). `CAP_NET_RAW` serves only `GET /v1/ping`, which echo-probes the kernel's current default gateways or `1.1.1.1` and refuses any other target, and the receive-only VRRP listener behind `GET /v1/vrrp`, which reads on-link IP protocol 112 advertisements (TTL/hop limit 255) into bounded memory (32 senders, 3600 arrivals each) and never transmits; an nftables output rule matched on the probe unit's cgroup drops every packet the probe sends except ICMP/ICMPv6 echo requests ([Deployment & Packaging](deployment-and-packaging.md#4-hardened-systemd-units)). The probe runs as root and cannot reach `/run/podman`. Its `0660` socket also checks `SO_PEERCRED` and admits only root, the probe's own UID, the `vyos` and `vyview` accounts, and any UIDs passed with `-probe-peer-uids` (for a systemd `DynamicUser` web unit, which has no `/etc/passwd` entry). Only `vyview-podman.service`, which accepts no requests, opens the Podman API socket; access to that socket is equivalent to root, so no unit that answers requests can reach it. See [Deployment & Packaging](deployment-and-packaging.md#4-hardened-systemd-units) for the installer-generated unit shape.

### 1.1 Preferences Write Exception

**Status:** Implemented for `application/json` requests that set or clear the Overview layout (`overview`); the other display keys and the Settings form post are planned. This is the only web write that persists data, and it is limited to vyview's own preferences file, `settings.json` ([Storage Format §8](storage-format.md#8-preferences-file-settingsjson)). It never touches VyOS configuration, `/config`, `vyview.ring`, the probe, or any other file, and it never runs a command.

- **Endpoint:** `POST /api/preferences` is the only route that writes the file. It accepts `application/json` from the page script (answers `204`) or a form post from the no-JavaScript Settings form (answers `303` back to `/settings`). The handler opens a single fixed path derived from the data directory; nothing from the request names a file.
- **Authentication:** Requests require an authenticated dashboard identity: a password session or an mTLS certificate identity. The identity selects the record that changes; the request body cannot name a user. With `-auth off` there is no identity, so the endpoint answers `403` and preferences stay browser-local.
- **CSRF and origin:** Cookie sessions require their CSRF token, as for `/logout`. Every request also requires a same-origin `Origin` header (or `Sec-Fetch-Site: same-origin`); cross-site requests are rejected before the body is read.
- **Size limits:** The request body is at most `4 KiB`. Each user's serialized record is at most `4 KiB`, the file holds at most `64` user records, and the whole file is at most `256 KiB`. Requests over a limit are rejected with `413` and leave the file unchanged; a new identity beyond `64` records is rejected rather than evicting another user.
- **Body:** A JSON object whose keys are preference keys. A value sets that key; `null` deletes it, which restores the dashboard default. Keys left out are unchanged.
- **Schema limits:** Only the keys listed in the storage spec are accepted. An unknown key, a wrong type, or a value outside its enumeration rejects the whole request with `400`; nothing is partially applied. Free-text values are not accepted. The only user-supplied string is the time zone, which must load as an IANA zone.
- **Rate limit and wear:** At most `10` writes per minute per session. Changes are coalesced and written at most once every `2 s`.
- **No secrets:** The file never contains credentials, session IDs, AI keys, prompts, or router data.
- **Audit:** Each accepted write logs the identity and the changed key names.
- **Tests:** Route tests cover rejection of unauthenticated, cross-origin, missing-CSRF, oversized, unknown-key, and out-of-range requests; other methods on the route; `-auth off`; and that a request cannot write another identity's record.

### 1.2 Speed-Test Provider Switches

The only router-wide setting the web UI can change is whether each configured speed-test provider takes part in the scheduled tests. It is vyview's own state in `settings.json` ([Storage Format §8](storage-format.md#8-preferences-file-settingsjson)), not router configuration: it never touches VyOS configuration, `/config`, `vyview.ring` or the probe, never runs a command, and cannot add a provider, change the interval, or start a run.

- **Endpoint:** `POST /api/speedtest/providers` with `{"provider":"<name>","enabled":true|false}`, both keys required and nothing else accepted, in a JSON body of at most `1 KiB`. It answers `200` with the saved state. An unconfigured provider answers `404`; with speed tests off it answers `503`.
- **Authentication, CSRF and origin:** The same as `/api/speedtest/run`: dashboard authentication, the session's CSRF token for cookie sessions, a same-origin `Origin`, `X-Vyview-Action: speedtest`, and no cross-site `Sec-Fetch-Site`.
- **Effect:** A switched-off provider leaves the initial sweep and the rotation, and *Run now* refuses it. A run already measuring finishes. The hourly slot grid does not move: the other providers take its slots, and with every provider off the slots pass without a run.
- **Storage:** The handler saves the switch of every configured provider, keeping switches of providers not configured now, before applying the change; a failed write answers `500` and changes nothing. With `-data-path none` or a newer-version file, switches last until vyview stops and the Bandwidth status line says so.
- **Audit:** Each accepted or refused request logs the provider, the requested state and the identity.
- **Tests:** Route tests cover cross-origin, missing-header, non-JSON, missing or mistyped state, unknown-key and unknown-provider requests; authentication tests cover the CSRF requirement.

---

## 2. Network Binding, TLS & Authentication

- **LAN / Management VRF only:** Bind explicitly to LAN or management VRF addresses (`SO_BINDTODEVICE` / `ip vrf exec mgmt`), never WAN. Wildcard binds (`0.0.0.0`/`::`) are refused unless verified input firewall rules protect the port.
- **HTTPS by default on LAN:** TLS 1.3 preferred (TLS 1.2 AEAD allowed), backed by VyOS PKI (`pki certificate <name>`) with automatic reload on rotation. Defaulting to HTTPS also guarantees browser Clipboard API (`Copy`) works across all LAN clients.
- **Authentication modes:**
  - **VyOS OS login / operator group:** OS credential verification is delegated to the narrow probe helper to preserve `CGO_ENABLED=0`; verify the exact operator-group policy and proxy identity on each supported image.
  - Optional local **`argon2id`** users (`m=64 MiB, t=3, p=1`), **mTLS** client certs (VyOS PKI), **trusted-proxy forward-auth**, and device-bound **kiosk tokens**.
  - Remote/off-router polling uses dedicated **SSH public-key-only** accounts (generated and tested on first run).
- **Sessions & rate limits:**
  - The dashboard defaults to VyOS authentication. Use the HTTPS reverse proxy for LAN password login, or a loopback listener for local access. A certificate-authenticated request shows its certificate identity but no password logout control.
  - Password sessions use random 256-bit IDs stored in server RAM (`12 h` idle, `7 d` absolute, rotated on login). **Keep me signed in on this browser** is on by default: the opaque cookie survives browser restarts, not service restarts. Clearing the checkbox omits the cookie's `Max-Age`. Neither the username nor the password is encoded in it.
  - Session cookies are host-only, `HttpOnly; SameSite=Strict`, and `Secure` on HTTPS (including trusted proxy HTTPS). Every new SSE/fragment request requires authentication. The sign-out icon beside the username submits a CSRF-protected `POST /logout` that revokes the server session and clears the browser cookie.
  - Rate limits: login `5/min/IP` with lockout, search `10/s/session`, export `1/s/session`, new SSE streams `10/min/session`.

---

## 3. Content Security Policy (CSP) & XSS Containment

- **If Datastar is adopted:** Verify the pinned release's CSP requirements before enabling any additional script policy. The current custom SSE implementation does not require `unsafe-eval`. If expression-bearing `data-*` attributes are introduced, keep them static and add a CI lint alongside contextual auto-escaping.
- **Current prototype CSP:** `default-src 'none'; script-src 'self' 'sha256-<prepaint-theme-hash>'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'`. Keep this strict policy unless a target feature requires a documented change.
- **Target response headers:** Retain the current CSP baseline; add only verified directives needed by adopted features. `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer` are present in the prototype. `Permissions-Policy`, `Cross-Origin-Opener-Policy`, and `Strict-Transport-Security` remain deployment hardening targets; TLS is currently terminated by the VyOS reverse proxy.

---

## 4. Server-Side Secret Redaction & Privacy

### Server-Side Redaction (19 Config Path Classes)
Secrets are redacted **on load** — before indexing, search, rendering, or diffing — with **no reveal control** and **no Copy button** on `[REDACTED]` fields:
- Covered paths: VyOS HTTP API keys, GraphQL JWT secrets, IPsec PSKs/keys, WireGuard private keys and PSKs (also dropped at the `wgctrl` collector boundary), login password hashes, SSH keys, RADIUS/TACACS shared secrets, PKI/OpenVPN private keys, BGP/OSPF/BFD auth keys, SNMP communities/v3 passphrases, PPPoE passwords, Wi-Fi PSKs, dynamic DNS tokens, VRRP auth secrets, and heuristic container environment variables (`*_SECRET`, `*_TOKEN`, `*_PASSWORD`, `*_KEY`).
- Diffs compare a **per-boot keyed HMAC** of the raw value so two-revision diffs display `•••••• (changed)` without ever exposing plaintext or persisting stable cross-boot hashes.

### Household & Network Privacy
- Configurable `privacy.per_client = off | aggregate | full`.
- Defaults to top-N clients only (`50 + other`), `30 d` client detail retention, and **zero DNS query logging**.
- Randomized client MAC addresses (LAA bit) are badged explicitly rather than misattributed as unknown vendors.

### AI Diagnostics Disclosure Boundary

- [AI Diagnostics](../ui/pages/19-ai-diagnostics.md) is a separate advisory interface, not MCP. It has no tools or configuration-write capability.
- Account sign-in (ChatGPT, and Gemini when configured) requires an authenticated dashboard session. Provider tokens stay in process memory keyed to that session, are never returned to the browser, stored or logged, and are dropped on sign-out, session expiry or **Disconnect**. Callbacks go to a loopback address on the operator's computer and are pasted back; no router listener receives them. Details: [page contract](../ui/pages/19-ai-diagnostics.md#implemented-account-sign-in).
- Only an explicit endpoint check sends the page-entered key to the selected provider. Only **Send review** sends the prompt and minimized diagnostic snapshot. There are no background model calls, multi-provider key probing, saved keys or automatic billable retries.
- Context is a typed allowlist of numeric telemetry and fixed firewall policy fields. It excludes names, addresses, free-form descriptions, credentials, raw configuration, logs and commit history. Existing configuration redaction alone is not sufficient for external disclosure.
- Optional preview sends exactly the displayed snapshot, authenticated with a per-process HMAC and a 10-minute expiry. Context and responses use `Cache-Control: no-store`; errors never include upstream response bodies. Prompts are deliberately unmodified, so the UI warns against entering secrets or identifying data.
- Arbitrary HTTP(S) custom endpoints, including private and loopback addresses, are an explicit operator capability. This is **not an SSRF isolation boundary**: anyone authorized to use the dashboard can initiate model-list and completion requests from the router to those destinations. Restrict dashboard access to trusted administrators; do not expose an unauthenticated LAN listener. HTTP lacks transport encryption. Endpoint URLs cannot contain credentials, query parameters or fragments; redirects are never followed, normal TLS verification remains enabled, and SDK requests are confined to the selected model/completion paths.
- Browser CSP remains same-origin; server-side provider traffic uses no environment-supplied proxy, credentials, organization or project settings. Provider-side retention, processing, billing and cancellation policies remain outside vyview's control.
- Concurrency, size and time limits are specified in the [page contract](../ui/pages/19-ai-diagnostics.md#ux--security-constraints). The context endpoint collects on demand; this is not a continuous external telemetry feed.

---

## 5. Opt-In MCP Interface & Write-Safety Model

While the web GUI stays 100% read-only, vyview provides an **opt-in Model Context Protocol (MCP)** interface (disabled by default) so AI assistants can assist operators safely:

| Capability | Default | Safety Controls |
| --- | --- | --- |
| **Read queries** | Opt-in | Answers every operational question in [Product Overview](overview.md#5-core-plain-language-question-workflows) using the same redacted snapshot and source-transparency evidence as the web GUI. |
| **On-demand diagnostics** (`ping`, `traceroute`) | Opt-in | Fixed Go tools / allowlisted invocations, validated target addresses (no free-form shell args), concurrency `1`, strict rate limits, and audit logging. |
| **Configuration writes** | **Explicit opt-in (off by default)** | **100% of writes go exclusively through VyOS's native config system (`set → commit-confirm → save`)** with automatic rollback timer protection. Every change is **100% audit-logged** (recording user identity, `MCP` source tag, commit comment, and `commit-confirm` status) and surfaced in **Configuration → Commit History**. |

- **Automated verification:** CI includes an MCP write-safety test suite asserting that no write bypasses `commit-confirm`, no raw shell execution is reachable, and every mutation emits an audit entry.

---

## 6. Read-Only Security Check Modules

vyview includes two built-in read-only audit checklists surfaced directly in the UI:
1. **Firewall Security Check (`Firewall & NAT → Security Check`, *"Is my firewall safe?"*):** Verifies WAN default-drop policy, checks for unintentionally WAN-exposed services, pairs port forwards with their filter rules, flags zones lacking policy, highlights rules never hit in `30 d`, and flags clients bypassing the router's DNS resolver.
2. **Router Security Posture (`Health & Alerts → Security`, *"Am I protected well enough?"*):** Aggregates the Firewall Security Check plus default password / factory SSH key detection, SSH management-interface-only verification, VyOS image age, certificate expiry (`< 21 d`), and unexpected listening ports (`NETLINK_SOCK_DIAG`).

---

## 7. Embedded Asset Licensing Controls

- **Icons:** Each shipped icon is a tracked source in `icons/` with provenance in `icons/manifest.json`: either derived from the pinned `@carbon/icons`, recording whether vyview modified it, or original Apache-2.0 artwork with its author. The build rejects undeclared modifications, lists modified Carbon-derived icons in the sprite's notice, and retains Carbon's Apache 2.0 license in `internal/demo/assets/CARBON-LICENSE.txt` while any icon derives from Carbon.
- **Fonts:** Embed IBM Plex Sans and IBM Plex Mono with their SIL Open Font License notices. No external font requests are permitted.
- **Build privacy:** Use `npm ci --ignore-scripts`; no dependency lifecycle scripts or build telemetry are needed to generate these assets.
- **Runtime:** One redistributable sprite serves every build. No Pro/private icon build variant, hosted kit, token, icon JavaScript, or icon webfont is part of the router.
- **Comparison artifacts:** Historical/private gallery tooling is separate from the router. Keep existing private-artwork and credential ignore guards; never publish licensed Pro artwork or tokens through a community gallery or public build.
