---
id: installer-reference
title: Installer Reference
description: Authoritative reference for CLI flags, environment variables, systemd resource profiles, ports, UFW rules, system users, and host paths created by novus-installer.
sidebar_position: 5
cluster: novus-os
category: installer-reference
order: 50
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Installer Reference

Single-page technical reference verified directly against `cmd/installer/main.go`, `internal/preflight/preflight.go`, and `internal/orchestrator/runner.go`.

## CLI Flags

The binary `./novus-installer` has **no subcommands** and accepts four flags:

| Flag | Type | Default | Behavior |
| --- | --- | --- | --- |
| `--listen` | `string` | `:8080` | HTTP bind address for the wizard (use `127.0.0.1:8080` with an SSH tunnel) |
| `--dev` | `bool` | `false` | Downgrades OS, RAM, disk, and port (`80`/`443`) preflight failures to warnings; root UID 0 stays mandatory; disables self-removal; rollback uses no-op `hardCleanup()` |
| `--dry-run` | `bool` | `false` | Simulates commands and local actions (`1s` delay per step); disables self-removal |
| `--version` | `bool` | `false` | Prints `novus-installer <version>` (with commit and build date on release builds) and exits |

## Runtime Environment Variables

These are the exact environment variables read by `os.Getenv` in `novus-installer`:

| Variable | Status | Default | Purpose |
| --- | --- | --- | --- |
| `NOVUS_INSTALLER_PANEL_RELEASE_URL` | Active | `https://github.com/SGC-NOVUS/panel/releases/latest/download/novus-panel-go-linux-{amd64,arm64}.tar.gz` | Overrides Panel Go release tarball URL |
| `NOVUS_INSTALLER_AGENT_BINARY_URL` | Active | `https://github.com/SGC-NOVUS/agent/releases/latest/download/novus-agent-linux-{amd64,arm64}` | Overrides Agent binary download URL |
| `NOVUS_INSTALLER_GITHUB_PAT` | Active | *(empty)* | Fallback GitHub PAT; sent as `Authorization: token ...` **only** if `panelReleaseURL` contains `api.github.com` |
| `NOVUS_INSTALLER_MODULE_REGISTRY_URL` | Active | `https://raw.githubusercontent.com/SGC-NOVUS/modules/main/registry/index.json` | Written as `MODULE_REGISTRY_URL` in `/etc/novus/secrets/novus-panel.env` (fallback env: `MODULE_REGISTRY_URL`) |
| `NOVUS_INSTALLER_MODULE_BOOTSTRAP_POOL` | **Dead code** | — | Read only in unused `resolveInstallerModuleBootstrapPool()` (fallback: `MODULE_REGISTRY_ALLOWED_MODULES`); has no effect |

### Note on `NOVUS_AGENT_RESOURCE_PROFILE`

`NOVUS_AGENT_RESOURCE_PROFILE` is **not** read from the installer's process environment. Step 14 always writes `NOVUS_AGENT_RESOURCE_PROFILE="standard"` into `/etc/novus/novus-agent.env`, which is evaluated by `/etc/systemd/system/novus-agent.service.d/20-resource-profile.conf`:

| Profile | `MemoryMax` | `CPUQuota` | `TasksMax` |
| --- | --- | --- | --- |
| `tiny` | `128M` | `20%` | `1024` |
| `standard` *(default)* | `256M` | `40%` | `2048` |
| `performance` | `512M` | `80%` | `4096` |

To change the profile after installation:

```bash
sudo sed -i 's/^NOVUS_AGENT_RESOURCE_PROFILE=.*/NOVUS_AGENT_RESOURCE_PROFILE="performance"/' /etc/novus/novus-agent.env
sudo systemctl daemon-reload
sudo systemctl restart novus-agent
```

## Ports & UFW Matrix

