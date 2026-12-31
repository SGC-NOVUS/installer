---
id: installer-steps
title: Installation Steps Reference
description: Exact breakdown of all 17 mandatory and 3 conditional steps executed by novus-installer, mapped to commands, filesystem paths, users, and rollback hooks.
sidebar_position: 4
cluster: novus-os
category: installer-architecture
order: 40
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Installation Steps Reference

Every step in `internal/orchestrator/runner.go` runs inside a PTY via `bash -lc` with a **15-minute timeout** per step (or as a local Go action). All mandatory steps run sequentially; steps 16a–16c are conditional.

## Complete Pipeline Table

| # | Step | Rollback Hook | Primary Side Effects |
| ---: | --- | --- | --- |
| 1 | Clean APT cache & incompatible repos | No | Removes `ondrej*.list`, `sury-php.list`, `mariadb*.list`; runs `apt-get update` |
| 2 | System dependencies | No | Runs `dpkg --configure -a`, clears locks, installs `curl wget git tar gzip unzip rsync jq openssl ca-certificates gnupg ufw` |
| 3 | PostgreSQL PGDG repository | No | Downloads `ACCC4CF8.asc`, writes `/etc/apt/sources.list.d/pgdg.list`, runs `apt-get update -qq` |
| 4 | Stack packages & system users | No | Installs `nginx fail2ban ufw certbot python3-certbot-nginx python3-certbot-dns-cloudflare openssh-server` + `postgresql` (local, unless `pg_lsclusters` already shows a cluster) / `postgresql-client` (external); creates system users `novus` and `novus_id` (`--no-create-home --shell /usr/sbin/nologin`); creates runtime directories; enables `postgresql` (local) and `nginx` |
| 5 | Configure PostgreSQL | No | Local: executes `/tmp/novus_pg_setup.sql` via `sudo -u postgres psql -v ON_ERROR_STOP=1`, creates `NOSUPERUSER NOCREATEDB NOCREATEROLE` roles `novus_panel`, `novus_id`, `novus` (peer auth) and DBs `novus_os`, `novus_id`, `novus_sd` (or custom names), grants `CONNECT`. External: runs `CREATE DATABASE ... \gexec` with `|| true` |
| 6 | Services & UFW firewall | No | Enables `postgresql`, `nginx`, `fail2ban` (`|| true`); configures UFW default deny incoming / allow outgoing; allows `22/tcp`, `80/tcp`, `443/tcp`, `9443/tcp` (does **not** open `8080/tcp`); runs `ufw --force enable` (`|| true`) |
| 7 | Install `novus-agent` binary | No | Downloads binary from `NOVUS_INSTALLER_AGENT_BINARY_URL` (default `SGC-NOVUS/agent` latest release) to `/tmp/novus-agent`, verifies size `>= 1024` bytes (no checksum/signature verification yet), installs `0755` to `/usr/local/bin/novus-agent` |
| 8 | Nginx reverse proxy & SSL | **Yes** | Writes `/etc/nginx/sites-available/novus-installer.conf`, symlinks into `sites-enabled/`, removes `sites-enabled/default`. Configures `<domain>` → `127.0.0.1:18087` and (for non-IP hosts) `id.<domain>` → `127.0.0.1:18086` (`location = /health { return 404; }`). Runs Certbot with **`-d <domain> -d id.<domain>`** (`letsencrypt` or `cloudflare`), writes custom cert (`custom`), or leaves HTTP (`none` / IP host). |
| 9 | Deploy Panel Go binaries | No | Downloads `novus-panel-go-linux-{amd64,arm64}.tar.gz` (with optional `NOVUS_INSTALLER_GITHUB_PAT` only for `api.github.com` URLs), checks size `>= 10 KiB` and `tar -tzf` (no checksum/signature yet), installs `/usr/local/bin/{novus-panel,novus-id}` (`0755`), copies `deploy/` and `database/` to `/opt/novus-deploy/` |
| 10 | PostgreSQL migrations | No | Executes `/opt/novus-deploy/deploy/migrate-postgres.sh` with `NOVUS_PG_MIGRATIONS_DIR=/opt/novus-deploy/database/migrations_pg` (local: `sudo -u postgres`, `MIGRATE_AS_DATABASE_OWNER=1 GRANT_PANEL_RUNTIME=1`, plus `novus-id-postgres-grants.sql`; external: `0`/`0` via DSNs) |
| 11 | Secrets, `master.sealed`, mTLS CA & env | No | Seals 32-byte master key to `/etc/novus/secrets/master.sealed` (`0640 root:novus`), creates empty `master.sealed.next` (`0600`), writes embedded registry key `module_registry_public_keys.json` (`0640 root:novus`), writes `novus-panel.env` (`0640 root:novus`) and `novus-id.env` (`0640 root:novus_id`), generates ECDSA P-256 CA/certs in `/etc/novus/tls/`, generates `/etc/novus/panel-go/node.kek` and `/etc/novus/id-go/active.pem` if absent |
| 12 | Systemd setup (`novus-id`, `novus-panel`) | No | Writes hardened units (`/etc/systemd/system/novus-id.service` with `ExecStartPre=/usr/local/bin/novus-id --check`, `/etc/systemd/system/novus-panel.service` with `LoadCredential=master.sealed:...` and `--production`), runs `daemon-reload`, `enable`, `restart` |
| 13 | Health check | No | Polls `GET http://127.0.0.1:18087/api/health` with `Host: <domain>`, up to **20 attempts** (5s request timeout, 1s sleep). Fails only on `502`/`503`/`504`, timeout, or connection error; treats other HTTP statuses (including `404`/`500`) as reachable |
| 14 | Local Agent bootstrap & `panel_nodes` sealing | No | Generates UUIDv7 `agentUUID` + 32-byte `stateKey`, writes encrypted `/etc/novus/agent.yaml` (`0600`) and `/etc/novus/novus-agent.env` (`0600`), upserts `NOVUS_LOCAL_AGENT_ID` into `novus-panel.env`, installs `novus-agent.service` + `20-resource-profile.conf`, enables/starts `novus-agent`, inserts local node into `panel_nodes`, executes `novus-panel seal-node-grpc-secrets --apply && novus-panel seed-ref-options \|\| true` |
| 15 | Create initial NOVUS-ID admin | No | Hashes password with bcrypt (`DefaultCost`, max 72B), inserts `NID-0000000` with role `global_admin` into `novus_id`, updates `nomenclature_counters`, runs `systemctl restart novus-panel` |
| 16a | *(Conditional: `install_mode=restore`)* Restore bundle | No | **Unavailable in Go mode:** fails with `legacy_php_bootstrap_removed` |
| 16b | *(Conditional: integrations/security entrance set)* Configure runtime | No | **Unavailable in Go mode:** fails with `legacy_php_bootstrap_removed` |
| 16c | *(Conditional: `tier2_cloudflare_zero_disk_kms`)* Deploy Cloudflare KMS | No | **Unavailable in Go mode:** fails with `legacy_php_bootstrap_removed` |
| 17 | Strip setup artifacts | No | Deletes `/tmp/novus-panel-go.tar.gz`, `/tmp/novus_panel_extract`, `/tmp/novus_pg_setup.sql`, ensures `0755` on `/usr/local/bin/{novus-panel,novus-id}` |
| 18 | Canonical bootstrap manifest | **Yes** | Writes `/etc/novus/manifest.json` (`0600`, `schema_version: "1.1"`, `db_target`: `"localhost"` for local or `host:port` for external, `panel_version: "latest"`) |

