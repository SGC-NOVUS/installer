---
id: installer-readme
title: NOVUS Installer
description: Ephemeral Go bootstrapper for deploying the NOVUS-OS control plane, identity provider, and local agent on Linux hosts.
sidebar_position: 0
cluster: novus-os
category: installer-general
order: 1
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# NOVUS Installer (`novus-installer`)

`novus-installer` is the ephemeral bootstrapper for deploying the Go-based **NOVUS-OS** stack on a clean Linux host:

- **`novus-panel`** — control-plane server with embedded Vue 3.5 / Vite 8 / Tailwind CSS 4.3 SPA/PWA (`127.0.0.1:18087`)
- **`novus-id`** — standalone OIDC identity provider with embedded account portal (`127.0.0.1:18086`)
- **`novus-agent`** — local host data-plane daemon with mTLS gRPC listener (`127.0.0.1:9443`)
- **PostgreSQL 18** (local PGDG installation or external PostgreSQL server) with databases `novus_os`, `novus_id`, and `novus_sd`
- **Nginx reverse proxy**, **Fail2Ban**, **UFW**, **Certbot**, internal **ECDSA P-256 mTLS CA**, and hardware-bound **`master.sealed`**

Once installation completes in production mode (without `--dev` or `--dry-run`), the installer emits the completion event, removes its own executable via `os.Executable()`, and shuts down cleanly after a short grace window. It never stays resident as a control-plane service.

> **Current Version:** `0.2.4-dev` (`go.mod`: Go `1.26.0`, release CI toolchain: Go `1.27.5`)  
> **Repository boundary:** Bootstrap only. Post-install administration belongs to `panel-core` and `agent-core`.

## Documentation Map

| Guide | Audience | Contents |
| --- | --- | --- |
| [Documentation Index](docs/README.md) | All | Complete map of installer guides and status notes |
| [Getting Started](docs/GETTING_STARTED.md) | First-time users, admins | Prerequisites, DNS, SSH tunnel launch, 7-step wizard walkthrough, credentials export, first login |
| [Architecture](docs/ARCHITECTURE.md) | Architects, SREs | Pipeline diagram, `master.sealed`, internal mTLS CA, UUIDv7 pre-pairing, self-removal |
| [Installation Steps](docs/INSTALL_STEPS.md) | Operators, SREs | Exact 17 mandatory + 3 conditional steps mapped to `runner.go`, files, users, permissions |
| [Operations](docs/OPERATIONS.md) | Sysadmins, SREs | External PostgreSQL, custom TLS, IP-host behavior, air-gapped limits, hardware migration |
| [Reference](docs/REFERENCE.md) | Operators, developers | CLI flags, environment variables, ports/UFW, filesystem map, systemd units |
| [HTTP & WebSocket API](docs/API.md) | Developers, automation | Exact endpoints, cookie auth, `SetupRequest` schema, WS frames, 11 integration providers |
| [Embedded Web UI](docs/FRONTEND.md) | Developers | `web/dist` architecture, CDN dependencies, 7 wizard steps, locales, UI caveats |
| [Security](docs/SECURITY.md) | Security teams, admins | Threat model, token/cookie properties, download integrity gaps, key backup checklist |
| [Rollback & Manual Cleanup](docs/ROLLBACK.md) | SREs | `softCleanup` vs no-op `hardCleanup`, preserved resources, manual uninstall checklist |
| [Troubleshooting](docs/TROUBLESHOOTING.md) | All | Preflight, PostgreSQL, Certbot, health check, mTLS pairing, step 16 errors, logs |
| [Development](docs/DEVELOPMENT.md) | Contributors | Dependencies, 91 unit tests, CI/CD workflows, release builds with `-ldflags -X` |

## System Requirements

