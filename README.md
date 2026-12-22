<div align="center">

<img src="internal/web/static/svg/favicon.svg" width="72" height="72" alt="AmneziaWG Panel logo">

<h1>AmneziaWG Panel</h1>

<p><strong>Clients, configs, limits, and monitoring for AmneziaWG — in one self-hosted container.</strong></p>

<p><sub>Web control panel for the official AmneziaWG runtime · RU / EN UI · MIT code / GPL components</sub></p>

<p>
  <img alt="Go 1.26" src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&amp;logoColor=white">
  <img alt="Docker" src="https://img.shields.io/badge/Docker-ready-2496ED?logo=docker&amp;logoColor=white">
  <img alt="AmneziaWG 3.x" src="https://img.shields.io/badge/AmneziaWG-3.x-6366f1">
  <img alt="UI RU / EN" src="https://img.shields.io/badge/UI-RU%20%2F%20EN-8b5cf6">
  <a href="#license"><img alt="License: MIT for original code; GPL components" src="https://img.shields.io/badge/license-MIT%20%2B%20GPL%20components-0f172a"></a>
</p>

<p>
  <a href="#why-this-exists">Why</a> ·
  <a href="#features">Features</a> ·
  <a href="#screenshots">Screenshots</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#security">Security</a> ·
  <a href="#documentation">Docs</a> ·
  <a href="#development">Development</a>
</p>

</div>

## Why this exists

AmneziaWG is a WireGuard-derived VPN protocol. Running it is easy; the everyday work around it — clients, keys, configs, quotas, server changes, monitoring, and backups — is usually scattered across shell commands and files.

This panel puts that work in one place. It runs the official AmneziaWG runtime in the same container, keeps state in a mounted data directory, and exposes the parts of the server you actually change through a browser UI.

- **One container.** Panel and VPN runtime together; client data, settings, and configs survive container recreation through `./amnezia-data`.
- **Full lifecycle.** Create a client → export a config → set rate/quota limits → watch live traffic → restore from a backup.
- **Safer server changes.** Basic and advanced AWG parameters are validated before they are applied; failed applies are rolled back.

## Features

| Area | What it gives you |
|---|---|
| **Clients** | Search, filter, sort, bulk actions, and enable/disable without restarting the server. |
| **Configs** | QR code, `.conf`, `vpn://` link, and a ZIP with all clients — compatible with Amnezia Client. |
| **Limits and quotas** | Independent download/upload limits in Mbit/s; daily or monthly quota with automatic disable. |
| **Server** | First-time server initialization right in the panel, plus basic and advanced AWG 3.x parameters, DNS and endpoint, validation, and rollback on failed apply. |
| **Monitoring** | Current speeds, total RX/TX, and a short history chart with real timestamps. |
| **Dashboard** | CPU, RAM, and network cards; disk usage; CPU/RAM/network history; server-rendered dashboard charts that do not need JavaScript. |
| **Backup / restore** | Download a state archive and restore it on a clean container without copying files by hand. |
| **Interface** | Russian and English; light, dark, and system themes; Argon2id password hashes and login rate limiting. |

## Screenshots

Russian is the panel's default language, so the screenshots below show the RU UI. The interface is also available in English.

These screenshots use synthetic data and QR payloads rendered by the real UI. They are not a live VPN test. See [capture details and hashes](docs/assets/screenshots/README.md).

**Dashboard — desktop hero, 1440 px, dark**

<p align="center">
  <a href="docs/assets/screenshots/dashboard-1440-dark.jpg"><img src="docs/assets/screenshots/dashboard-1440-dark.jpg" alt="Dashboard — Russian UI, 1440 px, dark" width="100%"></a>
  <br><sub>Dashboard · 1440 px · dark · <a href="docs/assets/screenshots/dashboard-1440-dark.jpg">open full size</a></sub>
</p>