## Generated Nginx Details (Step 8)

- **Panel vhost (`<domain>`):** proxies to `http://127.0.0.1:18087` with WebSocket upgrade headers and a `600s` read timeout on `os-lifecycle/(apply|major-upgrade|snapshots)` endpoints.
- **Identity vhost (`id.<domain>`):** created only for non-IP hostnames; proxies to `http://127.0.0.1:18086` and denies external `GET /health` with `404`.
- **Error pages note:** the generated template references `/404.html`, `/502.html`, `/50x.html`, and `/error.html` without setting a `root` or creating those files. Add custom static assets if desired.
- **TLS SAN behavior (`v0.2.4-dev+`):** both `letsencrypt` and `cloudflare` Certbot invocations pass `-d <domain> -d id.<domain>`, so the certificate stored at `/etc/letsencrypt/live/<domain>/fullchain.pem` covers both vhosts.

## Generated Environment Files (Step 11 & Step 14)

### `/etc/novus/secrets/novus-panel.env` (`0640 root:novus`)

Key variables written: `NOVUS_PANEL_HTTP_ADDR=127.0.0.1:18087`, `NOVUS_PANEL_TRUSTED_PROXY_IP=127.0.0.1`, `NOVUS_PANEL_ENV_FILE=/dev/null`, `NOVUS_POSTGRES_DSN`, `NOVUS_ID_POSTGRES_DSN`, `NOVUS_PTY_ALLOWED_ORIGINS`, `NOVUS_NODE_SECRET_KEK_FILE`, `NOVUS_PANEL_UUID` (UUIDv7), `NOVUS_LOCAL_AGENT_ID` (added at step 14), `NOVUS_AGENT_SHARED_SECRET`, `NOVUS_AGENT_GRPC_ENDPOINT=127.0.0.1:9443`, `NOVUS_AGENT_TLS_SERVER_NAME=localhost`, mTLS cert/CA paths, `NOVUS_PANEL_JWT_SECRET`, `NOVUS_PTY_TICKET_SECRET`, `NOVUS_LICENSE_ENFORCEMENT=off`, `NOVUS_SSL_MODE`, `NOVUS_MASTER_KEY_BACKEND`, `MODULE_REGISTRY_URL`, `MODULE_REGISTRY_SIGNATURE_KEYS_FILE`, and optional `NOVUS_CLOUDFLARE_KMS_SHARED_SECRET_FILE`.

### `/etc/novus/secrets/novus-id.env` (`0640 root:novus_id`)

Key variables written: `NOVUS_ID_HTTP_ADDR=127.0.0.1:18086`, `NOVUS_ID_ISSUER=https://id.<domain>`, `NOVUS_ID_POSTGRES_DSN`, `NOVUS_ID_SIGNER_FILE=/etc/novus/id-go/active.pem`, `NOVUS_ID_PORTAL_URL=https://<domain>/ru/account`, `NOVUS_ID_PUBLIC_SITE_URL=https://<domain>`.

### `/etc/novus/novus-agent.env` (`0600`)

Key variables written: `NOVUS_AGENT_GRPC_LISTEN=127.0.0.1:9443`, mTLS paths, `DOCKER_SOCKET`, `STATE_FILE=/etc/novus/agent.yaml`, `STATE_ENCRYPTION_KEY`, `PANEL_URL`, `SHARED_SECRET`, `NOVUS_AGENT_RESOURCE_PROFILE="standard"`, `NOVUS_AGENT_VFS_POLICY_MODE="scoped_runtime"`.
