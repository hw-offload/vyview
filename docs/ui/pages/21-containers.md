# Containers

> **Navigation:** `container › containers` · **Primary Question:** *"Are my containers running, healthy, and wired to the right networks and ports?"* · **Route:** `/containers`

The live preview shows Podman containers, their networks and published ports. The `container` root appears only when the saved configuration has a `container` branch or Podman reports at least one container. The [target navigation catalogue](../information-architecture.md#target-navigation-catalogue) also names `container › images`, `container › networks` and `container › interfaces`, and per-container logs belong on a container page; those are targets.

---

## Layout & Key Views

- **Summary cards:** Running (`running / total`; warning when any container is not running), Health checks (failing count, `n of n passing`, or *None defined* when no container defines a health check), Exited with error (non-zero exit codes; critical), and CPU · memory (sum over running containers). No containers means no cards. CPU · memory appears only when Podman reports stats and a container runs.
- **Container map:** Server-rendered SVG in three fixed columns: router interface → Podman network → container.
  - **Router interface:** `pod-<network>` with its gateway for a bridge network, or the parent interface for a macvlan network.
  - **Network:** Name, first prefix and driver. Networks that no container uses and the saved configuration does not define, such as Podman's own default `podman` network, are omitted.
  - **Container:** Status icon and text, first IPv4 address, and published ports. Host-network containers link to a *host network* node with a dashed line. Each container links to its record details.
- **Records:** Name, status, image, state, uptime, CPU, memory, network attachments with addresses, and published ports (`8080/tcp → 80` when the container port differs). CPU and Memory columns appear only when Podman reports stats. State is Podman's status text, or *Up …* / *Exited (n) … ago* derived from the start and exit times when Podman leaves it empty.

```mermaid
flowchart LR
    R["Router interface<br/>pod-services · 172.16.10.1"] --> N["Podman network<br/>services · 172.16.10.0/24"]
    N --> C1["adguard · 172.16.10.2 · 53/udp"]
    N --> C2["unifi · 172.16.10.3 · 8443/tcp"]
    H["host network"] -.-> C3["node-exporter"]
```

---

## Data Sources & Cadence

- **Podman (`10 s` cache):** The live page requests `GET /v1/containers` from `vyview-probe`, which serves the snapshot `vyview-podman` writes every `10 s` from allowlisted Libpod `GET` endpoints on `/run/podman/podman.sock`; the probe itself cannot reach the socket (see [Services](08-services.md#data-sources--cadence)). The Services page reuses the same cached snapshot.
- **Saved configuration:** When the probe or Podman does not answer, the page lists `container name` and `container network` entries from the saved configuration with *Configured* status. It does not infer a running state.

---

## UX & Consistency Constraints

- No lifecycle controls: no start, stop, restart, exec, pull, prune or remove.
- Environment variables, commands, labels, mounts and health-check output are never collected.
- Container counts agree with the Services page; container networks agree with their `pod-<network>` interfaces.
- Status uses icon shape and text, not color alone.
