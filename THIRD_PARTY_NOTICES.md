# Third-party notices

This repository contains original code and third-party material. The original
code of this repository is licensed under the MIT License (see `LICENSE`).
The Amnezia client-derived files and Dockerfile block listed below are
licensed under GPL-3.0-only and are **not** covered by the MIT License; the
base image and its components retain their own licenses.

The full GPL-3.0-only text is in [`LICENSES/GPL-3.0-only.txt`](LICENSES/GPL-3.0-only.txt);
the full GPL-2.0-only text is in [`LICENSES/GPL-2.0-only.txt`](LICENSES/GPL-2.0-only.txt).
In images built from this Dockerfile, `LICENSE` and `THIRD_PARTY_NOTICES.md`
are installed at `/usr/share/licenses/amnezia-ui/`. The repository-relative
`LICENSES/` layout is preserved under `/usr/share/licenses/amnezia-ui/LICENSES/`
(so the license links above resolve inside the image), and the bundled font
license texts are under `/usr/share/licenses/amnezia-ui/fonts/`.

This notice covers the Amnezia client-derived files, the official AmneziaWG
base image, and the bundled front-end assets; Go module dependencies are
recorded in `go.mod`/`go.sum` and remain under their respective MIT or BSD
licenses.

## Amnezia client (upstream)