<table>
  <tr>
    <td width="50%" align="center">
      <a href="docs/assets/screenshots/clients-1440-dark.jpg"><img src="docs/assets/screenshots/clients-1440-dark.jpg" alt="Clients — Russian UI, 1440 px, dark" width="100%"></a>
      <br><sub>Clients · 1440 px · dark · <a href="docs/assets/screenshots/clients-1440-dark.jpg">full size</a></sub>
    </td>
    <td width="50%" align="center">
      <a href="docs/assets/screenshots/server-1440-dark.jpg"><img src="docs/assets/screenshots/server-1440-dark.jpg" alt="Server — Russian UI, 1440 px, dark" width="100%"></a>
      <br><sub>Server · 1440 px · dark · <a href="docs/assets/screenshots/server-1440-dark.jpg">full size</a></sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <a href="docs/assets/screenshots/monitoring-1440-dark.jpg"><img src="docs/assets/screenshots/monitoring-1440-dark.jpg" alt="Monitoring — Russian UI, 1440 px, dark" width="100%"></a>
      <br><sub>Monitoring · 1440 px · dark · <a href="docs/assets/screenshots/monitoring-1440-dark.jpg">full size</a></sub>
    </td>
    <td width="50%" align="center">
      <a href="docs/assets/screenshots/settings-1440-dark.jpg"><img src="docs/assets/screenshots/settings-1440-dark.jpg" alt="Settings — Russian UI, 1440 px, dark" width="100%"></a>
      <br><sub>Settings · 1440 px · dark · <a href="docs/assets/screenshots/settings-1440-dark.jpg">full size</a></sub>
    </td>
  </tr>
</table>

**Mobile — 390 px, light**

<p align="center">
  <a href="docs/assets/screenshots/dashboard-390-light.jpg"><img src="docs/assets/screenshots/dashboard-390-light.jpg" alt="Dashboard — Russian UI, 390 px, light" width="18%"></a>
  <a href="docs/assets/screenshots/clients-390-light.jpg"><img src="docs/assets/screenshots/clients-390-light.jpg" alt="Clients — Russian UI, 390 px, light" width="18%"></a>
  <a href="docs/assets/screenshots/server-390-light.jpg"><img src="docs/assets/screenshots/server-390-light.jpg" alt="Server — Russian UI, 390 px, light" width="18%"></a>
  <a href="docs/assets/screenshots/monitoring-390-light.jpg"><img src="docs/assets/screenshots/monitoring-390-light.jpg" alt="Monitoring — Russian UI, 390 px, light" width="18%"></a>
  <a href="docs/assets/screenshots/settings-390-light.jpg"><img src="docs/assets/screenshots/settings-390-light.jpg" alt="Settings — Russian UI, 390 px, light" width="18%"></a>
  <br><sub>Dashboard · Clients · Server · Monitoring · Settings — tap any frame for full size</sub>
</p>

## Quick start

### Requirements

- **Linux `amd64`.** The published image targets `linux/amd64`.
- Docker Engine, and Docker Compose v2 if you use the bundled `compose.yaml`.
- Host access to `docker` only if you use the fallback host script (see below); the main clean-install path needs no host script.
- `--privileged`, `NET_ADMIN`, `SYS_MODULE`, and `/lib/modules` — AWG needs kernel/network access.
- UDP port `55424` reachable from VPN clients. If using a different port, update the Docker port mapping and enter the same published port in the panel's **Initialize** button on the Server page (or, for an existing installation, configure the server listen port in the panel).
- A TLS reverse proxy if the panel must be reachable beyond loopback. The panel itself serves HTTP.

If the host has no AmneziaWG kernel module, the runtime falls back to userspace mode: the panel still works, but throughput is lower.

### Image facts

| Fact | Value |
|---|---|
| **Registry** | `ghcr.io/bashrusakh/amnezia-ui` |
| **Tags** | `beta`, `sha-<full-commit>`, release version tags such as `0.3.0` (and prereleases such as `0.3.0-rc.1`), `stable`, `latest` |
| **Pull size** | **~17.5 MB compressed** (registry layers) |
| **On disk** | **~57.7 MB** uncompressed |
| **Platform** | `linux/amd64` |

The compressed pull is what Docker downloads from GHCR; the on-disk figure is what `docker images` reports after extraction. The panel binary is about 11.7 MB (with embedded web assets); the remainder is the official AmneziaWG base/runtime and Alpine/tools.

Sizes are approximate; they may change with subsequent builds.

The image is published publicly to GHCR by [`.github/workflows/ci.yml`](.github/workflows/ci.yml) after successful checks. Master pushes that affect image inputs publish `beta` and `sha-<commit>`; `vX.Y.Z` tag pushes publish `X.Y.Z` and, only for the highest stable tag, `stable` and `latest`; prerelease tags (`vX.Y.Z-...`) publish only their own version. Manual `publish: true` runs follow the ref they run on. Documentation-only and other non-image changes do not publish; superseded master builds are not promoted.

#### Tags and releases

