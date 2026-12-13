# Installing vyview on VyOS

> Installs, verifies, upgrades and removes vyview on a VyOS router with [`scripts/install.sh`](../scripts/install.sh).

> **Status:** Live mode is experimental and not validated on every VyOS image; see the [Current Implementation Baseline](roadmap.md#2-current-implementation-baseline). If this guide and the script disagree, the script is authoritative.

---

## 1. Overview

The installer places one static binary on the router and runs it as two systemd services. VyOS's own `service https` (Nginx) terminates TLS and forwards dashboard traffic to the web service over a local UNIX socket. vyview opens no TCP listener of its own.

```mermaid
flowchart LR
    B[Browser] -->|HTTPS| N[VyOS service https<br/>Nginx]
    N -->|/run/vyview-web/web.sock| W[vyview.service<br/>-mode live]
    W -->|/run/vyview/probe.sock| P[vyview-probe.service<br/>-mode probe]
    W --> R[(vyview.ring)]
```

---

## 2. Prerequisites

| Requirement | Detail |
| --- | --- |
| VyOS | VyOS 1.5 / rolling is the reference target. The installer does not check the VyOS version. |
| Architecture | `arm64` (`uname -m` prints `aarch64`) or `amd64` (`x86_64`). Other architectures are rejected. |
| `service https` | Must be enabled. The installer publishes vyview through this Nginx instance. |
| Account | SSH or console access with an account that can run `sudo`. The installer must run as root. |
| Network | Outbound HTTPS to GitHub: `raw.githubusercontent.com` for the installer, `github.com` and its release download hosts for the binary and `SHA256SUMS`, and `api.github.com` when `--token` is used. A local install from copied files needs no network access ([§10](#10-build-from-source-and-install-a-local-binary)). |
| Tools | `curl` to download, `sha256sum` for the checksum check, and `python3` only with `--token`. |
| WAN vitals | The **WAN → Vitals** tab sends outbound HTTPS to `api.ipify.org`/`api6.ipify.org`, `4.ident.me`/`6.ident.me` or `ipv4.seeip.org`/`ipv6.seeip.org`, and one DNS query to each upstream resolver, when the tab is opened and at most once a minute. Optional bandwidth tests are covered in [§12](#12-optional-bandwidth-tests). |
| Update check | The web service fetches `https://github.com/mihakralj/vyview/releases/latest/download/version.json` (redirected to GitHub's release download host) 15 seconds after start and then every 12 hours, and shows a `vX.Y.Z available` chip in the header when a newer release exists. The request carries only `User-Agent: vyview/<version>`. Nothing is downloaded or installed; upgrade with [§8](#8-upgrade). Turn it off with `--no-update-check`. |

Enable `service https` if it is not already enabled:

```sh
configure
set service https
commit
save
exit
```

---

## 3. Quick Install

1. Sign in to the router over SSH or the console.
2. Run the installer. It downloads the latest release for the router's architecture:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/mihakralj/vyview/main/scripts/install.sh | sudo bash
   ```

   To install a specific release, pass its tag:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/mihakralj/vyview/main/scripts/install.sh | sudo bash -s -- --version v0.1.5
   ```

3. Wait for `[vyview] Installation complete! Both vyview-probe.service and vyview.service are active.`
4. Open the dashboard ([§6](#6-open-the-dashboard-and-sign-in)).

If a step fails, the installer prints an `[vyview] ERROR:` or `[vyview] WARN:` line; see [§11](#11-troubleshooting).

---

## 4. Installer Options

Pass options after `bash -s --` when piping from `curl`, or after the script path when running a local copy. Print the built-in help with `--help`. It does not require root.

| Option | Environment variable | Default | Effect |
| --- | --- | --- | --- |
| `--version <tag>` | `VYVIEW_VERSION` | `latest` | Release tag to download, for example `v0.1.5`. |
| `--repo <owner/name>` | `VYVIEW_REPO` | `mihakralj/vyview` | GitHub repository to download releases from. |
| `--token <token>` | `GITHUB_TOKEN` | none | Download through the GitHub API with this token, for private repositories. Requires `python3`. |
| `--local <path>` | none | none | Install this binary instead of downloading one. It must be an ELF binary. |
| `--auth <mode>` | `VYVIEW_AUTH` | `vyos` | Authentication mode: `vyos`, `mtls`, or `off`. Passed to the binary as `-auth`. |
| `--interval <dur>` | `VYVIEW_INTERVAL` | `500ms` | Telemetry sample interval as a Go duration such as `500ms` or `1s`. Passed as `-interval`. |
| `--data-dir <path>` | none | auto-detected ([§5.2](#52-files-and-settings)) | Directory that holds `vyview.ring`. |
| `--speedtest` | `VYVIEW_SPEEDTEST=1` | off | Enable the built-in scheduled bandwidth tests ([§12](#12-optional-bandwidth-tests)). Passed to the binary as `-speedtest`. |
| `--speedtest-providers <list>` | `VYVIEW_SPEEDTEST_PROVIDERS` | all six | Comma-separated providers from `ookla,fast,fastly,cloudflare,mlab,waveform`. Requires `--speedtest`. |
| `--speedtest-interval <dur>` | `VYVIEW_SPEEDTEST_INTERVAL` | `1h` | Time between bandwidth runs as a Go duration such as `1h` or `6h`. Requires `--speedtest`. |
| `--netspeed <path>` | `VYVIEW_NETSPEED` | none | Deprecated. Enables bandwidth tests like `--speedtest`, warns, and ignores the path. |
| `--no-update-check` | none | off | Do not poll GitHub for newer releases. Passed to the binary as `-update-url none`. The binary must support `-version`; older releases are refused. |
| `--no-persist` | none | off | Skip the `/config/user-data` copies and the image-upgrade boot hook ([§5.5](#55-image-upgrade-boot-hook)). |
| `--skip-nginx` | none | off | Leave the Nginx configuration untouched during install and uninstall. Publish `/run/vyview-web/web.sock` yourself. |
| `--uninstall` | none | none | Remove vyview ([§9](#9-uninstall)). |
| `-h`, `--help` | none | none | Print usage and exit. |

Notes:

- Command-line options override environment variables. `sudo` resets the environment, so set variables after `sudo`, for example `... | sudo GITHUB_TOKEN=<token> bash`.
- Options are not saved. Repeat them on every re-run, including upgrades. Otherwise the defaults are restored.
- The binary's `-profile` storage flag is not exposed by the installer. The unit uses the default `lean` profile.

### Authentication Modes

| Mode | Behavior |
| --- | --- |
| `vyos` | Password sign-in with a local VyOS account through the HTTPS proxy. A client certificate that Nginx reports as verified also signs the user in. |
| `mtls` | Client certificates only. Requires `service https` to request and verify client certificates. The installed Nginx snippet forwards `$ssl_client_verify` and `$ssl_client_s_dn` to vyview. |
| `off` | No authentication. Anyone who can reach the HTTPS site sees the dashboard. Use it only where access is already restricted to trusted administrators; see [Security & MCP Model](architecture/security-and-mcp.md#2-network-binding-tls--authentication). |

---

## 5. What the Installer Changes

### 5.1 Sequence

1. Detects the architecture, the data directory and the service account. The web service runs as `vyos`, or as `root` if `vyos` does not exist. Its group is `vyattacfg`, or the account's primary group if `vyattacfg` does not exist.
2. Downloads `vyview-linux-<arch>` or uses the `--local` binary. A download is checked against the release's `SHA256SUMS` when that asset and `sha256sum` are available. Either way, the file must be an ELF binary.
3. Checks that the binary is for the router's architecture. With `--no-update-check`, checks that it supports `-version`; with `--speedtest`, that it supports `-speedtest`. Nothing on the router has changed yet if a check fails.
4. Creates the data directory, sets the sysctls, stops any running vyview services and installs the binary. It removes `/usr/local/lib/vyview/netspeed` if an earlier release installed it.
5. Writes, enables and starts both systemd units.
6. Wires Nginx unless `--skip-nginx` is given.
7. Installs the image-upgrade copies and boot hook unless `--no-persist` is given.
8. Exits with an error if either service is not active.

### 5.2 Files and Settings

| Path | Change |
| --- | --- |
| `/usr/local/bin/vyview` | Binary, mode `0755`. |
| `/etc/systemd/system/vyview-probe.service`, `/etc/systemd/system/vyview.service` | Units, enabled and started ([§5.3](#53-systemd-units)). |
| Data directory | `--data-dir` if given. Otherwise the first match is used: `/usr/lib/live/mount/persistence/vyview`, then `/lib/live/mount/persistence/vyview`, then `/var/lib/vyview`. It is owned by the service account and group with mode `0750`, and holds `vyview.ring`. |
| `/etc/sysctl.d/90-vyview.conf` | Sets `net.netfilter.nf_conntrack_acct = 1` and `net.ipv4.ping_group_range = 0 2147483647`. Both values are also applied immediately. |
| `/etc/nginx/snippets/vyview.conf` | Reverse-proxy locations ([§5.4](#54-nginx-integration)). |
| `/etc/nginx/sites-available/default`, `/usr/share/vyos/templates/https/nginx.default.j2` | Adds `include snippets/vyview.conf;` and enables HTTP/2. The template is backed up once as `nginx.default.j2.orig`. |
| `/config/user-data/vyview/vyview`, `/config/user-data/vyview/install.sh` | Copies of the binary and the installer for reinstalling after an image upgrade. A `netspeed` copy left there by an earlier release is removed. |
| `/config/scripts/vyos-postconfig-bootup.script` | Boot hook between `# BEGIN VYVIEW` and `# END VYVIEW`. The installer creates the script if it is missing. |

### 5.3 systemd Units

| Setting | `vyview-probe.service` | `vyview.service` |
| --- | --- | --- |
| User / group | `root` / service group | `vyos` (or `root`) / `vyattacfg` (or the account's primary group) |
| Supplementary groups | none | `adm`, `frrvty` and `systemd-journal`, where each exists |
| Command | `/usr/local/bin/vyview -mode probe -probe-sock /run/vyview/probe.sock` | `/usr/local/bin/vyview -mode live -unix /run/vyview-web/web.sock -interval <interval> -auth <mode> -data-path <data dir>/vyview.ring`, plus `-speedtest` and any `-speedtest-providers` or `-speedtest-interval` with `--speedtest`, and `-update-url none` with `--no-update-check` |
| Runtime directory | `/run/vyview` (`0750`) | `/run/vyview-web` (`0755`) |
| Capabilities | Bounding set `CAP_NET_ADMIN CAP_DAC_READ_SEARCH` | None (`CapabilityBoundingSet=` and `AmbientCapabilities=` are empty) |
| Network | `IPAddressDeny=any`; address families `AF_UNIX AF_NETLINK` | Address families `AF_UNIX AF_INET AF_INET6 AF_NETLINK` |
| Filesystem | `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes` | Same, plus `ReadWritePaths=<data dir>` |
| Other | `NoNewPrivileges=yes`, `MemoryMax=32M`, `Restart=on-failure`; starts before `vyview.service` | `NoNewPrivileges=yes`, `MemoryMax=64M` (`192M` with `--speedtest`), `OOMPolicy=continue`, `Restart=on-failure`; starts after `network-online.target` and `vyview-probe.service` |

The generated unit files are described in [Deployment & Packaging](architecture/deployment-and-packaging.md#4-hardened-systemd-units).

### 5.4 Nginx Integration

- The snippet proxies two locations to `http://unix:/run/vyview-web/web.sock`:
  - `location = /events` for Server-Sent Events, with buffering and gzip off and a `3600s` read timeout.
  - `location /` for pages, the JSON API and assets, with gzip and buffering on and a `60s` read timeout.

  Both locations forward `Host`, `X-Forwarded-For`, `X-Forwarded-Proto`, `X-Client-Verify` and `X-Client-DN`. vyview serves the root path of the VyOS HTTPS site.
- The `include` line is added both to the live site file and to the VyOS template. VyOS regenerates its Nginx configuration from that template, so the include is kept.
- HTTP/2 is enabled with `http2 on;` on Nginx 1.25.1 or newer. On older versions, `http2` is appended to `listen ... ssl;` lines.
- The installer runs `nginx -t`. If the test fails, it restores both files, removes the snippet and aborts. If the test passes, it reloads Nginx when the service is active.
- If no `nginx` binary exists, the installer warns and skips this step.

### 5.5 Image-Upgrade Boot Hook

`/usr/local/bin` and `/etc` belong to the running VyOS image, while `/config` survives image upgrades. When `/config/user-data` exists and `--no-persist` is not given, the installer saves the copies listed in [§5.2](#52-files-and-settings). It also adds a hook that runs at boot when `/usr/local/bin/vyview` is missing:

```sh
/config/user-data/vyview/install.sh --local /config/user-data/vyview/vyview --auth <mode> --interval <interval> [--speedtest [--speedtest-providers <list>] [--speedtest-interval <dur>]] [--no-update-check] --no-persist
```

The hook writes its output to `/var/log/vyview-boot-install.log`. It reinstalls the binary, units, sysctls and Nginx wiring on the new image.

- The hook carries `--auth`, `--interval`, the bandwidth-test options and `--no-update-check` only. After an image upgrade, a `--data-dir` override is replaced by the auto-detected directory, and Nginx is wired even if `--skip-nginx` was used.
- The binary copy is refreshed on every run. When the installer runs from a file, it saves that file. When it is piped from `curl`, it has no file to copy, so it downloads `scripts/install.sh` from the `main` branch on every run. A copy saved by an older release may reject options the hook now passes, such as `--speedtest`. The download is saved only if it parses and accepts the hook's options. If the download fails, an existing copy that accepts them is kept; otherwise the installer warns that vyview will not be reinstalled after an image upgrade.

---

## 6. Open the Dashboard and Sign In

1. Browse to `https://<router-address>/`, using an address on which `service https` listens. Expect a certificate warning if the router uses a self-signed certificate.
2. In `vyos` mode, vyview redirects unauthenticated browsers to `/login`.
3. Sign in with your operator or administrator account. The `vyview-probe` helper checks the password of the local account with `unix_chkpwd`. It accepts members of the `vyattacfg`, `vyattaop`, `sudo` or `adm` groups.
4. **Keep me signed in on this browser** is selected by default. Only a session token is remembered, not your password. The banner shows your username and a **Sign out** icon.
5. Sign in again after 12 hours idle, 7 days total, or a vyview service restart. Certificate-authenticated sessions show the certificate identity instead and have no password sign-out button.

Behind the proxy, password sign-in works only over HTTPS. After five failed attempts within a minute from one client address, further attempts are refused for up to a minute.

---

## 7. Verify the Installation

1. Check both services:

   ```sh
   sudo systemctl status vyview vyview-probe
   ```

2. Read the recent logs:

   ```sh
   sudo journalctl -u vyview -u vyview-probe -n 30
   ```

   Expect these lines:

   - `vyview-probe <version> read-only UNIX socket: /run/vyview/probe.sock`
   - `vyview <version>`
   - `update check: https://github.com/mihakralj/vyview/releases/latest/download/version.json every 12h`, or `update check disabled` with `--no-update-check`
   - `Persistent datastore: <path> (...)`
   - `Authentication enabled: mode=vyos trustProxy=true`
   - `Live read-only telemetry (500ms interval, SSE + /metrics enabled): unix:///run/vyview-web/web.sock`

   The values in parentheses and the mode follow your options. `sudo /usr/local/bin/vyview -version` prints the installed version, which the dashboard header also shows.

3. Query the probe helper's health endpoint. It prints `{"ok":true}`:

   ```sh
   sudo curl -s --unix-socket /run/vyview/probe.sock http://probe/v1/health
   ```

4. Check the Nginx wiring:

   ```sh
   sudo nginx -t
   grep -n 'snippets/vyview.conf' /etc/nginx/sites-available/default
   ```

5. From a LAN host, request the sign-in page through the proxy. In `vyos` mode it prints `200`. The `-k` flag accepts a self-signed certificate:

   ```sh
   curl -k -s -o /dev/null -w '%{http_code}\n' https://<router-address>/login
   ```

The web service has no separate health endpoint. Except with `--auth off`, its `/metrics`, `/api/` and `/events` routes return `401` until you sign in.

---

## 8. Upgrade

Re-run the installer with the same options you used to install. It stops both services, replaces the binary, rewrites the units and restarts them. The data directory and `vyview.ring` are kept.

```sh
# Latest release
curl -fsSL https://raw.githubusercontent.com/mihakralj/vyview/main/scripts/install.sh | sudo bash

# Specific release
curl -fsSL https://raw.githubusercontent.com/mihakralj/vyview/main/scripts/install.sh | sudo bash -s -- --version v0.1.5
```

The restart ends all sessions, so users must sign in again. VyOS image upgrades are handled by the boot hook ([§5.5](#55-image-upgrade-boot-hook)). They keep the vyview release that was installed and do not download a newer one.

---

## 9. Uninstall

Run the saved installer copy:

```sh
sudo bash /config/user-data/vyview/install.sh --uninstall
```

If the copy does not exist, for example after `--no-persist`, run the installer from GitHub instead:

```sh
curl -fsSL https://raw.githubusercontent.com/mihakralj/vyview/main/scripts/install.sh | sudo bash -s -- --uninstall
```

Uninstall removes:

- Both services, their unit files and `/usr/local/bin/vyview`, plus `/usr/local/lib/vyview/netspeed` if an earlier release installed it.
- `/etc/nginx/snippets/vyview.conf` and the `include` lines. Nginx is then reloaded if `nginx -t` passes. With `--skip-nginx`, the Nginx files are left untouched.
- The boot hook block.
- `/config/user-data/vyview`.
- `/etc/sysctl.d/90-vyview.conf`.

Uninstall keeps:

- **The data directory and `vyview.ring`.** No installer option deletes them. The uninstaller prints the preserved path. Pass the same `--data-dir` as at install so it reports the right one. Delete the directory manually if you no longer need the history, for example `sudo rm -rf /usr/lib/live/mount/persistence/vyview`.
- The HTTP/2 change in the Nginx files and the `nginx.default.j2.orig` backup.
- The running sysctl values until the next reboot.
- `/var/log/vyview-boot-install.log`.

---

## 10. Build from Source and Install a Local Binary

1. Build the binaries on a development machine, from the repository root. With the pinned toolchain ([Project Tooling](../README.md#project-tooling)):

   ```sh
   mise exec -- npm ci --ignore-scripts
   mise exec -- make release-binaries
   ```

   This target writes `dist/vyview-linux-arm64`, `dist/vyview-linux-amd64` and `dist/SHA256SUMS`, stamped with the version from `git describe` (for example `v0.1.6+3-gabc1234`). Without npm, build one architecture with the matching line from the `release-binaries` target. The generated assets are already in the repository:

   ```sh
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X github.com/mihakralj/vyview/internal/release.Version=<version>" -o dist/vyview-linux-amd64 ./cmd/vyview
   ```

   Use the release tag for `<version>`, or the tag plus SemVer build metadata such as `v0.1.6+local` for a modified tree. Do not pass raw `git describe` output: `v0.1.6-3-gabc1234` is a pre-release that ranks below `v0.1.6`, so the header would offer an update you already have. Without the `-X` setting the binary reports `dev` and never shows an update alert. To reproduce a published release, check out its tag and run `GOFLAGS=-buildvcs=false make -o css release-binaries VERSION=<tag>`. The binaries match the release's `SHA256SUMS`; without `-buildvcs=false`, Go stamps the Git revision into the binary and the digest differs. Each release binary also has a build-provenance attestation: `gh attestation verify vyview-linux-arm64 --repo mihakralj/vyview`.

2. Copy the binary for the router's architecture and the installer to the router:

   ```sh
   scp dist/vyview-linux-amd64 scripts/install.sh <user>@<router-address>:
   ```

3. On the router, install from the copied files:

   ```sh
   sudo bash ./install.sh --local ./vyview-linux-amd64
   ```

Replace `amd64` with `arm64` for ARM64 routers. The installer checks only that the file is an ELF binary, not its architecture. Because it runs from a file, the installer saves its own copy for the boot hook and needs no network access.

---

## 11. Troubleshooting

| Message or symptom | Cause and fix |
| --- | --- |
| `Please run as root (e.g., sudo bash ...).` | Run the installer with `sudo`. |
| `Unknown option: <option> (use --help)` / `Invalid --auth mode: <mode> ...` | Check the spelling against [§4](#4-installer-options). |
| `Unsupported architecture: <arch> (supported: arm64, amd64)` | No release binary exists for this platform. |
| `curl is required to download release binaries.` | Install from a copied binary with `--local` ([§10](#10-build-from-source-and-install-a-local-binary)). |
| `Failed to download <url> (if repo is private, pass --token or set GITHUB_TOKEN)` | Check DNS and outbound HTTPS to GitHub, and that the `--version` tag exists. Pass `--token` for a private repository. |
| `Failed to fetch release metadata from <url>` / `Release <tag> in <repo> has no asset named vyview-linux-<arch>` | With `--token`: check the token's access, the tag and the release assets. |
| `python3 is required to parse GitHub API metadata when using --token` | Install without `--token`, or use `--local`. |
| `SHA-256 mismatch for <asset>: got <hash>, expected <hash>` | The download does not match the release checksum. Nothing was installed. Retry, and do not install the file by hand. |
| `WARN: No SHA256SUMS asset found in release; skipping checksum check.` / `WARN: Asset <asset> not listed in SHA256SUMS; skipping checksum verification.` | The binary was installed unverified. Compare `sha256sum /usr/local/bin/vyview` with the published checksum. |
| `Downloaded binary is empty` / `File is not a valid Linux ELF binary: <file> (check release asset or token)` | The download returned something other than the binary, for example an error page. Check the tag, repository and token. |
| `Local binary not found: <path>` | Check the `--local` path. |
| `WARN: nginx not found; skipping VyOS service https integration.` | The services run, but the dashboard is not published. Enable `service https` ([§2](#2-prerequisites)) and re-run the installer. |
| `WARN: Nginx configured, but nginx.service is not active. Enable in VyOS with: configure; set service https; commit; save` | Enable `service https` as shown. |
| `WARN: nginx config test failed; rolling back Nginx changes.` followed by `Aborted Nginx integration to keep existing HTTPS service intact.` | The existing HTTPS configuration is restored. The services are installed, but the dashboard is not published and the boot hook is not installed. Run `sudo nginx -t` to see the error, fix it and re-run. Alternatively, use `--skip-nginx` and publish the socket yourself. |
| `WARN: One or more services failed to start. Check: sudo journalctl -u vyview -u vyview-probe -n 30` | Read the logs. `Exec format error` means the binary is for the wrong architecture. |
| Log line `vyview.ring fallback to live-only (<path>): <error>` | History is disabled; the dashboard runs live only. Check the data directory's ownership, free space and mount. |
| Sign-in page shows `Open the dashboard over HTTPS to sign in.` | Use `https://`, not `http://`. |
| `Invalid username or password.` with correct credentials | Check that the account belongs to `vyattacfg`, `vyattaop`, `sudo` or `adm`, and that `vyview-probe.service` is running. |
| `Too many failed login attempts. Try again in 1 minute.` | Wait one minute. |
| `Invalid --speedtest-providers: ...` / `Invalid --speedtest-interval: ...` / `--speedtest-providers and --speedtest-interval require --speedtest` | Use provider names from `ookla,fast,fastly,cloudflare,mlab,waveform` separated by commas, a Go duration such as `1h`, and pass `--speedtest` ([§12](#12-optional-bandwidth-tests)). |
| `<path> is not a linux/<arch> binary (ELF machine <n>)` | The `--local` binary was built for another architecture. Use `vyview-linux-arm64` on `aarch64` and `vyview-linux-amd64` on `x86_64`. |
| `<path> has no -speedtest flag; built-in bandwidth tests need a newer vyview release than the one selected.` | The downloaded or `--local` vyview predates the built-in providers (`v0.1.7` and earlier ran a separate `netspeed` binary). Use a newer `--version` or local build. |
| `WARN: --netspeed is deprecated and its path is ignored: ...` | The providers are built into vyview; replace `--netspeed <path>` with `--speedtest`. Tests are enabled either way. |
| `vyview.service` restarts during a bandwidth run, or the journal shows `oom-kill` for it | The unit exceeded `MemoryMax` and the kernel stopped the whole service, which `Restart=on-failure` then restarts; the interrupted run is lost and the next first run is scheduled. Confirm with `sudo journalctl -k \| grep -i oom`, then raise the limit with `sudo systemctl edit vyview` (`[Service]` and `MemoryMax=256M`) or drop `waveform` from `--speedtest-providers` ([§12.2](#122-data-volume-privacy-and-memory)). |
| Log line `speed tests disabled: unknown speed-test provider "<name>"` | vyview runs without bandwidth tests because `-speedtest-providers` has a misspelled entry. Re-run the installer with a valid `--speedtest-providers`. |
| **WAN → Vitals** shows `Speed tests are not configured` | Install with `--speedtest` ([§12](#12-optional-bandwidth-tests)). Once enabled, the cards show `First run at <time> UTC` until the first run, which starts five minutes after the service starts or as soon as **WAN → Vitals** is opened, whichever comes first. |
| `WARN: Could not refresh /config/user-data/vyview/install.sh; keeping the existing copy.` | The router could not download the current installer from GitHub. The saved copy still accepts the hook's options, so the boot hook works. Re-run the installer later to refresh it. |
| `WARN: Could not save a current install.sh in /config/user-data/vyview; vyview will not be reinstalled after an image upgrade. ...` | The download failed and the saved copy is missing or predates the options the hook passes. Download `install.sh`, then run it from the file (`sudo bash ./install.sh ...`) so that the installer saves itself ([§5.5](#55-image-upgrade-boot-hook)). |
| vyview is missing after a VyOS image upgrade | Read `/var/log/vyview-boot-install.log`. Confirm that `/config/user-data/vyview/` contains `vyview` and `install.sh`, and that the hook block exists in `/config/scripts/vyos-postconfig-bootup.script`. |

---

## 12. Optional: Bandwidth Tests

**WAN → Vitals** can show scheduled download and upload measurements. vyview has six bandwidth providers built in and runs them inside `vyview.service` once per interval, one after another. It shows each provider's result and keeps only the medians across providers as history in `vyview.ring`. No helper binary is installed or executed. Tests run on the schedule. The one exception is the first run: opening **WAN → Vitals** before it starts it at once instead of waiting. Opening the page never adds a run. Without `--speedtest`, no bandwidth tests run and the Vitals cards read *Speed tests are not configured*.

> **Warning:** These tests saturate the WAN link and can transfer many gigabytes per run. Read [§12.2](#122-data-volume-privacy-and-memory) before enabling them on a metered, capped or shared connection.

### 12.1 Install with Bandwidth Tests

Add `--speedtest`. It works with both the piped and the local installer:

```sh
curl -fsSL https://raw.githubusercontent.com/mihakralj/vyview/main/scripts/install.sh | sudo bash -s -- --speedtest
```

The installer checks that the selected vyview supports `-speedtest` before it changes anything, adds `-speedtest` to `vyview.service` and raises the unit's `MemoryMax` ([§5.3](#53-systemd-units)). The boot hook carries the same options across image upgrades. Releases up to `v0.1.7` ran a separate `netspeed` binary instead; the installer removes that binary and its `/config/user-data` copy, and still accepts `--netspeed <path>` as a deprecated alias of `--speedtest`.

To run fewer providers or run less often:

```sh
curl -fsSL https://raw.githubusercontent.com/mihakralj/vyview/main/scripts/install.sh | sudo bash -s -- --speedtest --speedtest-providers ookla,fastly --speedtest-interval 6h
```

The first run starts five minutes after vyview starts, or as soon as a signed-in user opens **WAN → Vitals**, whichever comes first. Later runs follow the interval from the start of the first run. Every service restart, including an upgrade, schedules a new first run. Confirm the schedule in the log:

```sh
sudo journalctl -u vyview | grep 'WAN speed tests'
```

It prints `WAN speed tests: ookla,fast,fastly,cloudflare,mlab,waveform every 1h0m0s, first run in 5m0s`. Options are not saved: repeat `--speedtest` and the other options on every re-run of the installer, or the tests are disabled. To disable them, re-run the installer without `--speedtest`.

Running the binary by hand, the same options are `-speedtest`, `-speedtest-providers <list>` and `-speedtest-interval <dur>`. `-netspeed <path>` is accepted as a deprecated alias of `-speedtest`; vyview logs a warning and ignores the path.

### 12.2 Data Volume, Privacy and Memory

Each provider runs with the limits below and stops after `3m` at most. Volume grows with link speed; the estimates assume a `1 Gb/s` symmetric link.

| Provider | Service | Built-in limits | Data per run |
| --- | --- | --- | --- |
| `ookla` | Speedtest.net | `5 s` per direction, `128 MB` total | up to `128 MB` |
| `fast` | Fast.com | `400 MB` total | up to `400 MB` |
| `fastly` | Fastly speed test | payload size classes up to `25 MB` | about `340 MB` |
| `cloudflare` | speed.cloudflare.com | `1 GB` total, `90 s` | up to `1 GB` |
| `mlab` | M-Lab NDT7 | about `10 s` per direction | about `2.5 GB` |
| `waveform` | Waveform bufferbloat test | `2m`, `8 GiB` total | about `5 GB` (two `20 s` loaded phases) |

- With all six providers, one run moves about `9 GB` and keeps the link saturated for three to five minutes. At the default `1h` interval that is roughly `6.5 TB` per 30 days. Use `--speedtest-providers` and `--speedtest-interval` to stay within your plan; `ookla,fastly` every `6h` is under `2 GB` per day.
- Faster links move more. On a link that measured about `5 Gb/s`, one run moved about `20 GiB`: `mlab` took about `11 GiB`, and `waveform` reached its `8 GiB` cap and reported a failure.
- Other traffic on the link slows down during a run, and a busy link lowers the results.
- Results are measured from the router and can read low when the router's CPU, not the link, is the bottleneck.
- The router's public IP address is visible to every provider. **M-Lab publishes its raw measurement records, including the public IP address, indefinitely and without opt-out** ([M-Lab privacy policy](https://www.measurementlab.net/privacy/)). Leave `mlab` out of `--speedtest-providers` to avoid this. vyview never uploads results to the Fastly or Waveform result-sharing services. `fast`, `fastly` and `mlab` send the User-Agent `vyview/<version>`, and M-Lab also receives `client_name=vyview`; `cloudflare` and `waveform` send Go's default User-Agent, and `ookla` sends `ookla-cli/1.2.0.84 linux/<arch>`.
- The providers run one at a time inside the vyview process, so no other program is installed or started. With `--speedtest`, vyview sets a `96 MiB` Go soft memory limit unless `GOMEMLIMIT` is set, and the installer raises the unit's `MemoryMax` from `64M` to `192M`. A run with all six providers peaked at about `110 MB` on an arm64 router with a `1 Gb/s` link, during the `waveform` test, and at about `130 MB` on an amd64 router with a link of about `5 Gb/s`; memory returns to about `20 MB` afterwards. If the kernel stops vyview for exceeding `MemoryMax`, the whole dashboard restarts and the interrupted run is lost ([§11](#11-troubleshooting)).

### 12.3 Check the Results

Open **WAN → Vitals**. The **Download** and **Upload** cards show the medians of the latest run, and **Bandwidth by provider** lists each provider's download, upload, latency, data transferred, and result: complete, partial with the reason the provider stopped, or failed with its error. A partial result still counts toward the medians. The **Bandwidth history** chart plots one point per run.