| Port / Protocol | Service | Bind | Preflight Checked | UFW Rule Added |
| --- | --- | --- | --- | --- |
| `22/tcp` | OpenSSH | host | No | `ALLOW` |
| `80/tcp` | Nginx HTTP / ACME | `0.0.0.0:80` | **Yes** | `ALLOW` |
| `443/tcp` | Nginx HTTPS | `0.0.0.0:443` | **Yes** | `ALLOW` |
| `8080/tcp` | Installer Web UI *(temporary)* | `--listen` (`:8080`) | No | Not opened |
| `8080/tcp` | `novus-agent` HTTP/WS/Probes | `127.0.0.1:8080` | No | Localhost only |
| `9443/tcp` | `novus-agent` gRPC mTLS | `127.0.0.1:9443` | No | `ALLOW` |
| `18086/tcp` | `novus-id` OIDC HTTP | `127.0.0.1:18086` | No | Localhost only |
| `18087/tcp` | `novus-panel` Control-Plane HTTP | `127.0.0.1:18087` | No | Localhost only |
| `5432/tcp` | PostgreSQL 18 | Unix socket / `5432` | No | Localhost only (local mode) |

## Filesystem Map on Target Host

| Path | Mode / Owner | Description |
| --- | --- | --- |
| `/usr/local/bin/novus-panel` | `0755 root:root` | Control-plane binary (embedded SPA/PWA) |
| `/usr/local/bin/novus-id` | `0755 root:root` | Standalone OIDC IdP binary (embedded SPA) |
| `/usr/local/bin/novus-agent` | `0755 root:root` | Host agent daemon binary |
| `/opt/novus-deploy/{deploy,database}` | `0755` | Migration scripts and PostgreSQL SQL files |
| `/var/lib/novus-panel/` | `0700 novus:novus` | Panel `StateDirectory` / `WorkingDirectory` |
| `/var/lib/novus/volumes/{games,service,web}` | `0755` | Canonical persistent instance volumes |
| `/www/sites/` | `0755` | Classic host-level websites |
| `/etc/novus/manifest.json` | `0600` | Bootstrap manifest (`schema_version: "1.1"`) |
| `/etc/novus/installer-audit.log` | `0600` | JSON-lines installer audit log (no rotation) |
| `/etc/novus/agent.yaml` | `0600` | AES-256-GCM encrypted agent pairing state |
| `/etc/novus/novus-agent.env` | `0600` | Agent runtime environment variables |
| `/etc/novus/secrets/` | `0750 root:novus` | Control-plane & IdP secrets directory |
| `/etc/novus/secrets/novus-panel.env` | `0640 root:novus` | Panel environment |
| `/etc/novus/secrets/novus-id.env` | `0640 root:novus_id` | IdP environment |
| `/etc/novus/secrets/master.sealed` | `0640 root:novus` | Hardware-bound sealed master key |
| `/etc/novus/secrets/master.sealed.next` | `0600` | Empty placeholder for future rotation |
| `/etc/novus/secrets/module_registry_public_keys.json` | `0640 root:novus` | Embedded Ed25519/RSA verification key (`sgc-novus-modules`) |
| `/etc/novus/panel-go/node.kek` | `0600 novus:novus` | 32-byte base64 node credential KEK |
| `/etc/novus/id-go/active.pem` | `0600 novus_id:novus_id` | RSA-2048 PKCS#8 OIDC signing key |
| `/etc/novus/tls/` | `0755` / keys `0600` | Internal ECDSA P-256 CA, agent cert/key, panel-client cert/key |
| `/etc/novus/ssl/<domain>.{crt,key}` | `0600` | Custom TLS assets (`custom` SSL mode only) |
| `/root/.secrets/certbot/cloudflare.ini` | `0600` | Cloudflare DNS API token (`cloudflare` SSL mode only) |
| `/etc/nginx/sites-available/novus-installer.conf` | `0644` | Generated Nginx vhost config (symlinked in `sites-enabled/`) |
| `/etc/apt/sources.list.d/pgdg.list` | `0644` | PostgreSQL PGDG APT source |
| `/etc/systemd/system/novus-{id,panel,agent}.service` | `0644` | Generated systemd service units |
| `/etc/systemd/system/novus-agent.service.d/20-resource-profile.conf` | `0644` | Resource quota drop-in for `novus-agent` |

## System Users & Systemd Units

- **`novus`** (`--system --no-create-home --shell /usr/sbin/nologin`) — runs `novus-panel.service` with `LoadCredential=master.sealed:/etc/novus/secrets/master.sealed` and `--production`.
- **`novus_id`** (`--system --no-create-home --shell /usr/sbin/nologin`) — runs `novus-id.service` with `ExecStartPre=/usr/local/bin/novus-id --check`.
- **`root`** — runs `novus-agent.service` (manages Docker, Nginx, UFW, Fail2Ban, systemd, VFS volumes).
