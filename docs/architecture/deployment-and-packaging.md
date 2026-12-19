# Deployment, Packaging & Operations

> Covers packaging paths onto VyOS routers, the proposed native VyOS CLI config tree, RBAC alignment, hardened systemd units, storage path configuration, and boot sequencing.

> **Status:** Deployment guidance and target configuration. The installer exists, but the proposed upstream `service dashboard` node is illustrative and not an accepted VyOS interface. Validate platform-specific paths, permissions, and service behavior against each supported image before release.

---

## 1. Packaging Sequence

| Option | Approach | Trade-Offs & Rollout Stage |
| --- | --- | --- |
| **(a) Custom `.deb` in VyOS image** | Ship `/usr/local/bin/vyview`, systemd units (`vyview.service`, `vyview-probe.service`), and default config inside custom LS1046A / x86 VyOS images, **disabled by default**. | **Start here (v0.1–v0.2).** Cleanest host integration, zero container socket friction, survives image builds natively. |
| **(b) VyOS Podman container** | Run vyview inside `set container` with read-only host mounts and separate probe privileges. | Complicates direct netlink, D-Bus, and control-socket access; secondary option only. |
| **(c) Upstream `service dashboard` config node** | Native VyOS XML interface definition + conf-mode script generating `/run/vyview/vyview.toml` and managing systemd units. | **Propose upstream after v0.2 stabilizes** and real-world LS1046A/x86 deployments prove the contract. |

*Boot persistence before Option (c) lands:* Persist the binary and units via custom `.deb` packaging in the image build (`vyos-ls1046a-build`) or via `/config/user-data/` + `/config/scripts/vyos-postconfig-bootup.script`.

---

## 2. VyOS `service https` Integration (Reverse Proxy over UNIX Socket)

vyview integrates directly behind VyOS's built-in `service https` (Nginx) over a local UNIX domain socket (`/run/vyview-web/web.sock`), eliminating port conflicts and duplicate TLS/ACL management:

- **Zero capabilities on `vyview-web`:** `vyview` listens only on `/run/vyview-web/web.sock` (`-unix /run/vyview-web/web.sock`), needing neither `CAP_NET_BIND_SERVICE` nor its own TLS listener.
- **Inherited VyOS security controls:** Nginx terminates TLS (VyOS PKI certs), optional mTLS (`X-Client-Verify` / `X-Client-DN`), `allow-client` IP ACLs, VRF binding, and `enable-http-redirect` (`80 → 443`).
- **Zero conflict with `vyos-http-api`:** VyOS's existing `location ~ ^/(mcp|retrieve|configure|show|graphql|docs|...)` continues routing to `http://unix:/run/api.sock`; `location /` proxies all vyview UI, `/api/series`, and SSE `/events` traffic to `http://unix:/run/vyview-web/web.sock` with `proxy_buffering off` and HTTP/1.1 keepalive.

```nginx
    location / {
        proxy_pass http://unix:/run/vyview-web/web.sock;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
    }
```

### Proposed VyOS CLI & RBAC Sketch (Option c)

Illustrative configuration tree (not yet an accepted upstream VyOS interface):

```text
set service dashboard listen-address 192.168.10.1
set service dashboard listen-address fd00:10::1
set service dashboard port 8443
set service dashboard vrf mgmt
set service dashboard certificate vyview-cert
set service dashboard authentication mode pam
set service dashboard authentication allow-group vyattaop
set service dashboard retention profile lean
set service dashboard retention max-age 90d
set service dashboard retention path /usr/lib/live/mount/persistence/vyview
set service dashboard retention snapshot-path /mnt/usb/vyview-backup.ring
set service dashboard startup-delay 5s
set service dashboard privacy per-client aggregate
set service dashboard modules ask2
```

### VyOS RBAC Alignment (`operator-group`)
When defining a read-only operator account for vyview (especially for remote/off-router polling):

```text
set system login operator-group vyview-ro command-policy allow 'show'
```

