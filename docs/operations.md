# Operations notes

Operational facts that are not covered by the README (showcase) or by the `docs/templates-contract.md` / `docs/integration-decisions.md` contracts.

## Persistence: what survives container recreation

The state directory inside the container is `/opt/amnezia/awg`. Its host side depends on how the container is started: `scripts/run-container.sh` defaults to the named volume `amnezia-ui-state` (`STATE_VOLUME`), while the README Compose and plain `docker run` examples bind-mount the host directory `./amnezia-data`. These are alternative mount choices for the same container path; the persistence facts below apply to both.

| Survives | Does not survive |
|---|---|
| panel store (`panel/panel.db`): clients, settings, quotas/limits, event log | panel HTTP sessions (in-memory) — sign in again after recreation |
| `awg0.conf` and server key files (`*.key`) | `tc` rules and the awg0 interface itself — restored **automatically** on startup (`awg-quick` → interface, `RestoreAfterRestart`/`ReconcileTC` tick → limit chain) |

## Initial setup (clean container)

- **Main path (button):** issue the bootstrap token, create the administrator account, then open **Server → Initial server setup**, enter the UDP port **published in Docker** (`55424` in the bundled Compose/`run-container.sh` defaults — the field must equal the `-p …/udp` mapping), and click **Initialize**. The panel creates the server keys and `awg0.conf` (0600) from the baked image defaults and brings `awg0` up in place — no host script and no container restart.
- **Fallback (host script):** `./scripts/init-container.sh` from a host account with Docker access creates the same initial state via the upstream `configure_container.sh` and restarts the container so `start.sh` raises the interface.
- **One channel per fresh install:** do not run the host script and the button concurrently for the same state. Once a valid `awg0.conf` exists (created by either channel), pressing Initialize again is harmless — it is a no-op when the interface is up, or brings the interface up only; it never regenerates keys/config. A wrong port in the field is not corrected by this: the interface will listen on the entered port while Docker publishes another one (deviation #10 in `docs/integration-decisions.md`).
- End-to-end proof for both paths (fresh volume, custom UDP mapping, no-op on the host-created config, 0600, restart survival, no keys in logs): `tests/e2e-stage7.sh`.

## Backup archive

- The archive contains **the server and client private keys and the PSK** — treat it as a secret: permissions 0600, never publish it.
- The bootstrap token and metrics history are not included in the archive; archive error messages are generic and do not describe the contents.
- Restore terminates **all** panel sessions — sign in again.
- On a new (clean) container: complete the initial setup first (button or host fallback — see "Initial setup" above; this creates the initial `awg0.conf`/keys state), then upload the archive — the archived state replaces it without manually moving files.

## Manual peers outside the panel config

A peer added to the interface manually, bypassing the panel's `awg0.conf`, **is not preserved**: the next panel mutation applies `awg0.conf` as the source of truth (`awg syncconf` semantics) and removes it from the interface; its address reservation in the allocator remains until then.

## Client AllowedIPs and the LAN

The default AllowedIPs of an issued `.conf` are `0.0.0.0/0` and `::/0`. They **must not overlap the client's LAN subnet**: on overlap, `ip route add` fails on the client and `awg-quick` removes the interface — narrow AllowedIPs on the client to the required subnets before connecting.

## SERVER_ENDPOINT

Export embeds the **VPN server** address into client configurations (UDP port `AWG_SERVER_PORT` externally), not the panel address. The format is `host` or `host:port` (port override for the DNAT scenario); a scheme and path are not allowed. Without a configured value (environment variable or the panel setting `endpoint`), export responds 409. `scripts/run-container.sh` does not pass the variable through — set it with `docker run -e`.

## Vendored AmneziaWG upstream sync

`.github/workflows/upstream-sync.yml` runs weekly (Monday 03:17 UTC) and on manual dispatch. It resolves the current `amnezia-vpn/amnezia-client` `dev` head and opens or updates the `ci/upstream-sync-auto` pull request when the pinned commit changed **or** when the base-image digest copies in the documentation are stale (a digest-only refresh uses its own commit message).

- **Pinned commit:** one source, the `**Upstream source:**` line in `docs/integration-decisions.md`. `.github/scripts/upstream-sync.sh` reads it and rewrites the other references: the `Dockerfile` comment, `THIRD_PARTY_NOTICES.md` links, short commit prefixes and documented sha256 prefixes.
- **Updated automatically:** `upstream/awg/{configure_container.sh,start.sh,template.conf}`, `internal/awg/template.conf`, and the base-image digest copies in `THIRD_PARTY_NOTICES.md` and `docs/integration-decisions.md` (taken from `Dockerfile`; Renovate still owns the `Dockerfile` digest).
- **Requires human reconciliation:** the upstream-marked `Dockerfile` block and the `scripts/run-container.sh` adaptation. The pull request body includes the upstream-to-upstream diff of `Dockerfile` and `run_container.sh`.
- **Refuses to overwrite:** if a local vendored file no longer matches the old pinned upstream, or the `start.sh` adaptation line is missing or ambiguous, the workflow fails with a message instead of guessing.
- **Bot-owned branch:** the workflow force-updates `ci/upstream-sync-auto` with a lease bound to the fetched tip, but first refuses with an error if the remote branch contains commits not authored or committed by `github-actions[bot]`. Do not push fixes there; open a separate change instead.

Check locally (network required):

```bash
bash .github/scripts/upstream-sync.sh check
```

Scheduled workflows run only from the default branch, so the schedule starts after this workflow is merged to `master`.

The pull request is created with the default `GITHUB_TOKEN`. GitHub does not start `pull_request` or merge-readiness workflows for such a pull request; the sync workflow dispatches `CI` on the branch. Merge-readiness labels need a maintainer-triggered event: close and reopen the pull request, or submit a review. Re-running the sync workflow itself is not a trigger: when nothing changed it dispatches no CI.

## Quick check

```bash
# awg interface status (always available, no authentication)
curl -s http://127.0.0.1:8080/status
# → {"present":true,"listen_port":"55424","peers":0}

# startup chain and diagnostics
docker logs amnezia-ui
```