- **Project:** [amnezia-vpn/amnezia-client](https://github.com/amnezia-vpn/amnezia-client)
- **Commit:** [`4f0fa34449439428619aeb89d6d8622671dffbbb`](https://github.com/amnezia-vpn/amnezia-client/tree/4f0fa34449439428619aeb89d6d8622671dffbbb)
- **License:** GPL-3.0-only (GNU General Public License version 3 only)
- **Upstream license text:** [client LICENSE at the pinned commit](https://github.com/amnezia-vpn/amnezia-client/blob/4f0fa34449439428619aeb89d6d8622671dffbbb/LICENSE)

The following repository files — including both copies of `template.conf` — and
the Dockerfile block are derived from the Amnezia client at that commit and are
licensed under GPL-3.0-only:

| Repository path | Upstream source | Status |
|---|---|---|
| `upstream/awg/configure_container.sh` | [`client/server_scripts/awg/configure_container.sh`](https://github.com/amnezia-vpn/amnezia-client/blob/4f0fa34449439428619aeb89d6d8622671dffbbb/client/server_scripts/awg/configure_container.sh) | Byte-identical copy; no modifications |
| `upstream/awg/template.conf` | [`client/server_scripts/awg/template.conf`](https://github.com/amnezia-vpn/amnezia-client/blob/4f0fa34449439428619aeb89d6d8622671dffbbb/client/server_scripts/awg/template.conf) | Byte-identical copy; no modifications |
| `internal/awg/template.conf` | [`client/server_scripts/awg/template.conf`](https://github.com/amnezia-vpn/amnezia-client/blob/4f0fa34449439428619aeb89d6d8622671dffbbb/client/server_scripts/awg/template.conf) | Byte-identical go:embed copy of upstream/awg/template.conf; equality enforced by TestEmbeddedTemplateMatchesUpstream |
| `upstream/awg/start.sh` | [`client/server_scripts/awg/start.sh`](https://github.com/amnezia-vpn/amnezia-client/blob/4f0fa34449439428619aeb89d6d8622671dffbbb/client/server_scripts/awg/start.sh) | Derivative work; one-line change (see below) |
| `scripts/run-container.sh` | [`client/server_scripts/awg/run_container.sh`](https://github.com/amnezia-vpn/amnezia-client/blob/4f0fa34449439428619aeb89d6d8622671dffbbb/client/server_scripts/awg/run_container.sh) | Derivative work; adapted docker run flags/comments; deviations documented in `docs/integration-decisions.md` §2 |
| `Dockerfile` — upstream-marked block | [`client/server_scripts/awg/Dockerfile`](https://github.com/amnezia-vpn/amnezia-client/blob/4f0fa34449439428619aeb89d6d8622671dffbbb/client/server_scripts/awg/Dockerfile) | Derived block (see below) |

### Modifications

- `upstream/awg/start.sh`: the upstream line `tail -f /dev/null` is replaced by
  `exec /opt/amnezia/bin/awg-panel`. All other lines are unchanged. The image
  also builds a derived `/opt/amnezia/start.sh` from this file with parameter
  literals substituted at build time.
- `Dockerfile`, upstream-marked block: the block reproduces the upstream
  `FROM`, `LABEL`, package installation, `/opt/amnezia` stub, sysctl/limits,
  `ENTRYPOINT`, and `CMD` commands. Project changes are the base-image digest
  pin on the `FROM` line
  (`amneziavpn/amneziawg-go:latest@sha256:e6ac67745f024e3e41a4897b8e72f090cd15c375e42c7e3e6f9c981e057edafd`),
  project comments, the OCI license label and license/notice copies added for
  distribution, and project additions outside the upstream block that override
  the upstream `start.sh` stub and add the panel binary. The upstream commands
  themselves are unchanged.

### Scope notes

The other integration files were audited for copied upstream code and remain
original code under the MIT license:

- `scripts/replace-vars.sh` is an independent shell implementation of the
  literal `$KEY` substitution behavior documented for `SshSession::replaceVars`;
  no upstream code was copied.
- `deploy/awg-defaults.env` records parameter values.
- `scripts/init-container.sh` orchestrates the unmodified
  `configure_container.sh`.

## Bundled assets

- **Inter** and **JetBrains Mono** — SIL Open Font License 1.1. The font files
  and their license texts are bundled under `internal/web/static/fonts/`
  (`LICENSE-Inter.txt`, `LICENSE-JetBrainsMono.txt`). The image built from this
  Dockerfile installs both license texts under
  `/usr/share/licenses/amnezia-ui/fonts/`.
- **htmx** — 0BSD. Bundled at `internal/web/static/vendor/htmx.min.js`; the
  0BSD license requires no attribution notice.

## Official AmneziaWG base image

The image built from this Dockerfile carries the licenses described in this notice: the
Amnezia client-derived files and Dockerfile block are GPL-3.0-only, the original code of
this repository is MIT, and the official AmneziaWG base image adds GPL-2.0
components. It is built
`FROM` [`amneziavpn/amneziawg-go`](https://hub.docker.com/r/amneziavpn/amneziawg-go)
with a digest pinned in `Dockerfile`. That base image supplies the AmneziaWG
userspace runtime and the `awg`/`awg-quick` tools and is included in the
published image; it is third-party material, not original code of this
repository, and is not relicensed by this repository.

The base image distributes components under their own upstream licenses. Its
source repositories and license texts are:

- [`amnezia-vpn/amneziawg-go`](https://github.com/amnezia-vpn/amneziawg-go) —
  MIT License
  ([LICENSE](https://github.com/amnezia-vpn/amneziawg-go/blob/master/LICENSE));
- [`amnezia-vpn/amneziawg-tools`](https://github.com/amnezia-vpn/amneziawg-tools) —
  GPL-2.0
  ([COPYING at v3.1.20260812](https://github.com/amnezia-vpn/amneziawg-tools/blob/v3.1.20260812/COPYING)).
  The pinned core sources (for example `src/config.c` and `src/setconf.c`)
  carry `SPDX-License-Identifier: GPL-2.0 OR MIT` headers; this notice records
  the conservative GPL-2.0 option;
- the Alpine Linux base image and its packages — under their respective
  licenses.

The image built from this Dockerfile contains the GPL-2.0-only and GPL-3.0-only
texts under `/usr/share/licenses/amnezia-ui/LICENSES/` as `GPL-2.0-only.txt` and
`GPL-3.0-only.txt`.

The Amnezia client project that supplies the upstream scripts and the
Dockerfile-derived block is GPL-3.0-only; see the section above. The image
built from this Dockerfile therefore contains MIT-licensed original code,
GPL-3.0-only Amnezia client-derived material, and GPL-2.0 base-image
components, in addition to other base-image packages under their respective
licenses. The OCI image label on images built from this Dockerfile summarizes
the three main licenses as `MIT AND GPL-2.0-only AND GPL-3.0-only`.
