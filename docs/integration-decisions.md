# AmneziaWG runtime integration decisions

**Scope:** upstream integration and deployment constraints. Historical prototype verification is evidence for its original revision, not the current release.

**Upstream source:** `amnezia-vpn/amnezia-client`, branch `dev`, SHA `4f0fa34449439428619aeb89d6d8622671dffbbb`. All `file:line` references target this SHA.

**Images:**

| Image | Identifier |
|---|---|
| Base (upstream) | `amneziavpn/amneziawg-go:latest@sha256:e6ac67745f024e3e41a4897b8e72f090cd15c375e42c7e3e6f9c981e057edafd` (created 2026-11-16) |
| Builder | `golang:1.26.0-alpine` (go1.26.0, technical specification §2.1) |

## 1. Decision table

Decisions on the terminology of technical specification §3.3: **use unchanged** / **adapt** / **replace with panel functionality**.

| Component | Decision | Rationale (upstream) | Implementation |
|---|---|---|---|
| `Dockerfile` | **Adapt** (upstream block verbatim + multi-stage) | `server_scripts/awg/Dockerfile:1–46`: base `amneziavpn/amneziawg-go:latest` (line 1), `apk add bash curl dumb-init` (line 6), sysctl/limits block (lines 13–43), `ENTRYPOINT ["dumb-init","/opt/amnezia/start.sh"]` (line 45), `CMD [""]` (line 46) — reproduced line by line and marked `# UPSTREAM:`; line 1 is extended only with the mandatory digest pin (technical specification §3.1). Lines 10–11 (the `tail -f /dev/null` stub) are preserved verbatim; the path `/opt/amnezia/start.sh` below is overwritten by the adapted script. A builder stage `golang:1.26.0-alpine` and binary copying were added (`# PROJECT:`). Project additions also include the `org.opencontainers.image.licenses` label (composite, inside the block) and the license/notice copies to `/usr/share/licenses/amnezia-ui/` (outside it), as recorded in `THIRD_PARTY_NOTICES.md` | root `Dockerfile` |
| `configure_container.sh` | **Use unchanged**, invoke with textual variable substitution | The file is not modified (lines 1–45). Official call: `replaceVars(...)` → `bash` inside the container (`installController.cpp:706–709`); the substitution itself is literal (`sshSession.cpp:231–238`) | The file lives in the repo under `upstream/awg/` byte-for-byte (`diff` + sha256 `2da679ca…` matches upstream and the copy in the image at `/opt/amnezia/upstream/`); the call is `scripts/init-container.sh`: substitution by `scripts/replace-vars.sh` (equivalent of `replaceVars`) → `docker exec -i … bash` → `docker restart`. A third, in-process delivery channel was added later: the panel button `POST /server/init` mirrors the same `configure_container.sh` semantics (baked `/opt/amnezia/awg-defaults.env` → generated keys → `awg0.conf` last → `awg-quick up`, no container restart) without executing the upstream script — `upstream/awg/*` remains byte-for-byte unchanged. The host script is the fallback; exactly one channel creates a fresh install |
| `start.sh` | **Adapt**: official initialization verbatim, `tail -f /dev/null` → Go application | Official initialization: `awg-quick down` (line 9), `awg-quick up` when a config exists (line 12), 8 iptables rules (lines 15–17, 20–21, 23, 25–26), final `tail -f /dev/null` (line 28). `diff` against upstream = exactly 1 line (`28c28`) | `upstream/awg/start.sh`: only `tail -f /dev/null` was replaced with `exec /opt/amnezia/bin/awg-panel` (foreground, no background daemons, exit code passed directly through dumb-init). The literal substitution of `$AWG_SUBNET_IP/$WIREGUARD_SUBNET_CIDR` → `10.8.1.0/24` is performed **at image build time** by the same `replace-vars` (officially the client does this when uploading the script into the container — see §2, deviation #8) |
| `run_container.sh` | **Adapt** (list of deviations — §2) | `run_container.sh:2–14`: preserved `--restart always` (line 4), `--privileged` (line 5), `--cap-add=NET_ADMIN` (line 6), `--cap-add=SYS_MODULE` (line 7), `-p …/udp` (line 8), `-v /lib/modules:/lib/modules` (line 9), `--sysctl="net.ipv4.conf.all.src_valid_mark=1"` (line 10); `--log-driver none` (line 3) and the unconditional `docker network connect amnezia-dns-net` (line 14) — see deviations | `scripts/run-container.sh` |
| `template.conf` | **Use unchanged** | `template.conf:1–36` — client template for exporting `.conf`/`vpn://` (technical specification §4.3) | `upstream/awg/template.conf` byte-for-byte (sha256 `115b3b4e…` = upstream), copy in the image at `/opt/amnezia/upstream/template.conf`; not used in the prototype, will be needed in Stage 3 |
| Peer application mechanism: `awg syncconf awg0 <(awg-quick strip …)` | **Use unchanged** | Add peer: a `[Peer]` section is appended to `awg0.conf` → syncconf (`wireguardConfigurator.cpp:183–204`, command on lines 199–200); delete: edit the config → same command (`usersController.cpp:654–667`, for `Awg2`: `awg`/`awg0`, lines 655–656) | Verified by check: a test peer was added (peers 0→1, `awg show awg0 allowed-ips` showed `10.8.1.99/32`), then removed (peers 1→0), and the config was restored byte-for-byte to the original (sha256 before = after); `/status` reflected the change without a restart |
| Monitoring: `awg show` | **Use unchanged** | `awg show all` is official (`usersController.cpp:102–124`); traffic via `awg show <iface> transfer` (parsing "received/sent" — `usersController.cpp:169–177`; technical specification §6.3) | `/status` reads `awg show awg0 listen-port` and `awg show awg0 peers` (count only, no keys); `awg show transfer` was used in Stage 5, semantics measured: rx = client Upload, tx = client Download (§16.4 closed) |
| disable/enable peer | **Replace with panel functionality** (application mechanics are official) | Upstream has **no** per-peer disable/enable: only revoke (`usersController.h:47`, implementation `revokeWireGuard` — `usersController.cpp:597–670`). `setDockerContainerEnabledState` (`installController.cpp:1991–2019`) starts/stops the **whole container**, not a peer | In Stage 3: disable = edit `awg0.conf` (remove/restore the `[Peer]` section or `AllowedIPs`) + the same `awg syncconf`; not implemented in the prototype |
| `clientsTable` | **Do not use as storage** (technical specification §3.4) | This is a JSON file written only by the official client at `/opt/amnezia/awg/clientsTable` (`usersController.cpp:353`, `489`, `642–652`); its purpose and completeness are not confirmed as a source of truth | The panel stores client metadata itself (Stage 2/8); the file is neither created nor read in the prototype |
| MTU | **Do not set in the prototype**; the decision is deferred to Stage 4 (technical specification §5) | The server-side `configure_container.sh`/`template.conf` **do not contain** MTU; the constant `defaultMtu = 1376` (desktop) / `1280` (mobile) — `protocolConstants.h:280–284` — applies to client configurations, not the server | Verification observation: without an explicit MTU, `awg-quick` brought the interface up with **MTU 1420** (`ip link set mtu 1420 up dev awg0` in the startup log). The value is recorded; deliberately setting the MTU server-side is Stage 4 |
| Persistent storage (volume) | **Add** (deviation, see §2 #3) | The official `awg/run_container.sh` has **no** volume — state lives in the container layer and is lost on `docker rm`. There is precedent for a volume in the official scripts themselves: `xray/run_container.sh:9` (`-v $CONTAINER_NAME-data:/opt/amnezia/xray`), `mtproxy/run_container.sh:6`, `telemt/run_container.sh:7`, `tproxy/run_container.sh:7`; client-side volume migration/verification — `installController.cpp:786–790` | `-v amnezia-ui-state:/opt/amnezia/awg` — only the AWG state directory (keys, `awg0.conf`, PSK); it does **not** shadow `/opt/amnezia/start.sh`, which the ENTRYPOINT points to. Persistence confirmed: sha256 of keys/config matched after `docker stop`/`docker start` |
| `setup_host_firewall.sh` | **Do not copy into the image** (host-side wiring; not required for the prototype) | `server_scripts/setup_host_firewall.sh` runs on the **host** via the official client over SSH (`installController.cpp:1271`): `ip_forward`, DOCKER-USER/CVE-mitigation rules, host sysctl tuning | Not copied into the container; for real deployment this is a separate host task (Stage 6/deploy), outside the Stage 1 ceiling |
| lifecycle: `dumb-init` → `start.sh` | **Use unchanged** | `Dockerfile:45` official ENTRYPOINT; audit: dumb-init **v1.2.5** in the image (checked with `dumb-init --version`) | Confirmed: PID 1 = `dumb-init /opt/amnezia/start.sh`, its direct child = `awg-panel`; `docker stop` → SIGTERM → `graceful shutdown complete result=ok` → `ExitCode=0`; SIGINT (`docker kill --signal=INT`) behaves the same, `ExitCode=0` |
| Parameter substitution (`replaceVars`) | **Adapt** (equivalent mechanism) | `sshSession.cpp:231–238` — literal `$KEY` replacement only for keys from the variable lists | `scripts/replace-vars.sh`: non-regex `$KEY` replacement using a values file; keys absent from the file (for example the script's internal `$WIREGUARD_SERVER_PRIVATE_KEY`) are left untouched — as in the official client |
| `HeaderProtectionKey` | **Adapt** (generation is equivalent) | Officially: `awgInstaller.cpp:56` — `WireguardConfigurator::genClientKeys().clientPrivKey` (X25519, `wireguardConfigurator.cpp:60–77`), then substituted into `configure_container.sh:28` | Initial setup generates the key with the standard `awg genkey` (same X25519 format) and substitutes it into `configure_container.sh`; the key is not logged; it is present in `awg0.conf` (verified). The panel-button channel likewise generates it in-process with `awg genkey` |

## 2. Explicit deviations from official behavior

Required by the assignment (1–4) and actually introduced in addition (5–10):

1. **Foreground process replacement.** The official container stays alive on `tail -f /dev/null` (`start.sh:28`); in ours the same line is replaced with `exec /opt/amnezia/bin/awg-panel` — a Go application as the only foreground process under dumb-init, with SIGTERM/SIGINT handling and graceful shutdown. All official initialization above this line is verbatim.
2. **Dropping `--log-driver none`** (`run_container.sh:3`). Reason: the token-issuance pointer and diagnostics must be visible in `docker logs` (technical specification §7.1). The official client does not do this because it does not print secrets to container logs.
3. **Adding a persistent volume** at `/opt/amnezia/awg` (the official `awg` has no volume; precedent — `xray`/`mtproxy`/`telemt`/`tproxy`, see §1). The mount point was chosen so as **not** to shadow `/opt/amnezia/start.sh` (the ENTRYPOINT path): the volume is a state subdirectory, not `/opt/amnezia`.
4. **`docker network connect amnezia-dns-net` is optional** (officially it is an unconditional command right after startup, `run_container.sh:14`; it fails if the network does not exist). In `scripts/run-container.sh` it is commented out as optional.
5. **Publishing the panel HTTP port** `-p 127.0.0.1:8080:8080` — there is no official equivalent (in `run_container.sh` only the AWG UDP port is published). Bound to loopback by default.
6. **Removed `sudo`** before `docker` (the official `run_container.sh:2` onward uses `sudo`). This does not affect the mechanism; run as a user with access to `docker.sock`.
7. **`FROM` with digest.** Line 1 of the official Dockerfile is extended with `@sha256:…` (the mandatory technical specification §3.1 requirement to pin the digest at build time); `:latest` is kept for readability.
8. **Delivery method of `start.sh` and invocation of `configure_container.sh`.** Officially: the container starts with the `tail` stub, the client uploads the substituted `start.sh` into the container and runs it via `docker exec -d` (`installController.cpp:748–757`); `configure_container.sh` is executed via `docker exec` (`installController.cpp:706–709`). In ours: the adapted `start.sh` (with literals substituted) is baked into the image at build time and started by the ENTRYPOINT on every start; initial setup is `scripts/init-container.sh` (substitution → `docker exec -i bash` → `docker restart`), after which the regular `start.sh` brings the interface up. The meaning and composition of the commands are unchanged — only the delivery channel and the invocation moment changed. A third channel followed the same rule: the panel button `POST /server/init` (the main clean-install path) delivers the `configure_container.sh` semantics **in-process** — the runtime reads the baked `/opt/amnezia/awg-defaults.env`, generates the server key pair/PSK/HeaderProtectionKey with `awg genkey`/`genpsk`, writes keys then `awg0.conf` (0600, config last, mirroring the upstream field order and its empty-value line dropping, `configure_container.sh:13–42`), and brings the interface up with `awg-quick up` — no `docker exec`, no container restart, and `upstream/awg/*` untouched (byte-for-byte). `scripts/init-container.sh` remains the fallback; one fresh install is created by exactly one channel (after creation by either, `POST /server/init` is a no-op or interface-up only, never a regeneration).
9. **State file permissions: 0600/0700 instead of upstream 644** (technical specification §7.5, package 2.3). The official `configure_container.sh` creates `awg0.conf` and `*.key` with `0644` permissions (the official client has the same picture, `awg-quick` prints `Warning: … is world accessible`); `panel.db` and `bootstrap.token` are our own artifacts. Implemented at three points: `scripts/init-container.sh` runs `chmod 600` on `awg0.conf`/`*.key` immediately after creation (before `docker restart`); the panel-button channel (`POST /server/init`) writes keys and `awg0.conf` 0600 atomically at creation; and the Go application calls `panel.FixPermissions` on **every** start — verifying/fixing permissions of `awg0.conf`, `*.key`, `panel.db`, `bootstrap.token` (0600) and state directories (0700). Files with incorrect permissions are fixed with a `result=fixed` log entry; missing files are not created. The `0644` value is the upstream creation-time (pre-setup) state; `0600`/`0700` is the implemented post-setup state after these fixes run.
10. **UDP port consistency: `AWG_SERVER_PORT` is one variable for both the mapping and `ListenPort`** (acceptance finding, package 4.1). The mismatch: the default port in `run-container.sh` was a literal `55424`, while `ListenPort` in the generated `awg0.conf` came from `deploy/awg-defaults.env` — with `AWG_SERVER_PORT=60000 ./scripts/run-container.sh` the mapping published 60000 while the interface listened on 55424 (the port would have been unreachable). Fix: both scripts take the default from one source, `deploy/awg-defaults.env`; a supplied value overrides the default in the substitution file (`AWG_SERVER_PORT` is removed from the copy of defaults and the supplied one is appended — `replace-vars.sh` substitutes the literal at its first occurrence); a non-numeric value is rejected. The other official flags and `configure_container.sh` itself are verbatim; `upstream/awg/*` was not changed. Limitation: **changing the `ListenPort` of an already running container through the panel does not change docker's `-p` publication** — the new port must be published when the container starts (`AWG_SERVER_PORT=… ./scripts/run-container.sh`), otherwise traffic will not reach the interface; this operational condition is recorded in contract §12.

Additionally recorded (not a deviation but a clarification): the replacement of `$AWG_SUBNET_IP/$WIREGUARD_SUBNET_CIDR` in `start.sh` is baked **into the image at build time** — changing the subnet in Stage 4 will require regenerating `start.sh` in the container (or rebuilding), otherwise the iptables rules will keep the old subnet.

## 3. Fixed parameter values

Source: `protocolConstants.h` (dev branch, SHA above) and `awgInstaller.cpp:37–64`. Where the constant and the client's "randomized" default differed, the **constant** from `protocolConstants.h` was chosen (assignment requirement).

| Parameter | Value | Source |
|---|---|---|
| `AWG_SUBNET_IP` | `10.8.1.0` | `wireguard::defaultSubnetAddress`, `protocolConstants.h:253` |
| `WIREGUARD_SUBNET_CIDR` | `24` | `protocolConstants.h:255` |
| `AWG_SERVER_PORT` | `55424` | `awg::defaultPort`, `protocolConstants.h:279` |
| `JUNK_PACKET_COUNT` (Jc) | `3` | `protocolConstants.h:291` (the client randomizes 4–6 during installation: `awgInstaller.cpp:39`) |
| `JUNK_PACKET_MIN_SIZE` / `MAX_SIZE` | `10` / `30` | `protocolConstants.h:292–293` |
| `S1–S4` (junk sizes) | `12` | `awg::defaultPadding`, `protocolConstants.h:308`, applied in `awgInstaller.cpp:46–49` |
| `H1–H4` | `1`, `2`, `3`, `4` | `protocolConstants.h:299–302` |
| `I1` (commented out in the config) | `<r 2><b 0x8580…3737>` | `protocolConstants.h:303`; `I2–I5` are empty (`:304–308`) — `configure_container.sh:44–45` removes lines with empty values |
| `ContentPaddingAddition` | `10-100` | `protocolConstants.h:314` |
| `RekeyAfterTime` / `RekeyTimeout` / `RejectAfterTime` | `100-120` / `3-7` / `150-180` | `protocolConstants.h:315–317` |
| `KeepaliveTimeout` / `MaxHandshakeAttempts` | `5-15` / `15-20` | `protocolConstants.h:318–319` |
| `RandomTrailers` / `DisableCookies` | `on` / `on` | `protocolConstants.h:321–322`, applied in `awgInstaller.cpp:62–63` |
| `HeaderProtectionKey` | generated during initial setup (`awg genkey`) | equivalent of `awgInstaller.cpp:56` |
| `PERSISTENT_KEEPALIVE` (client template) | `25-35` | `protocolConstants.h:320` — used only in the unchanged `template.conf` |

Range values such as `100-120` are accepted by `awg-quick`/amneziawg-tools v3.1.20260812 — the interface came up (verified).

## 4. Confirmed integration scheme

```
docker run (scripts/run-container.sh)
  └─ PID 1: dumb-init v1.2.5            # upstream Dockerfile:45, unchanged
       └─ /opt/amnezia/start.sh          # upstream start.sh, verbatim:
            1) awg-quick down            #   line 9
            2) [awg-quick up if awg0.conf exists]   # line 12
            3) 8 iptables rules          #   lines 15–17, 20–21, 23, 25–26
            4) exec awg-panel            #   replacement of line 28 (the only difference)
                  └─ HTTP :8080 /status, SIGTERM/SIGINT → graceful shutdown → exit 0

initial setup (scripts/init-container.sh, only when awg0.conf is absent):
  replace-vars(upstream configure_container.sh, defaults + HeaderProtectionKey)
    → docker exec -i <name> bash   →  /opt/amnezia/awg/{awg0.conf, *.key}
    → docker restart → start.sh → awg-quick up → awg0 (userspace fallback allowed)

initial setup via panel button (POST /server/init — main clean-install path):
  baked /opt/amnezia/awg-defaults.env → in-process mirror of configure_container.sh
    → awg genkey/genpsk → *.key (0600) → awg0.conf (0600, written last)
    → awg-quick up → awg0          (no docker exec, no container restart)
  host script above = fallback; one channel creates a fresh install.
  upstream/awg/* unchanged in both channels.

peer changes: edit awg0.conf → awg syncconf awg0 <(awg-quick strip awg0.conf)
```

**Local verification result (commands — README):** 8 iptables rules (6 filter + 2 nat, no duplicates after restart); `awg0` is up (userspace `amneziawg-go`, MTU 1420, listen-port 55424); `/status` → `{"present":true,"listen_port":"55424","peers":0}`; `docker stop` → `ExitCode=0` in ~0.5 s with the log `graceful shutdown complete result=ok`; volume persistence (sha256 of keys/config before/after restart matched), repeated `init-container.sh` — no-op; syncconf add/remove peer 0→1→0; no secrets in `docker logs` (private key, PSK, HeaderProtectionKey, key-like tokens, `PrivateKey` — absent).

## 5. Deployment limitations

- Changing the subnet/port after build: literals in `start.sh` remain old until regeneration/rebuild (see §2 tail).
- `iptables` in `start.sh` — verbatim, including the absence of duplicate checking: when executed again **within the same netns**, the rules would be duplicated; in the prototype the script runs once per start, and a restart provides a fresh netns (verified: 6+2 after restart).
- `awg0.conf` is created by upstream `configure_container.sh` with 644 permissions (the pre-setup state) → `awg-quick` prints `Warning: … is world accessible` (the official client has the same creation-time permissions; this is not a deviation from upstream creation). The implemented post-setup state is 0600/0700 via `scripts/init-container.sh`, the panel-button channel, and `panel.FixPermissions` (item 9 above); the 644 state can therefore appear only before those fixes run or when files are created outside the normal flow.
- Live traffic shaping, authentication, UI and database behavior need their own verification; the original runtime prototype did not cover them.
- Initial setup: the panel button and the host fallback script must not create the same fresh install concurrently — pick one channel. Afterwards `POST /server/init` never regenerates an existing valid config (no-op / interface-up only), and the entered port must match the published Docker UDP mapping (deviation #10); verified by `tests/e2e-stage7.sh`.