Remote installs pair this operator group with a dedicated **SSH public-key-only** `vyview` user (keys generated and verified on first run; no password auth). See [System Architecture §8](system-architecture.md#8-local-on-router-vs-remote-off-router-deployment-differences) for full Local vs. Remote differences.

---

## 3. Router OS Prerequisites

1. **Conntrack accounting:** `sysctl net.netfilter.nf_conntrack_acct=1` (needed for per-client byte/packet rollups).
2. **ICMP probes without a sysctl change:** The installer does not touch `net.ipv4.ping_group_range`. The web service first tries an unprivileged ICMP datagram socket. When the kernel refuses it, the service asks `vyview-probe` over `GET /v1/ping`, and the probe sends raw ICMP echoes with `CAP_NET_RAW`. The probe accepts only the kernel's current default gateways and the fixed upstream anchor `1.1.1.1` as targets, at most 5 echoes per request and one request per target every `2 s`. `IPAddressDeny=any` would also drop raw ICMP, so the probe unit instead loads `/etc/vyview/probe-egress.nft` before it starts: an nftables output rule matched on the unit's own cgroup (`socket cgroupv2 ... "system.slice/vyview-probe.service"`) lets the probe send only ICMP and ICMPv6 echo requests (at most 20 per second) and drops all other IP traffic from it, including TCP, UDP and hand-built raw packets. The rule is reloaded on every start because a restart creates a new cgroup, a failed load keeps the unit from starting, and the table is removed when the unit stops. The target allowlist in code narrows the destinations further.
3. **Service identities & supplementary groups:** The current installer runs the web service as `vyos` (falling back to `root`) and the probe helper as `root`; it adds `adm`, `frrvty`, and `systemd-journal` only when those groups exist. The probe unit is bounded to `CAP_NET_ADMIN`, `CAP_DAC_READ_SEARCH` and `CAP_NET_RAW` and cannot reach `/run/podman`. `vyview-podman.service` runs as root with an empty capability set and is the only vyview unit that opens the Podman API socket. These defaults do not guarantee access to every target source: validate each socket and file permission on supported images, and report unavailable data rather than broadening privileges or invoking VyOS op-mode wrappers.
4. **Persistent storage target:** Store `vyview.ring` directly on VyOS's underlying physical persistence mount at `/usr/lib/live/mount/persistence/vyview/vyview.ring` (auto-detecting `/lib/live/mount/persistence/vyview/` on older VyOS layouts) — outside both the per-image OverlayFS and `/config` — so history survives every `add system image` upgrade with zero extra partitioning and without bloating `/config` backups. External USB drives are supported via `--data-path /mnt/usb/vyview.ring`. If `/config/user-data/vyview` is chosen instead, restrict to the `compact` profile because VyOS copies `/config` on every upgrade and includes it in backups.
5. **Boot ordering:** The current installer orders `vyview-podman.service` after `podman.socket`, `vyview-probe.service` after `podman.socket` and `vyview-podman.service`, and `vyview.service` after `network-online.target` and `vyview-probe.service`; it does not add `vyos-router.service` ordering or a startup delay. Validate startup on supported images before adding further dependencies.

---

## 4. Hardened systemd Units

The installer-generated units are authoritative. This abbreviated example matches their service names, commands, and privilege split; the live account/group and data directory vary by host. It shows the default install, whose bandwidth tests need `MemoryMax=256M`; with `--no-speedtest` the installer adds `-speedtest=false` and sets `MemoryMax=64M` ([Installation Guide §5.3](../install.md#53-systemd-units)).

```ini
# /etc/systemd/system/vyview.service
[Unit]
Description=vyview read-only VyOS telemetry dashboard
After=network-online.target vyview-probe.service
Wants=network-online.target vyview-probe.service

[Service]
User=vyos
Group=vyattacfg
RuntimeDirectory=vyview-web
RuntimeDirectoryMode=0755
ExecStart=/usr/local/bin/vyview -mode live -unix /run/vyview-web/web.sock -interval 500ms -auth vyos -data-path /usr/lib/live/mount/persistence/vyview/vyview.ring
SyslogIdentifier=vyview
Restart=on-failure
RestartSec=3s
AmbientCapabilities=
CapabilityBoundingSet=
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=/usr/lib/live/mount/persistence/vyview
MemoryMax=256M
OOMPolicy=continue

# /etc/systemd/system/vyview-probe.service
[Unit]
Description=vyview privileged read-only probe helper
After=podman.socket vyview-podman.service
Wants=vyview-podman.service
Before=vyview.service

[Service]
User=root
Group=vyattacfg
RuntimeDirectory=vyview
RuntimeDirectoryMode=0750
ExecStartPre=+/usr/sbin/nft -f /etc/vyview/probe-egress.nft
ExecStart=/usr/local/bin/vyview -mode probe -probe-sock /run/vyview/probe.sock
ExecStopPost=+-/usr/sbin/nft delete table inet vyview_probe_egress
SyslogIdentifier=vyview
Restart=on-failure
RestartSec=2s
RestrictAddressFamilies=AF_UNIX AF_NETLINK AF_INET AF_INET6
CapabilityBoundingSet=CAP_NET_ADMIN CAP_DAC_READ_SEARCH CAP_NET_RAW
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
InaccessiblePaths=-/run/podman
MemoryMax=32M

# /etc/systemd/system/vyview-podman.service
[Unit]
Description=vyview read-only Podman snapshot writer for vyview-probe
After=podman.socket
Before=vyview-probe.service

[Service]
User=root
Group=root
RuntimeDirectory=vyview-podman
RuntimeDirectoryMode=0750
ExecStart=/usr/local/bin/vyview -mode podman-export -podman-state /run/vyview-podman/state.json
SyslogIdentifier=vyview
Restart=on-failure
RestartSec=2s
IPAddressDeny=any
RestrictAddressFamilies=AF_UNIX
AmbientCapabilities=
CapabilityBoundingSet=
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
MemoryMax=32M
```

---

## 5. Build, Release & Upgrade Hygiene

- **Cross-compilation:** `CGO_ENABLED=0 GOOS=linux GOARCH=arm64` (and `amd64`) `go build -trimpath -ldflags='-s -w -X github.com/hw-offload/vyview/internal/release.Version=<version>'`. `make release-binaries` stamps `VERSION`: the tag on a tagged commit, otherwise `git describe` as SemVer build metadata (`v0.1.6+3-gabc1234`, `+dirty`), or `dev` without Git history. `vyview -version` prints it, and the live footer and header show it.
- **Reproducible supply chain:** Pin Go and Node versions in `mise.toml`, lock dependencies in `go.sum` and `package-lock.json`, publish SHA-256 checksums (`SHA256SUMS`) and CycloneDX SBOMs (`dist/`).
- **Releases:** Write the notes in `docs/releases/<tag>.md` (its first `# ` heading becomes the release title), then push an annotated `vMAJOR.MINOR.PATCH[-PRERELEASE]` tag that points at a commit on `main`. [`.github/workflows/release.yml`](../../.github/workflows/release.yml) checks that generated assets match the tag, runs `go vet`, `go test`, `govulncheck` and the browser tests, builds both binaries with `GOFLAGS=-buildvcs=false make -o css release-binaries VERSION=<tag>`, attests their provenance, runs each on a native `x86_64` or `aarch64` runner (checking that `-version` and the page header report the tag), and publishes them with `SHA256SUMS`, SBOMs, `LICENSE`, `NOTICE` and the `version.json` update feed. It appends verification steps and checksums to the notes, falls back to generated notes when the file is missing, marks tags with a `-suffix` as pre-releases, refuses to replace an existing release, and, for full releases, waits until `releases/latest/download/version.json` reports the new tag. Re-run a failed release with **Run workflow** and the tag name.
- **Release announcements:** The `notify` job of `release.yml` calls [`.github/workflows/discord.yml`](../../.github/workflows/discord.yml) after every run, whatever its outcome. A published release posts a release embed to Discord channel `1581915864914206840`: version, Stable or Pre-release, highlights (the `###` headings of the notes' "What's new" section), the `install.sh --version <tag>` command and links to the notes, install guide and repository. Failed, cancelled or unpublished runs post a compact embed with a link to the run to the CI channel `1519025519327318239`. The bot token comes from the `DISCORD_BOT_KEY` repository secret. Without it, the job warns and posts nothing.
- **Update feed and check:** `version.json` follows the VyOS rolling-release `version.json` shape, plus per-architecture assets:
  ```json
  [{"version": "v0.1.7", "url": "https://github.com/hw-offload/vyview/releases/tag/v0.1.7",
    "timestamp": "2026-12-14T09:00:00Z",
    "assets": {"linux-amd64": {"url": "…/download/v0.1.7/vyview-linux-amd64", "sha256": "…"},
               "linux-arm64": {"url": "…/download/v0.1.7/vyview-linux-arm64", "sha256": "…"}}}]
  ```
  Pre-releases never become `latest`, so the feed tracks full releases only. The live web process fetches `-update-url` (default `https://github.com/hw-offload/vyview/releases/latest/download/version.json`) 15 s after start, then every 12 h; failures retry after 1 min, doubling to 1 h. The fetch needs HTTPS (plain HTTP only to loopback, for tests), allows five redirects under the same rule, reads at most 64 KiB, and sends `User-Agent: vyview/<version>` with no other router data. `[0].version` must be an exact `vMAJOR.MINOR.PATCH[-PRE][+BUILD]` tag and `[0].url` an HTTPS link. The header reports an update only when that tag is newer by SemVer than the running build; build metadata is ignored and `dev` builds never alert. A failed check keeps the last good result, logs once, and is named in the version chip's tooltip. `-update-url none` disables the check (installer: `--no-update-check`). vyview does not download or install anything; upgrades stay with the installer.
- **Schema upgrades:** Ring headers carry `format_version`. On a version bump, vyview initializes `vyview.vN.ring` and mounts the previous file read-only until expiry.
- **Service lifetime:** Neither installed services nor live preview services have a runtime deadline. Transient preview units do not survive a reboot; use the [installer](../install.md) for a boot-persistent deployment.