- **`beta`** — tested master build. It moves forward with master publications and is not a release.
- **`sha-<full-commit>`** — build of that exact master commit.
- **`X.Y.Z` / `X.Y.Z-<prerelease>`** — image built from the matching Git tag `vX.Y.Z` / `vX.Y.Z-...`. Release images report that version (without `v`) as the panel version.
- **`stable` and `latest`** — the same highest stable release. They move only when the highest stable tag is published, so re-running an older release never rolls them back.
- **Release order:** merge to `master` → create `vX.Y.Z` on a master commit → CI validates and publishes `X.Y.Z` → `stable` and `latest` move if it is the highest stable tag.
- **Tags `v0.2.0` and lower are rejected** — the `0.2.0` GHCR image already exists; historically it was a moving master alias, not an immutable release.
- For reproducible deployments, pin the image digest.

```bash
docker pull ghcr.io/bashrusakh/amnezia-ui:latest
docker inspect --format='{{index .RepoDigests 0}}' ghcr.io/bashrusakh/amnezia-ui:latest
```

The `docker inspect` command prints the digest to pin.

### Docker Compose

Clone the repository first — the first-run helper scripts live here:

```bash
git clone https://github.com/bashrusakh/amnezia-ui.git
cd amnezia-ui
mkdir -p amnezia-data
docker compose up -d
```

The bundled [`compose.yaml`](compose.yaml) uses the public image, persists state in `./amnezia-data`, publishes the panel only on `127.0.0.1:8080`, and exposes AWG on `55424/udp`.

Issue the bootstrap token, then create the administrator account in the panel:

```bash
docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token
```

