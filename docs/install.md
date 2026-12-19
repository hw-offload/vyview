# Installing vyview on VyOS

> Installs, verifies, upgrades and removes vyview on a VyOS router with [`scripts/install.sh`](../scripts/install.sh).

> **Status:** Live mode is experimental and not validated on every VyOS image; see the [Current Implementation Baseline](roadmap.md#2-current-implementation-baseline). If this guide and the script disagree, the script is authoritative.

---

## 1. Overview

The installer places one static binary on the router and runs it as three systemd services. VyOS's own `service https` (Nginx) terminates TLS and forwards dashboard traffic to the web service over a local UNIX socket. vyview opens no TCP listener of its own.

```mermaid
flowchart LR
    B[Browser] -->|HTTPS| N[VyOS service https<br/>Nginx]
    N -->|/run/vyview-web/web.sock| W[vyview.service<br/>-mode live]
    W -->|/run/vyview/probe.sock| P[vyview-probe.service<br/>-mode probe]
    D[vyview-podman.service<br/>-mode podman-export] -->|/run/vyview-podman/state.json| P
    D -->|GET only| S["/run/podman/podman.sock"]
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
| WAN vitals | The **WAN** page sends outbound HTTPS to `api.ipify.org`/`api6.ipify.org`, `4.ident.me`/`6.ident.me` or `ipv4.seeip.org`/`ipv6.seeip.org`, and one DNS query to each upstream resolver, when the page is opened and at most once a minute. |
| Bandwidth tests | On by default. Once an internet connection is detected, the web service runs five bandwidth providers every hour (`mlab` at most every six to nine hours); each full run saturates the WAN link for a few minutes and moves several GB. Turn them off with `--no-speedtest` or reduce them ([§12](#12-bandwidth-tests)). |
| Update check | The web service fetches `https://github.com/hw-offload/vyview/releases/latest/download/version.json` (redirected to GitHub's release download host) 15 seconds after start and then every 12 hours, and shows a `vX.Y.Z available` chip in the header when a newer release exists. The request carries only `User-Agent: vyview/<version>`. Nothing is downloaded or installed; upgrade with [§8](#8-upgrade). Turn it off with `--no-update-check`. |

Enable `service https` if it is not already enabled:

```sh
configure
set service https
commit
save
exit
```

To bind `service https` to a custom port, a specific LAN address, or a custom self-signed certificate, see [§14](#14-custom-port-and-self-signed-certificate).

---

## 3. Quick Install

> **Data use:** By default vyview runs bandwidth tests every hour once it detects an internet connection. Each full run saturates the WAN link for a few minutes and moves about `10 GB` on a `1 Gb/s` link, more on faster links. On a metered, capped or shared connection, add `--no-speedtest`, or reduce the tests ([§12](#12-bandwidth-tests)).

1. Sign in to the router over SSH or the console.
2. Run the installer. It downloads the latest release for the router's architecture:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/hw-offload/vyview/main/scripts/install.sh | sudo bash
   ```

   To install a specific release, pass its tag:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/hw-offload/vyview/main/scripts/install.sh | sudo bash -s -- --version v0.1.5
   ```

   To install without the bandwidth tests:

   ```sh
   curl -fsSL https://raw.githubusercontent.com/hw-offload/vyview/main/scripts/install.sh | sudo bash -s -- --no-speedtest
   ```

3. Wait for `[vyview] Installation complete! vyview-podman.service, vyview-probe.service and vyview.service are active.`
4. Open the dashboard ([§6](#6-open-the-dashboard-and-sign-in)).

If a step fails, the installer prints an `[vyview] ERROR:` or `[vyview] WARN:` line; see [§11](#11-troubleshooting).

---

## 4. Installer Options

Pass options after `bash -s --` when piping from `curl`, or after the script path when running a local copy. Print the built-in help with `--help`. It does not require root.

| Option | Environment variable | Default | Effect |
| --- | --- | --- | --- |
| `--version <tag>` | `VYVIEW_VERSION` | `latest` | Release tag to download, for example `v0.1.5`. |
| `--repo <owner/name>` | `VYVIEW_REPO` | `hw-offload/vyview` | GitHub repository to download releases from. |
| `--token <token>` | `GITHUB_TOKEN` | none | Download through the GitHub API with this token, for private repositories. Requires `python3`. |
| `--local <path>` | none | none | Install this binary instead of downloading one. It must be an ELF binary. |
| `--auth <mode>` | `VYVIEW_AUTH` | `vyos` | Authentication mode: `vyos`, `mtls`, or `off`. Passed to the binary as `-auth`. |
| `--interval <dur>` | `VYVIEW_INTERVAL` | `500ms` | Telemetry sample interval as a Go duration such as `500ms` or `1s`. Passed as `-interval`. |
| `--data-dir <path>` | none | auto-detected ([§5.2](#52-files-and-settings)) | Directory that holds `vyview.ring`. |
| `--no-speedtest` | `VYVIEW_SPEEDTEST=0` | off | Turn off the built-in scheduled bandwidth tests, which run by default ([§12](#12-bandwidth-tests)). Passed to the binary as `-speedtest=false`. |
| `--speedtest` | `VYVIEW_SPEEDTEST=1` | on | Run the bandwidth tests, as by default, but stop before any change if the selected release has none (`v0.1.8` and earlier). The last of `--speedtest` and `--no-speedtest` wins. |
| `--speedtest-providers <list>` | `VYVIEW_SPEEDTEST_PROVIDERS` | `ookla,fast,fastly,apple,mlab,cloudflare` | Comma-separated providers from `ookla,fast,fastly,apple,mlab,cloudflare,waveform`; `waveform` runs only when listed. Cannot be combined with `--no-speedtest`. |
| `--speedtest-interval <dur>` | `VYVIEW_SPEEDTEST_INTERVAL` | `1h` | Time between bandwidth runs as a Go duration such as `1h` or `6h`. Cannot be combined with `--no-speedtest`. |
| `--netspeed <path>` | `VYVIEW_NETSPEED` | none | Deprecated. `--netspeed` acts like `--speedtest` and ignores the path; `VYVIEW_NETSPEED` is ignored. Both print a warning. |
| `--no-update-check` | none | off | Do not poll GitHub for newer releases. Passed to the binary as `-update-url none`. The binary must support `-version`; older releases are refused. |
| `--no-persist` | none | off | Skip the `/config/user-data` copies and the image-upgrade boot hook ([§5.5](#55-image-upgrade-boot-hook)). |
| `--skip-nginx` | none | off | Leave the Nginx configuration untouched during install and uninstall. Publish `/run/vyview-web/web.sock` yourself. |
| `--uninstall` | none | none | Remove vyview ([§9](#9-uninstall)). |
| `--reset-data` | none | none | Clear retained history and install nothing ([§9.1](#91-clear-history)). Cannot be combined with `--uninstall`. |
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
3. Checks that the binary is for the router's architecture and, with `--no-update-check`, that it supports `-version`. Checks whether it has built-in bandwidth tests (`-speedtest`): a release without them (`v0.1.8` and earlier) is installed without bandwidth tests and a warning, unless `--speedtest`, `--speedtest-providers` or `--speedtest-interval` asked for them. Nothing on the router has changed yet if a check fails.
4. Creates the data directory, sets the sysctls, stops any running vyview services and installs the binary. It removes `/usr/local/lib/vyview/netspeed` if an earlier release installed it.
5. Writes, enables and starts both systemd units.
6. Wires Nginx unless `--skip-nginx` is given.
7. Installs the image-upgrade copies and boot hook unless `--no-persist` is given.
8. Exits with an error if either service is not active.

### 5.2 Files and Settings

| Path | Change |
| --- | --- |
| `/usr/local/bin/vyview` | Binary, mode `0755`. |
| `/etc/systemd/system/vyview-podman.service`, `/etc/systemd/system/vyview-probe.service`, `/etc/systemd/system/vyview.service` | Units, enabled and started ([§5.3](#53-systemd-units)). |
| Data directory | `--data-dir` if given. Otherwise the first match is used: `/usr/lib/live/mount/persistence/vyview`, then `/lib/live/mount/persistence/vyview`, then `/var/lib/vyview`. It is owned by the service account and group with mode `0750`, and holds `vyview.ring`. |
| `/etc/sysctl.d/90-vyview.conf` | Sets `net.netfilter.nf_conntrack_acct = 1`, also applied immediately. vyview does not change `net.ipv4.ping_group_range`; gateway ICMP goes through `vyview-probe` when the web service may not open a ping socket. |
| `/etc/nginx/snippets/vyview.conf` | Reverse-proxy locations ([§5.4](#54-nginx-integration)). |
| `/etc/nginx/sites-available/default`, `/usr/share/vyos/templates/https/nginx.default.j2` | Adds `include snippets/vyview.conf;` and enables HTTP/2. The template is backed up once as `nginx.default.j2.orig`. |
| `/config/user-data/vyview/vyview`, `/config/user-data/vyview/install.sh` | Copies of the binary and the installer for reinstalling after an image upgrade. A `netspeed` copy left there by an earlier release is removed. |
| `/config/scripts/vyos-postconfig-bootup.script` | Boot hook between `# BEGIN VYVIEW` and `# END VYVIEW`. The installer creates the script if it is missing. |

### 5.3 systemd Units

| Setting | `vyview-podman.service` | `vyview-probe.service` | `vyview.service` |
| --- | --- | --- | --- |
| User / group | `root` / `root` | `root` / service group | `vyos` (or `root`) / `vyattacfg` (or the account's primary group) |
| Supplementary groups | none | none | `adm`, `frrvty` and `systemd-journal`, where each exists |
| Command | `/usr/local/bin/vyview -mode podman-export -podman-state /run/vyview-podman/state.json` | `/usr/local/bin/vyview -mode probe -probe-sock /run/vyview/probe.sock` | `/usr/local/bin/vyview -mode live -unix /run/vyview-web/web.sock -interval <interval> -auth <mode> -data-path <data dir>/vyview.ring`, plus any `-speedtest-providers` and `-speedtest-interval`, `-speedtest=false` with `--no-speedtest`, and `-update-url none` with `--no-update-check` |
| Runtime directory | `/run/vyview-podman` (`0750`) | `/run/vyview` (`0750`) | `/run/vyview-web` (`0755`) |
| Capabilities | None | Bounding set `CAP_NET_ADMIN CAP_DAC_READ_SEARCH CAP_NET_RAW` | None (`CapabilityBoundingSet=` and `AmbientCapabilities=` are empty) |
| Network | `IPAddressDeny=any`; address family `AF_UNIX` | Address families `AF_UNIX AF_NETLINK AF_INET AF_INET6`; an nftables egress guard on the unit's cgroup (`/etc/vyview/probe-egress.nft`) admits only ICMP/ICMPv6 echo requests; `/v1/ping` targets only the default gateways and `1.1.1.1` | Address families `AF_UNIX AF_INET AF_INET6 AF_NETLINK` |
| Filesystem | `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes` | Same, plus `InaccessiblePaths=-/run/podman` | `ProtectSystem=strict`, `ProtectHome=yes`, `PrivateTmp=yes`, plus `ReadWritePaths=<data dir>` |
| Other | `NoNewPrivileges=yes`, `MemoryMax=32M`, `Restart=on-failure`; starts after `podman.socket`, before `vyview-probe.service` | `NoNewPrivileges=yes`, `MemoryMax=32M`, `Restart=on-failure`; starts after `podman.socket` and `vyview-podman.service`, before `vyview.service` | `NoNewPrivileges=yes`, `MemoryMax=256M` while bandwidth tests run (the default), `64M` with `--no-speedtest` or a release without them, `OOMPolicy=continue`, `Restart=on-failure`; starts after `network-online.target` and `vyview-probe.service` |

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
- To serve the dashboard on a custom port or with a custom self-signed certificate, see [§14](#14-custom-port-and-self-signed-certificate).

### 5.5 Image-Upgrade Boot Hook

`/usr/local/bin` and `/etc` belong to the running VyOS image, while `/config` survives image upgrades. When `/config/user-data` exists and `--no-persist` is not given, the installer saves the copies listed in [§5.2](#52-files-and-settings). It also adds a hook that runs at boot when `/usr/local/bin/vyview` is missing:

```sh
/config/user-data/vyview/install.sh --local /config/user-data/vyview/vyview --auth <mode> --interval <interval> [--no-speedtest | [--speedtest-providers <list>] [--speedtest-interval <dur>]] [--no-update-check] --no-persist
```

The hook writes its output to `/var/log/vyview-boot-install.log`. It reinstalls the binary, units, sysctls and Nginx wiring on the new image.

- The hook carries `--auth`, `--interval`, the bandwidth-test options and `--no-update-check` only. After an image upgrade, a `--data-dir` override is replaced by the auto-detected directory, and Nginx is wired even if `--skip-nginx` was used.
- The binary copy is refreshed on every run. When the installer runs from a file, it saves that file. When it is piped from `curl`, it has no file to copy, so it downloads `scripts/install.sh` from the `main` branch on every run. A copy saved by an older release may reject options the hook now passes, such as `--no-speedtest`, or predate default bandwidth tests and give vyview too little memory for them. The download is saved only if it parses and accepts the hook's options, including `--no-speedtest`. If the download fails, an existing copy that accepts them is kept; otherwise the installer warns that vyview will not be reinstalled after an image upgrade.

---

## 6. Open the Dashboard and Sign In

1. Browse to `https://<router-address>/` (or `https://<router-address>:<port>/` when using a custom port; see [§14](#14-custom-port-and-self-signed-certificate)), using an address on which `service https` listens. Expect a certificate warning if the router uses a self-signed certificate.
2. In `vyos` mode, vyview redirects unauthenticated browsers to `/login`.
3. Sign in with your operator or administrator account. The `vyview-probe` helper checks the password of the local account with `unix_chkpwd`. It accepts members of the `vyattacfg`, `vyattaop`, `sudo` or `adm` groups.
4. **Keep me signed in on this browser** is selected by default. Only a session token is remembered, not your password. The banner shows your username and a **Sign out** icon.
5. Sign in again after 12 hours idle, 7 days total, or a vyview service restart. Certificate-authenticated sessions show the certificate identity instead and have no password sign-out button.

Behind the proxy, password sign-in works only over HTTPS. After five failed attempts within a minute from one client address, further attempts are refused for up to a minute.

---

## 7. Verify the Installation

1. Check the services:

   ```sh
   sudo systemctl status vyview vyview-probe vyview-podman
   ```

2. Read the recent logs:

   ```sh
   sudo journalctl -u vyview -u vyview-probe -u vyview-podman -n 30
   ```

   Expect these lines:

   - `vyview-podman <version> read-only Podman snapshot: /run/vyview-podman/state.json every 10s`
   - `vyview-probe <version> read-only UNIX socket: /run/vyview/probe.sock`
   - `vyview <version>`
   - `update check: https://github.com/hw-offload/vyview/releases/latest/download/version.json every 12h`, or `update check disabled` with `--no-update-check`
   - `Persistent datastore: <path> (...)`
   - With empty bandwidth history: `WAN speed tests: ookla,fast,fastly,apple,mlab,cloudflare initial sweep now, 2m0s cooldown after each provider, then one every 1h0m0s; each run waits for an internet connection`. With retained bandwidth: `WAN speed tests: ookla,fast,fastly,apple,mlab,cloudflare in rotation, one every 1h0m0s, first at 14:00 UTC; each run waits for an internet connection`. With `--no-speedtest`: `WAN speed tests: off (-speedtest=false)`.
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

Re-run the installer with the same options you used to install. It stops the services, replaces the binary, rewrites the units and restarts them. The data directory and `vyview.ring` are kept.

```sh
# Latest release
curl -fsSL https://raw.githubusercontent.com/hw-offload/vyview/main/scripts/install.sh | sudo bash

# Specific release
curl -fsSL https://raw.githubusercontent.com/hw-offload/vyview/main/scripts/install.sh | sudo bash -s -- --version v0.1.5
```

The restart ends all sessions, so users must sign in again. VyOS image upgrades are handled by the boot hook ([§5.5](#55-image-upgrade-boot-hook)). They keep the vyview release that was installed and do not download a newer one.

Releases up to `v0.1.8` ran bandwidth tests only when asked. Upgrading such an install to a release with built-in bandwidth tests turns them on, hourly with the default providers, unless you pass `--no-speedtest` ([§12](#12-bandwidth-tests)).

---

## 9. Uninstall

Run the saved installer copy:

```sh
sudo bash /config/user-data/vyview/install.sh --uninstall
```

If the copy does not exist, for example after `--no-persist`, run the installer from GitHub instead:

```sh
curl -fsSL https://raw.githubusercontent.com/hw-offload/vyview/main/scripts/install.sh | sudo bash -s -- --uninstall
```

Uninstall removes:

- All three services, their unit files and `/usr/local/bin/vyview`, plus `/usr/local/lib/vyview/netspeed` if an earlier release installed it.
- `/etc/nginx/snippets/vyview.conf` and the `include` lines. Nginx is then reloaded if `nginx -t` passes. With `--skip-nginx`, the Nginx files are left untouched.
- The boot hook block.
- `/config/user-data/vyview`.
- `/etc/sysctl.d/90-vyview.conf`.

Uninstall keeps:

- **The data directory and `vyview.ring`.** Uninstall never deletes them. The uninstaller prints the preserved path. Pass the same `--data-dir` as at install so it reports the right one. Delete the directory manually if you no longer need the history, for example `sudo rm -rf /usr/lib/live/mount/persistence/vyview`.
- The HTTP/2 change in the Nginx files and the `nginx.default.j2.orig` backup.
- The running sysctl values until the next reboot.
- `/var/log/vyview-boot-install.log`.

### 9.1 Clear History

To start over with empty history while keeping vyview installed, run the saved installer copy with `--reset-data`. **Settings → History data** shows this command with the `--data-dir` of the running datastore filled in:

```sh
sudo bash /config/user-data/vyview/install.sh --reset-data --data-dir '/usr/lib/live/mount/persistence/vyview'
```

The installer then:

1. Stops `vyview.service` if it is running. The probe and Podman services keep running.
2. Renames `vyview.ring` to `vyview.ring.<UTC time>.bak` in the same directory, for example `vyview.ring.20260520T081500Z.bak`.
3. Starts `vyview.service` again if it was running. vyview creates an empty `vyview.ring` at the configured size.

It installs, downloads and reconfigures nothing. It stops with an error, changing nothing, if `vyview.ring` is missing from the directory or another process still holds it open, for example a vyview started by a unit other than `vyview.service`; the error names the PIDs. The installer copy exists only when vyview was installed by `install.sh` without `--no-persist`; otherwise Settings shows the manual steps instead: stop the service that runs vyview, rename `vyview.ring`, and start the service again. The reset clears every retained metric, not only bandwidth. With bandwidth tests on, the empty history starts the initial sweep, which moves several GB ([§12](#12-bandwidth-tests)). The backup still uses its full size on disk; delete it when you no longer need it, or restore it by stopping `vyview.service`, renaming it back to `vyview.ring` and starting the service.

The dashboard has no button for this. It stays read-only by design: no HTTP endpoint changes router state or vyview's data.

---

## 10. Build from Source and Install a Local Binary

1. Build the binaries on a development machine, from the repository root. With the pinned toolchain ([Project Tooling](../README.md#project-tooling)):

   ```sh
   mise exec -- npm ci --ignore-scripts
   mise exec -- make release-binaries
   ```

   This target writes `dist/vyview-linux-arm64`, `dist/vyview-linux-amd64` and `dist/SHA256SUMS`, stamped with the version from `git describe` (for example `v0.1.6+3-gabc1234`). Without npm, build one architecture with the matching line from the `release-binaries` target. The generated assets are already in the repository:

   ```sh
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -X github.com/hw-offload/vyview/internal/release.Version=<version>" -o dist/vyview-linux-amd64 ./cmd/vyview
   ```

   Use the release tag for `<version>`, or the tag plus SemVer build metadata such as `v0.1.6+local` for a modified tree. Do not pass raw `git describe` output: `v0.1.6-3-gabc1234` is a pre-release that ranks below `v0.1.6`, so the header would offer an update you already have. Without the `-X` setting the binary reports `dev` in the header and footer and never shows an update alert. To reproduce a published release, check out its tag and run `GOFLAGS=-buildvcs=false make -o css release-binaries VERSION=<tag>`. The binaries match the release's `SHA256SUMS`; without `-buildvcs=false`, Go stamps the Git revision into the binary and the digest differs. Each release binary also has a build-provenance attestation: `gh attestation verify vyview-linux-arm64 --repo hw-offload/vyview`.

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
| `WARN: One or more services failed to start. Check: sudo journalctl -u vyview -u vyview-probe -u vyview-podman -n 30` | Read the logs. `Exec format error` means the binary is for the wrong architecture. |
| Log line `vyview.ring fallback to live-only (<path>): <error>` | History is disabled; the dashboard runs live only. Check the data directory's ownership, free space and mount. |
| Sign-in page shows `Open the dashboard over HTTPS to sign in.` | Use `https://`, not `http://`. |
| `Invalid username or password.` with correct credentials | Check that the account belongs to `vyattacfg`, `vyattaop`, `sudo` or `adm`, and that `vyview-probe.service` is running. |
| `Too many failed login attempts. Try again in 1 minute.` | Wait one minute. |
| `Invalid --speedtest-providers: ...` / `Invalid --speedtest-interval: ...` | Use provider names from `ookla,fast,fastly,apple,mlab,cloudflare,waveform` separated by commas, and a Go duration such as `1h` ([§12](#12-bandwidth-tests)). |
| `--speedtest-providers and --speedtest-interval cannot be combined with --no-speedtest (VYVIEW_SPEEDTEST=0)` | Drop `--no-speedtest` (or `VYVIEW_SPEEDTEST=0`) to run a reduced set of tests, or drop the provider and interval options to turn the tests off. |
| `<path> is not a linux/<arch> binary (ELF machine <n>)` | The `--local` binary was built for another architecture. Use `vyview-linux-arm64` on `aarch64` and `vyview-linux-amd64` on `x86_64`. |
| `<path> has no -speedtest flag; built-in bandwidth tests need a newer vyview release than the one selected.` | The downloaded or `--local` vyview predates the built-in providers (`v0.1.8` and earlier ran a separate `netspeed` binary), and `--speedtest`, `--speedtest-providers`, `--speedtest-interval`, `--netspeed` or `VYVIEW_SPEEDTEST=1` asked for bandwidth tests. Use a newer `--version` or local build, or drop those options to install this release without them. |
| `WARN: <path> has no built-in bandwidth tests (releases up to v0.1.8); installing it without them.` | The selected release predates the built-in providers. It is installed with `MemoryMax=64M` and runs no bandwidth tests. Install a newer release to get them. |
| `WARN: --netspeed is deprecated and its path is ignored: ...` / `WARN: VYVIEW_NETSPEED is deprecated and ignored: ...` | The providers are built into vyview and run by default; drop `--netspeed <path>` and `VYVIEW_NETSPEED`. |
| `vyview.service` restarts during a bandwidth run, or the journal shows `oom-kill` for it | The unit exceeded `MemoryMax` and the kernel stopped the whole service, which `Restart=on-failure` then restarts; the interrupted run is lost and the next first run is scheduled. Confirm with `sudo journalctl -k \| grep -i oom`, then raise the limit with `sudo systemctl edit vyview` (`[Service]` and `MemoryMax=384M`) or drop `waveform` from `--speedtest-providers` ([§12.2](#122-data-volume-privacy-and-memory)). |
| Log line `speed tests disabled: unknown speed-test provider "<name>"` | vyview runs without bandwidth tests because `-speedtest-providers` has a misspelled entry. Re-run the installer with a valid `--speedtest-providers`. |
| **WAN** shows `Speed tests are turned off` | vyview runs with `-speedtest=false` (installed with `--no-speedtest`), `-speedtest-interval 0`, or an invalid provider list. The log line `WAN speed tests: off (...)` or `speed tests disabled: ...` from the last start names the reason. To turn the tests on, re-run the installer without `--no-speedtest` ([§12](#12-bandwidth-tests)). |
| **WAN** shows `First run at <time> UTC` | The tests are on and the first run has not started yet. With retained bandwidth it starts five minutes after the service starts, or as soon as **WAN** is opened, whichever comes first. Empty bandwidth history starts an immediate sweep once internet is reachable. |
| **WAN** shows `Waiting for an internet connection`, or the **WAN → Bandwidth** status line reads `waiting for an internet connection (<reason>)` | None of the selected providers' endpoints accepted a connection on port `443`, so no test runs. The reason is `DNS lookup failed`, `no route to the internet`, `connection timed out`, `connection refused` or `connection failed`, and the check repeats every minute; the cards keep the medians of the last run, if any. The log shows `WAN speed tests: waiting for an internet connection (<error>); checking every 1m0s`, then `WAN speed tests: internet connection detected` when an endpoint answers and the run starts. Check the WAN link, the default route, DNS, and firewall `output` rules. |
| `WARN: Could not refresh /config/user-data/vyview/install.sh; keeping the existing copy.` | The router could not download the current installer from GitHub. The saved copy still accepts the hook's options, so the boot hook works. Re-run the installer later to refresh it. |
| `WARN: Could not save a current install.sh in /config/user-data/vyview; vyview will not be reinstalled after an image upgrade. ...` | The download failed and the saved copy is missing or predates the options the hook passes. Download `install.sh`, then run it from the file (`sudo bash ./install.sh ...`) so that the installer saves itself ([§5.5](#55-image-upgrade-boot-hook)). |
| vyview is missing after a VyOS image upgrade | Read `/var/log/vyview-boot-install.log`. Confirm that `/config/user-data/vyview/` contains `vyview` and `install.sh`, and that the hook block exists in `/config/scripts/vyos-postconfig-bootup.script`. |

---

## 12. Bandwidth Tests

**WAN** shows scheduled download and upload measurements. By default, vyview runs `ookla`, `fast`, `fastly`, `apple`, `mlab` and `cloudflare` inside `vyview.service`. Empty history starts an initial sweep with two-minute cooldowns; afterward they rotate one provider each hour, on the hour (UTC), so each provider is tested about every six hours and tests never overlap. `mlab` runs at most every six to nine hours, at a random point in that window, because M-Lab's acceptable use policy allows automated clients at most four tests a day and its Locate service answers more frequent runs with HTTP `429`; the wait counts from its newest result kept in `vyview.ring`, so restarts do not reset it, and its **WAN → Bandwidth** *Next test* projects the first slot after that wait; until then its turn goes to the next provider in the rotation. `waveform` runs only when named in `--speedtest-providers`. **WAN → Bandwidth** shows each provider's result and history; the ring keeps the medians across providers and each provider's download, upload, ping, and jitter when measured. No helper binary is installed or executed. Tests run on the schedule. The one exception is the initial sweep on an empty ring: opening **WAN** before it starts it at once instead of waiting. With retained history the first run waits for the next full hour. Opening the page never adds or moves a run or bypasses a cooldown. With `--no-speedtest`, no bandwidth tests run and the WAN vitals cards read *Speed tests are turned off*.

> **Warning:** Bandwidth tests are on by default. They saturate the WAN link, and individual tests can transfer several gigabytes. The amount depends on provider, duration and link speed; the initial sweep runs every selected provider, separated by cooldowns. On a metered, capped or shared connection, install with `--no-speedtest` or reduce the tests ([§12.1](#121-turn-off-or-reduce-bandwidth-tests)), and read [§12.2](#122-data-volume-privacy-and-memory).

Each run waits for an internet connection. When a run is due, vyview opens a TCP connection to port `443` of the selected providers' own endpoints, in order, and closes it as soon as one answers; it sends no data, and each attempt gives up after `5 s`, `15 s` in total. If none answers, no provider runs: the WAN vitals cards read *Waiting for an internet connection* until the first run, the **Bandwidth** tab names the reason, and vyview checks again every minute. The run starts at the first check that succeeds, and the schedule continues from that run. While vyview is waiting, opening **WAN** does not start the first run early.

| Provider | Endpoint checked |
| --- | --- |
| `ookla` | `cli.speedtest.net:443` |
| `fast` | `api.fast.com:443` |
| `fastly` | `speed.edgecompute.app:443` |
| `cloudflare` | `speed.cloudflare.com:443` |
| `mlab` | `locate.measurementlab.net:443` |
| `waveform` | `latency-c0.waveform.com:443` |

### 12.1 Turn Off or Reduce Bandwidth Tests

To turn the tests off, add `--no-speedtest`. It works with both the piped and the local installer:

```sh
curl -fsSL https://raw.githubusercontent.com/hw-offload/vyview/main/scripts/install.sh | sudo bash -s -- --no-speedtest
```

The installer adds `-speedtest=false` to `vyview.service` and keeps the unit's `MemoryMax` at `64M` ([§5.3](#53-systemd-units)). To run fewer providers or run less often:

```sh
curl -fsSL https://raw.githubusercontent.com/hw-offload/vyview/main/scripts/install.sh | sudo bash -s -- --speedtest-providers ookla,fastly --speedtest-interval 6h
```

While tests run, the installer raises the unit's `MemoryMax` to `256M`. The boot hook carries the same options across image upgrades. Before it changes anything, the installer checks whether the selected vyview has built-in bandwidth tests. Releases up to `v0.1.8` do not: they ran a separate `netspeed` binary, which the installer removes together with its `/config/user-data` copy. Such a release is installed without bandwidth tests and a warning, unless `--speedtest`, `--speedtest-providers` or `--speedtest-interval` asked for them, which stops the install. `--netspeed <path>` is still accepted as a deprecated alias of `--speedtest`.

When the ring contains no bandwidth measurement, the first run starts immediately once an internet connection is detected. An initial sweep attempts `ookla`, `fast`, `fastly`, `apple`, `mlab`, then `cloudflare`, waiting two minutes after each provider finishes before starting the next. The table uses this order too; an explicit provider list keeps its selected order. A failed attempt advances to the next provider rather than retrying immediately. A **Run now** during the sweep counts as that provider's sweep run. Provider minimum intervals still apply. The rotation then starts at the first full hour that leaves at least the two-minute cooldown after the last initial attempt, and runs one provider per interval on that hourly grid. After a restart with retained bandwidth, the first run is at the next full hour. Manual runs never move a scheduled slot.

The switch before each provider on **WAN → Bandwidth** takes it out of, or back into, the scheduled tests without a restart; the hourly slots stay where they are. The switches are saved in `settings.json` beside `vyview.ring` (`speedtest.providers`), so they survive restarts and image upgrades; with `-data-path none` they last until vyview stops. They never change router configuration. Deleting `settings.json` turns every configured provider back on.

With retained bandwidth, the first run starts five minutes after vyview starts, or as soon as a signed-in user opens **WAN**, whichever comes first. A newly enabled provider with no retained measurement (such as `apple` after an upgrade) gets the first available slot before previously measured providers; existing history is not cleared. Regular runs follow the interval from the start of the previous run. Every service restart, including an upgrade, schedules a new first run; until it completes, the pages show the last results kept in `vyview.ring`, and the log reads `WAN speed tests: restored <n> earlier runs from the ring`. When the ring is unavailable (`vyview.ring fallback to live-only`) or vyview runs with `-data-path none`, nothing persists across restarts, so each startup performs the initial sweep again. Confirm the schedule in the log:

```sh
sudo journalctl -u vyview | grep 'WAN speed tests'
```

With empty bandwidth history it prints `WAN speed tests: ookla,fast,fastly,apple,mlab,cloudflare initial sweep now, 2m0s cooldown after each provider, then one every 1h0m0s; each run waits for an internet connection`. After the sweep it logs `WAN speed tests: initial sweep finished; one every 1h0m0s from 15:00 UTC`. With retained bandwidth it prints `WAN speed tests: ookla,fast,fastly,apple,mlab,cloudflare in rotation, one every 1h0m0s, first at 14:00 UTC; each run waits for an internet connection`, or `WAN speed tests: off (-speedtest=false)` with `--no-speedtest`. When the internet check starts failing, it logs `WAN speed tests: waiting for an internet connection (<error>); checking every 1m0s` once, and `WAN speed tests: internet connection detected` when an endpoint answers again. Every run logs `WAN speed tests: scheduled <provider> run started` (or `on-demand <provider> run started`) and then its outcome, for example `WAN speed tests: fastly run complete: 4.91 Gbit/s down, 4.80 Gbit/s up, 2.9 ms` or `WAN speed tests: cloudflare run failed: <reason>`. A failed run keeps no bandwidth history, so the chart shows a gap for its hour and this line is its only record.

Options are not saved: repeat `--no-speedtest`, or the provider and interval options, on every re-run of the installer, including upgrades. A re-run without them restores hourly tests with the default providers.

Running the binary by hand, bandwidth tests are on unless `-speedtest=false` or `-speedtest-interval 0` is given, and `-speedtest-providers <list>` and `-speedtest-interval <dur>` select the providers and the interval. `-netspeed <path>` is deprecated and ignored; vyview logs a warning.

### 12.2 Data Volume, Privacy and Memory

Each provider runs with the limits below and stops after `3m` at most. Volume grows with link speed; the estimates assume a `1 Gb/s` symmetric link.

| Provider | Service | Built-in limits | Data per run |
| --- | --- | --- | --- |
| `ookla` | Speedtest.net | server test duration (`15 s`) or earlier stable stop per direction, `9.4 GB` per direction | about `2 GB` |
| `fast` | Fast.com | download, unloaded latency, then upload, `5` to `30 s` per direction | about `2 GB` |
| `fastly` | Fastly speed test | eight separate connections, repeated requests of up to `100 MB` down and `50 MB` up, `10 s` per direction plus final acknowledgment drain | about `2.5 GB` at `1 Gb/s`, plus the drain |
| `cloudflare` | speed.cloudflare.com | eight HTTP/1.1 connections, six-second download and upload windows, adaptive `1`, `10` or `25 MB` requests, `90 s` run limit; `16 GB` payload reservation cap | link- and RTT-dependent, capped at `16 GB` of reserved payload |
| `mlab` | M-Lab NDT7 | about `10 s` per direction, at most every `6` to `9 h` | about `2.5 GB` |
| `apple` | Apple's networkQuality service, mensura.cdn-apple.com | sequential download/upload, adaptive separate HTTP/2 connections (up to `16`), up to `15 s` per direction | up to about `3.75 GB` at `1 Gb/s`, plus probes |
| `waveform` (opt-in) | Waveform bufferbloat test, transfers to speed.cloudflare.com | `2m` | about `5 GB` (two `20 s` loaded phases) |

- Data volume depends on provider, run duration and link rate; Apple's two `15 s` directions alone can move about `3.75 GB` per run at `1 Gb/s`, or `18.75 GB` at `5 Gb/s`. A default rotation includes this additional provider, not an additional simultaneous test. The initial empty-history sweep concentrates traffic into the first several minutes, separated by the two-minute cooldowns. Use `--no-speedtest`, or `--speedtest-providers` and `--speedtest-interval`, to choose a schedule that fits your plan. Cloudflare's `16 GB` payload reservation cap applies per run, not per day.
- Faster links move more. On a link that measured about `5 Gb/s`, `ookla` moved `8 GB` in `19 s`, `fast` `8 GB` in `19 s`, Fastly's sustained tests moved roughly `11` to `13 GB`, and `mlab` about `11 GB` in `20 s`.
- `fastly` measures sustained aggregate goodput rather than the HowFastly small-file P90 profile. Eight independent connections load download, then upload, for `10 s` each. Requests start at `100 KB` and adapt toward one second of each connection's observed throughput, growing at most fourfold per request and staying within the service's payload limits, so slow links do not start with a `100 MB` request. Only complete, length-validated downloads and acknowledged uploads finished inside the shared `10 s` window contribute to throughput. The denominator includes connection setup and request gaps. In-flight requests then drain, but their late bytes are not credited and the drain does not extend the denominator into a mostly-idle tail. The transferred-byte counter includes that drain. This is a conservative application-goodput measurement: in-flight payload at the window boundary is excluded, per-stream rates are not added and interval peaks are not reported as capacity. Each connection has a `4 MiB` HTTP/2 receive window, bounding aggregate receive credit to `32 MiB`. Idle latency and jitter are measured before the load. A refused or failed transfer cancels the other workers without retries.
- `cloudflare` measures aggregate goodput with eight HTTP/1.1 connections for a six-second window in each direction. Requests adapt among `1`, `10` and `25 MB`; the run's payload reservations are capped at `16 GB`. A run refused with HTTP `429` is shown as failed with `rate_limited`: its warm-up rates do not enter bandwidth history or medians. Raw diagnostic samples and transferred-byte counters remain available, and earlier saved history is unchanged. The `Retry-After` deadline holds `cloudflare`, and `waveform`, which shares that server, out of scheduled and *Run now* tests until it passes, while the other providers keep their turns; the measurement does not continue through larger request sizes to escape a refusal. Valid results can still differ from other capacity tests because of request size, RTT and provider constraints.
- `mlab` uses one stream per direction, and the M-Lab site that Locate picks sets its ceiling; some sites stop near `500 Mb/s`.
- `apple` follows the [networkQuality service contract](https://github.com/network-quality/server/blob/main/SERVER_SPEC.md): TLS 1.3, HTTP/2, identity encoding and separate adaptive load connections. It measures idle latency, then download and upload separately, with small self/foreign probes under load. A run that reaches its direction limit before stability is established is marked `partial` / `not_stable`, not complete; its measured bandwidth remains available. Apple does not currently report jitter in the dashboard.
- `waveform` sends all its transfers to speed.cloudflare.com on six streams. The Waveform web page spreads twelve streams over speed.cloudflare.com and `ping-cf-<n>.waveform.com`, but those hosts answer non-browser clients with a bot challenge, which vyview does not bypass. On the `5 Gb/s` link, speed.cloudflare.com answered HTTP `429` after about `7.9 GiB`, so `waveform` failed with `downlink phase: rate_limited`. Large downloads from that address then stayed refused for about an hour (`Retry-After: 3530`), holding `cloudflare` and `waveform` for that hour. For that reason `waveform` is not a default provider; name it in `--speedtest-providers` only on slower links.
- Other traffic on the link slows down during a run, and a busy link lowers the results.
- Results are measured from the router and can read low when the router's CPU, not the link, is the bottleneck.
- The router's public IP address is visible to every provider. **M-Lab publishes its raw measurement records, including the public IP address, indefinitely and without opt-out** ([M-Lab privacy policy](https://www.measurementlab.net/privacy/)). Leave `mlab` out of `--speedtest-providers` to avoid this. vyview never uploads results to the Fastly or Waveform result-sharing services. `fast`, `fastly`, `apple` and `mlab` send the User-Agent `vyview/<version>`, and M-Lab also receives `client_name=vyview`; `cloudflare` and `waveform` send Go's default User-Agent, and `ookla` sends `ookla-cli/1.2.0.84 linux/<arch>`.
- The providers run one at a time inside the vyview process, so no other program is installed or started. While bandwidth tests are on, vyview sets a `96 MiB` Go soft memory limit unless `GOMEMLIMIT` is set, and the installer sets the unit's `MemoryMax` to `256M` instead of `64M`. Measured as cgroup memory (`memory.peak`, which also counts page cache and kernel socket buffers), runs before Apple was enabled peaked at about `110 MiB` on an arm64 router with a `1 Gb/s` link, during the `waveform` test, and at `169` to `180 MiB` on an amd64 router with a link of about `5 Gb/s`; memory falls back to about `15` to `25 MiB` within a few minutes. Apple was separately validated on amd64 under the `256M` hard limit and `96 MiB` Go soft limit: about `93 MiB` peak process RSS while measuring `5.34 Gb/s` down and `4.53 Gb/s` up. Process RSS excludes the additional cgroup charges above. If the kernel stops vyview for exceeding `MemoryMax`, the whole dashboard restarts and the interrupted run is lost ([§11](#11-troubleshooting)).

### 12.3 Check the Results

Open **WAN**: the **Download** and **Upload** cards show the medians of the latest run, or of the last stored run after a restart. Open **WAN → Bandwidth** for each provider's download, upload, ping, jitter, data transferred, and result (complete, partial with the reason the provider stopped, or failed with its error), with a history chart of the provider's earlier runs, the time of its last test, and a countdown to its next one. A partial result still counts toward the medians.

## 13. AI Diagnostics Account Sign-In

ChatGPT account sign-in on **AI Diagnostics** works without extra setup once the dashboard uses `--auth vyos` or `--auth mtls`. The installer does not set these binary flags; add them to the `-mode live` command with `sudo systemctl edit vyview` if needed:

| Binary flag | Default | Effect |
| --- | --- | --- |
| `-ai-accounts` | `true` | Allow provider account sign-in. `-ai-accounts=false` leaves only API keys. |
| `-ai-gemini-oauth-client <path>` | none | Google Cloud OAuth client JSON of type *Desktop app* (`{"installed":{...}}`). Enables **Sign in with Google** together with `-ai-gemini-project`. |
| `-ai-gemini-project <id>` | none | Google Cloud project ID that pays for Gemini requests. |

Keep the client JSON readable only by the vyview user. See the [page contract](ui/pages/19-ai-diagnostics.md#implemented-account-sign-in) for the sign-in flow.

---

## 14. Custom Port and Self-Signed Certificate

vyview does not terminate TLS or open a public TCP listener itself. In a router install, `vyview.service` listens only on `/run/vyview-web/web.sock`, and VyOS `service https` (Nginx) handles the listening IP, port, and TLS certificate. Configuring both in VyOS keeps them in `/config/config.boot` so they survive commits and image upgrades.

1. **Self-signed certificate:** If no certificate is configured under `service https`, VyOS generates and uses a self-signed certificate automatically. To create your own named self-signed certificate in VyOS PKI (for example, with custom subject/SANs), run in operational mode:

   ```sh
   generate pki certificate self-signed install vyview-cert
   ```

2. **Port, listen address, and certificate:** In configuration mode, set your chosen port, restrict listening to a LAN or management address, and attach the certificate:

   ```sh
   configure
   set service https port 8443
   set service https listen-address <router-lan-ip>
   set service https certificates certificate vyview-cert   # omit to use VyOS's default self-signed cert
   # Optional: restrict allowed client subnets
   set service https allow-client address <lan-subnet-cidr>
   commit
   save
   exit
   ```

   If your router enforces a `local` or input firewall policy, allow TCP `8443` from your LAN or management subnet and keep it blocked from WAN.

3. **Install or keep vyview:** No extra installer options are required. Because `scripts/install.sh` adds `include snippets/vyview.conf;` to `/usr/share/vyos/templates/https/nginx.default.j2`, subsequent `service https` commits regenerate Nginx's configuration while keeping vyview wired in. The snippet forwards `Host $http_host` and `X-Forwarded-Proto $scheme`, so non-443 ports and HTTPS login redirects work without changes.

4. **Verify:** Open `https://<router-lan-ip>:8443/` in a browser (accepting the self-signed certificate warning), or check from a LAN host:

   ```sh
   curl -k -s -o /dev/null -w '%{http_code}\n' https://<router-lan-ip>:8443/login
   ```
