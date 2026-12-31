---
id: installer-rollback
title: Rollback & Manual Cleanup
description: Exact rollback behavior on installation failure (softCleanup vs no-op hardCleanup), what remains on the host, and complete manual uninstall/reinstall instructions.
sidebar_position: 9
cluster: novus-os
category: installer-operations
order: 90
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Rollback & Manual Cleanup

`novus-installer` uses a **non-destructive rollback policy** designed to protect co-hosted websites, databases, and TLS certificates. It has **no** built-in `--uninstall`, `--upgrade`, or `--repair` CLI subcommands.

## Automatic Rollback Behavior on Failure

When a step fails or the installer context is cancelled:

1. **Per-step rollback hooks run only if at least one completed step registered a `Rollback` handler.** In `v0.2.4-dev`, only **two** steps define rollback hooks:
   - Step 8 (**Nginx reverse proxy & SSL**): removes the generated Nginx site config.
   - Step 18 (**Canonical Bootstrap Manifest**): removes `/etc/novus/manifest.json`.
   *(If failure occurs before Step 8 completes, step rollback hooks do not trigger, though `softCleanup()` runs when triggered from a failed rollback path.)*
2. **`softCleanup()` removes specific Go deployment artifacts:**
   - Stops `novus-panel`, `novus-id`, and `novus-agent`.
   - Removes `/usr/local/bin/{novus-panel,novus-id,novus-agent}`, their systemd unit files, generated `.env` files, `/etc/novus/agent.yaml`, `/etc/novus/manifest.json`, and the generated Nginx site symlink/file.
3. **`hardCleanup()` (`--dev` mode) is intentionally a no-op:** it preserves system packages (`nginx`, `postgresql`, `certbot`, `fail2ban`) so rollback cannot break co-hosted workloads.
4. **Databases are never dropped automatically.**

## Artifacts Preserved by Automatic Rollback

The following are **not** deleted by automatic rollback and must be cleaned manually if you want a clean slate:

- `/etc/novus/tls/` (ECDSA P-256 internal mTLS CA and leaf certificates)
- `/etc/systemd/system/novus-agent.service.d/20-resource-profile.conf`
- `/etc/novus/installer-audit.log`
- `/root/.secrets/certbot/cloudflare.ini` and `/etc/letsencrypt/live/<domain>/`
- `/etc/novus/ssl/<domain>.{crt,key}`
- `/opt/novus-deploy/` and `/var/lib/novus-panel/` and `/var/lib/novus/volumes/`
- PostgreSQL cluster, databases (`novus_os`, `novus_id`, `novus_sd`), and roles (`novus_panel`, `novus_id`, `novus`)
- Linux system users `novus` and `novus_id`
- System packages installed via APT (`nginx`, `postgresql`, `fail2ban`, `ufw`, `certbot`, etc.)

## Complete Manual Cleanup / Uninstall Procedure

> **Warning:** This procedure permanently deletes NOVUS-OS databases, keys, and local panel data. Back up `/etc/novus/` and PostgreSQL databases first if you need to recover anything.

```bash
# 1. Stop and disable services
systemctl disable --now novus-panel novus-id novus-agent 2>/dev/null || true

# 2. Remove systemd units and drop-ins
rm -f /etc/systemd/system/novus-panel.service \
      /etc/systemd/system/novus-id.service \
      /etc/systemd/system/novus-agent.service
rm -rf /etc/systemd/system/novus-agent.service.d
systemctl daemon-reload

# 3. Remove binaries and deployment bundle
rm -f /usr/local/bin/novus-panel /usr/local/bin/novus-id /usr/local/bin/novus-agent
rm -rf /opt/novus-deploy

# 4. Remove Nginx site configuration and reload
rm -f /etc/nginx/sites-enabled/novus-installer.conf /etc/nginx/sites-available/novus-installer.conf
nginx -t && systemctl reload nginx || true

# 5. Remove NOVUS configuration, secrets, and TLS material
rm -rf /etc/novus /var/lib/novus-panel

# 6. Drop databases and roles (LOCAL PostgreSQL ONLY — verify names first!)
sudo -u postgres psql <<'SQL'
DROP DATABASE IF EXISTS novus_os;
DROP DATABASE IF EXISTS novus_id;
DROP DATABASE IF EXISTS novus_sd;
DROP ROLE IF EXISTS novus_panel;
DROP ROLE IF EXISTS novus_id;
DROP ROLE IF EXISTS novus;
SQL

# 7. Optional: remove system users (only if no files remain owned by them)
userdel novus 2>/dev/null || true
userdel novus_id 2>/dev/null || true

# 8. Clean temporary download files
rm -f /tmp/novus-agent /tmp/novus-panel-go.tar.gz /tmp/novus_pg_setup.sql
rm -rf /tmp/novus_panel_extract
```

Only remove `/var/lib/novus/volumes/` and `/www/sites/` if you intend to delete all managed containers, game servers, websites, and persistent volumes.

## Reinstalling Over a Partial Failure

If a previous run failed partway through:

1. Inspect `/etc/novus/installer-audit.log` and fix the root cause (e.g., DNS record, external DB firewall, step 16 selection).
2. Run the manual cleanup steps above if you want fresh keys/CA/databases; otherwise reuse existing keys carefully (note: `/etc/novus/tls/ca.crt`, `node.kek`, and `active.pem` are skipped if already present).
3. Launch `novus-installer --dev --listen 127.0.0.1:8080` if Nginx is already bound on ports `80`/`443`.