Open [http://127.0.0.1:8080](http://127.0.0.1:8080), enter the token, and create the administrator account. If Docker runs on a remote Linux host, first open an SSH tunnel from your workstation:

```bash
ssh -N -L 8080:127.0.0.1:8080 user@server
```

Then use the same local URL in your browser. On a clean install, initialize the server from the panel: open **Server → Initial server setup**, enter the UDP port published in Docker (`55424` in the bundled Compose file — the field must match the `-p` mapping), and click **Initialize**. The panel creates the server keys and `awg0.conf` from the image defaults and brings the `awg0` interface up; no container restart and no host script are needed.

Use exactly **one** initialization channel per fresh install. As a fallback, `./scripts/init-container.sh` run from the host creates the same initial state (via the upstream `configure_container.sh`) and restarts the container. Never run the host script and the button concurrently for the same fresh state. The script is safe to rerun: if `awg0.conf` already exists, it exits without changes.

After the first login, set **Server → Endpoint** to the public address clients use. Without an endpoint, config export is disabled.

### Plain Docker

From the cloned repository, run the same container without Compose, using an explicit host path for state:

```bash
mkdir -p amnezia-data
docker run -d \
  --name amnezia-ui \
  --restart always \
  --privileged \
  --cap-add NET_ADMIN \
  --cap-add SYS_MODULE \
  -p 127.0.0.1:8080:8080 \
  -p 55424:55424/udp \
  -v "$(pwd)/amnezia-data:/opt/amnezia/awg" \
  -v /lib/modules:/lib/modules \
  --sysctl net.ipv4.conf.all.src_valid_mark=1 \
  ghcr.io/bashrusakh/amnezia-ui:latest
```

Then run the same first-run steps: issue the bootstrap token (`docker exec amnezia-ui /opt/amnezia/bin/awg-panel bootstrap-token`), create the administrator account in the panel, and initialize the server from **Server → Initial server setup** with the published UDP port (`55424` above). The host fallback `./scripts/init-container.sh` remains available instead of the button — use one channel per fresh install, never both at the same time.

`/lib/modules` is the one intentional host-system path beyond the data directory. The container always writes state to `/opt/amnezia/awg`; on the host that is `./amnezia-data` here (`$(pwd)/amnezia-data` in the plain command).

### Update

With Compose:

```bash
docker compose pull
docker compose up -d
```

With plain Docker, pull the new image, remove the old container, and run the same `docker run` command again. The `./amnezia-data` directory is the state; recreating the container does not delete it.

```bash
docker pull ghcr.io/bashrusakh/amnezia-ui:latest
docker rm -f amnezia-ui
# repeat the docker run command from "Plain Docker"
```

Back up `./amnezia-data` before updating. It is a bind-mounted host directory, not a Docker-managed volume; do not delete or move it unless intended. If you pin a digest, update the digest explicitly.

## Security

> **Privileged container.** The AWG runtime needs `--privileged`, `NET_ADMIN`, `SYS_MODULE`, and `/lib/modules`. That gives the container broad access to host networking and kernel facilities, and the image runs as root inside the container. Treat it as a host-level component and run it only on a host you trust.

- **Keep the panel on loopback.** The Compose file and plain Docker command bind `127.0.0.1:8080`. For remote access, put a TLS reverse proxy in front of it; do not expose plain HTTP on a public interface.
- **Do not mount the Docker socket into the panel.** The panel does not need it — including for initial server setup, which the panel performs itself. If you use the fallback `scripts/init-container.sh`, run it from a host account that has Docker access, and never together with the panel's Initialize button for the same fresh install (one initialization channel).
- **Bootstrap token.** The token is generated for first-run setup. The store keeps only its SHA-256; the token itself is delivered in a `0600` file in the data directory for the `bootstrap-token` CLI, is never logged, and is removed after the administrator account is created. Treat the printed value as a secret and complete setup promptly.
- **Passwords.** Accounts use Argon2id password hashes and login rate limiting.
- **Backups contain keys.** A backup archive includes client private keys and preshared keys. Store it encrypted, restrict access, and treat it like the server's private key.
- **Data directory.** `./amnezia-data` contains server and client key material. It is ignored by git; keep it out of backups you do not control and out of world-readable paths.
- **UDP exposure.** The AWG port must be reachable by clients. Expose only the ports you need, and keep the panel HTTP port private.
- **Updates.** `beta` moves with master publications, while `stable` and `latest` move only when the highest stable release is published. Resolve and pin the digest for production, and review the release diff before recreating the container.

## Documentation

| Document | Contents |
|---|---|
| [Documentation rules](AGENTS.md#markdown-documentation) | Writing and reviewing repository Markdown. |
| [`env.example`](env.example) | All environment variables with comments. |
| [`docs/operations.md`](docs/operations.md) | Persistence, backup/restore, endpoint, and manual peer operations. |
| [`docs/integration-decisions.md`](docs/integration-decisions.md) | How the panel integrates with the official upstream runtime. |
| [`docs/templates-contract.md`](docs/templates-contract.md) | Presentation-layer contracts for pages and fragments. |
| [`docs/ui-presentation-contract.md`](docs/ui-presentation-contract.md) | UI presentation and accessibility decisions. |
| [`docs/ui-measurements.md`](docs/ui-measurements.md) | Layout measurements and screenshot history. |
| [`docs/assets/screenshots/README.md`](docs/assets/screenshots/README.md) | Screenshot provenance, capture method, and SHA-256 hashes. |
| [`LICENSE`](LICENSE) | MIT license for the original repository code. |
| [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) | Third-party, upstream, and GPL-3.0 notices. |
| [`LICENSES/GPL-3.0-only.txt`](LICENSES/GPL-3.0-only.txt) | Full GPL-3.0-only license text. |

## Development

Requires Go 1.26+ and, for the JavaScript checks, Node.js.

```bash
go test -race ./...
go vet ./...
go build ./...

node --check internal/web/static/js/panel.js
node tests/clients-regression.test.cjs
```

The UI is rendered server-side from `internal/web/templates` and `internal/web/static/css/panel.css`. The presentation contracts are in [`docs/templates-contract.md`](docs/templates-contract.md) and [`docs/ui-presentation-contract.md`](docs/ui-presentation-contract.md).

## License

Original repository code is licensed under the [MIT License](LICENSE), Copyright (c) 2026 bashrusakh.

The files under `upstream/awg/*`, their embedded copy `internal/awg/template.conf`, the adapted `scripts/run-container.sh`, and the Dockerfile-derived block are licensed under **GPL-3.0-only**. Third-party and upstream notices are in [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md); the complete GPL-3.0-only text is in [`LICENSES/GPL-3.0-only.txt`](LICENSES/GPL-3.0-only.txt). The GPL-3.0-only obligation comes from those files, not from the base image as a whole.

The published image also includes the official AmneziaWG base. Its components keep their own licenses: `amneziawg-go` is MIT and `amneziawg-tools` is GPL-2.0 (its pinned core sources offer `GPL-2.0 OR MIT`; the notices take the conservative GPL-2.0 option); Alpine and other bundled tools carry their own notices.

AmneziaWG is a project of Amnezia. This is an independent panel built around the official AmneziaWG runtime; upstream components retain their own licenses and notices. Inter and JetBrains Mono are distributed under the SIL Open Font License; the bundled license texts are in [`internal/web/static/fonts/`](internal/web/static/fonts/).