| Requirement | Verified Value (`preflight.go`) | Notes |
| --- | --- | --- |
| **OS** | Ubuntu `22.04`, `24.04`, `26.04`, `26.10` or Debian `12`, `13` | Linux only; other versions fail unless `--dev` is passed |
| **Architecture** | `linux/amd64`, `linux/arm64` | Static binaries (`CGO_ENABLED=0`) |
| **Privileges** | `root` (`UID 0`) | Mandatory in **all** modes, including `--dev` and `--dry-run` |
| **RAM** | `>= 2 GiB` | Warning-only in `--dev` |
| **Free disk on `/`** | `>= 10 GiB` | Warning-only in `--dev` |
| **Free TCP ports** | `80`, `443` | Tested during preflight; `8080`, `9443`, `18086`, `18087`, `5432` are not bind-tested yet |
| **DNS records** | `panel.domain.com` and `id.domain.com` pointing to host IP | Required for TLS certificates via Let's Encrypt / Cloudflare |
| **CLI tools checked** | `ssh`, `sudo`, `jq`, `openssl` | Missing tools emit warnings in all modes |

## Quick Start

1. Download the release binary and `checksums.txt`, then verify integrity before running:

```bash
curl -fL "https://github.com/SGC-NOVUS/installer/releases/download/v0.2.4-dev/novus-installer-linux-amd64" -o novus-installer
curl -fL "https://github.com/SGC-NOVUS/installer/releases/download/v0.2.4-dev/checksums.txt" -o checksums.txt
grep novus-installer-linux-amd64 checksums.txt | sed 's/novus-installer-linux-amd64/novus-installer/' | sha256sum -c -
chmod +x novus-installer
```

2. Bind the bootstrap UI to localhost and access it through an SSH tunnel (recommended because the installer HTTP server does not terminate TLS):

```bash
# On the target server
sudo ./novus-installer --listen 127.0.0.1:8080

# From your workstation
ssh -L 8080:127.0.0.1:8080 user@panel.domain.com
```

3. Open the printed URL (`http://127.0.0.1:8080/?token=<32-hex-token>`) in your browser and follow the 7-step wizard documented in [Getting Started](docs/GETTING_STARTED.md).

4. Download `novus-credentials.txt` during installation or on the completion screen, then sign in as **`NID-0000000`** (`global_admin`).

## CLI Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--listen` | `:8080` | HTTP bind address for the wizard (e.g., `127.0.0.1:8080` or `127.0.0.1:8099`) |
| `--dev` | `false` | Downgrades OS, RAM, disk, and port (`80`/`443`) preflight failures to warnings; disables self-removal |
| `--dry-run` | `false` | Simulates commands and actions without mutating the host; disables self-removal |
| `--version` | `false` | Prints `novus-installer <version>` and exits |

## Known Limitations (Current Baseline `v0.2.4-dev`)

- **No headless / unattended install mode** and no built-in `uninstall`, `upgrade`, or `repair` CLI subcommands.
- **Step 16 conditional tasks fail in Go mode:** selecting Restore, Security Entrance / Integrations, or Cloudflare KMS (`tier2_cloudflare_zero_disk_kms`) invokes a removed PHP helper and returns `legacy_php_bootstrap_removed`. Configure integrations and security settings via `novus-panel` after installation.
- **TPM2 sealing** (`tier3_tpm2_hardware_sealing`) does not implement hardware TPM sealing logic yet.
- **Browser CDN dependencies:** the embedded UI loads Vue 3, `vue-i18n`, `xterm`, and fonts from public CDNs, which breaks air-gapped browser sessions.
- **Download verification gap:** while you should verify `novus-installer` itself against `checksums.txt`, the installer currently validates downloaded `novus-panel` / `novus-agent` artifacts only by minimum file size and `tar -tzf` readability (not SHA-256 or signature).
- **Resource profile variable:** `NOVUS_AGENT_RESOURCE_PROFILE` is **not** read from the installer's process environment. The installer writes `NOVUS_AGENT_RESOURCE_PROFILE="standard"` into `/etc/novus/novus-agent.env`, which the systemd drop-in script uses (`tiny`, `standard`, `performance`). See [Reference](docs/REFERENCE.md).

## License

Proprietary — Copyright (c) 2026 SGC NOVUS. All rights reserved. See [LICENSE](LICENSE).
