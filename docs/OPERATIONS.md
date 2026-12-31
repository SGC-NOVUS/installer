---
id: installer-operations
title: Operations & Edge Topologies
description: Production operating guide for external PostgreSQL, custom TLS, IP-only installs, air-gapped constraints, automation limits, and master.sealed hardware migration.
sidebar_position: 10
cluster: novus-os
category: installer-operations
order: 100
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Operations & Edge Topologies

This guide covers non-default deployment topologies, operational constraints, and day-0/day-1 considerations for `novus-installer`.

## External PostgreSQL 18

When deploying with managed PostgreSQL (e.g., cloud Flexible Server or dedicated DB cluster):

1. Pre-create the three databases (`novus_os`, `novus_id`, `novus_sd`) or ensure the migration role has `CREATEDB`. Step 5 executes `CREATE DATABASE ... \gexec` with `|| true`, so missing privileges can pass silently until Step 10 (`migrate-postgres.sh`) fails.
2. Verify network connectivity and TLS mode (`sslmode=require` or `verify-full`) from the target host before starting the wizard.
3. Understand migration mode: external installs invoke `migrate-postgres.sh` with `MIGRATE_AS_DATABASE_OWNER=0` and `GRANT_PANEL_RUNTIME=0`, connecting directly via DSNs. Ensure the panel/IdP database roles already have the schema/table privileges required by `database/migrations_pg/`.
4. Verify `/etc/novus/manifest.json`: on `v0.2.4-dev+`, `db_target` records the actual external `host:port` (older releases hardcoded `"localhost"`).

## Custom TLS & Reverse Proxy Topologies

- **Custom certificates (`custom` mode):** Paste the fullchain certificate and private key in the wizard. They are written to `/etc/novus/ssl/<domain>.{crt,key}` (`0600`) and shared across `<domain>` and `id.<domain>`, so ensure the certificate includes **both** hostnames in its SAN list.
- **Let's Encrypt (`letsencrypt` / `cloudflare`):** Both Certbot invocations include `-d <domain> -d id.<domain>`. Ensure DNS resolves for both hostnames prior to starting Step 8.
- **Upstream load balancer / CDN proxy:** The installer configures `NOVUS_PANEL_TRUSTED_PROXY_IP=127.0.0.1` for local Nginx. If another reverse proxy sits in front of Nginx, update Nginx real-IP handling and trusted proxy settings in `novus-panel.env` after installation.
- **IP-only hosts:** Bare IP targets silently downgrade SSL mode to `none` (HTTP) unless `custom` is selected. However, `novus-id.env` still writes `https://` issuer/portal URLs. Always use a real DNS name for production deployments, especially when WebAuthn Passkeys and OIDC are used.

## Air-Gapped / Offline Environments

`novus-installer` is **not** fully air-gap-ready today:

1. **Browser CDN assets:** `web/dist/index.html` loads Vue 3, `vue-i18n`, `xterm`, and Google Fonts from public CDNs (`cdn.jsdelivr.net`, `fonts.googleapis.com`). An offline browser cannot render the wizard.
2. **External IP discovery:** `detectHostHint()` makes 2-second HTTPS requests to `https://api.ipify.org` and `https://ifconfig.me/ip`. It falls back cleanly to local IPv4 addresses when unreachable.
3. **APT & PGDG repositories:** Steps 1–4 require Debian/Ubuntu and PostgreSQL PGDG repository access (or local mirrors).
4. **Release downloads:** Override `NOVUS_INSTALLER_PANEL_RELEASE_URL` and `NOVUS_INSTALLER_AGENT_BINARY_URL` to point at an internal HTTPS artifact mirror if GitHub Releases is unreachable.

## Headless / Unattended Automation

There is **no** CLI-only, YAML-config, or unattended install flag in `v0.2.4-dev`. If automated provisioning is required in a controlled lab:

- Run `novus-installer --listen 127.0.0.1:8080`, capture the printed token from stdout, authenticate via `GET /?token=<token>` to obtain the cookie, and submit a validated JSON body to `POST /api/setup` (see [API](API.md)) while monitoring `GET /api/stream`.
- Because token parsing and wizard semantics may evolve, treat scripted calls to `POST /api/setup` as temporary automation rather than a stable public CLI contract.

## Upgrades & Post-Install Operations

- The installer does **not** perform in-place upgrades of `novus-panel`, `novus-id`, or `novus-agent`.
- Upgrade `novus-agent` via `novus-panel` (gRPC `UpdateAgent`) or the checksum-verified agent update procedure in `agent-core/docs/DEPLOYMENT.md`.
- Upgrade `novus-panel` and `novus-id` using the release runbooks in `panel-core/docs/operators/`.

## Hardware Migration & `master.sealed`

Because `NOVUS_HYBRID_AUTO_UNSEAL_V1` binds `/etc/novus/secrets/master.sealed` to `SHA-256(machine_id + primary_mac)`:

- Replacing the primary NIC, changing MAC addresses on a cloud VM, or cloning the disk to a new host with a different `/etc/machine-id` prevents automatic unsealing on boot.
- Keep an offline copy of the raw master key (or follow the `panel-core` key-rotation / re-seal runbook with `novus-panel rotate-master-key`) before migrating hardware or hypervisors.
