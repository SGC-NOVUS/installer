---
id: installer-troubleshooting
title: Installer Troubleshooting
description: Symptom-based diagnostic guide for preflight failures, PostgreSQL/PGDG issues, Certbot SAN errors, health retries, local agent pairing, step 16 errors, and log inspection.
sidebar_position: 11
cluster: novus-os
category: installer-operations
order: 110
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Installer Troubleshooting

Use this guide to diagnose real failure modes observed in `novus-installer` (`v0.2.4-dev`).

## Diagnostic Logs & Commands

```bash
# Installer structured audit log (JSON lines)
sudo tail -n 100 /etc/novus/installer-audit.log

# Service health and journal logs
sudo systemctl status novus-id novus-panel novus-agent --no-pager
sudo journalctl -u novus-id -u novus-panel -u novus-agent -n 120 --no-pager

# Verify Nginx syntax and vhosts
sudo nginx -t && ls -la /etc/nginx/sites-enabled/

# Test local Panel health endpoint directly
curl -i -H "Host: panel.domain.com" http://127.0.0.1:18087/api/health
```

## Common Failures & Fixes

### 1. Preflight fails immediately at startup

- **Cause:** Not running as `root`, unsupported OS/version, `< 2 GiB` RAM, `< 10 GiB` free disk, or TCP port `80`/`443` already bound. Note that the fallback banner text always mentions ports `80`/`443` even when another check failed — read the `Error:` line above it.
- **Check:**
  ```bash
  id -u
  cat /etc/os-release
  free -h && df -h /
  sudo ss -tlnp | grep -E ':80\b|:443\b'
  ```
- **Resolution:** Free the conflicting process (or use `--dev` only on lab/reinstall hosts). Root UID `0` cannot be bypassed with `--dev`.

### 2. Step 16 fails with `legacy_php_bootstrap_removed`

- **Cause:** You selected **Restore** mode, entered **Security Entrance** / **Integration** values on Step 7, or chose **Cloudflare KMS** (`tier2_cloudflare_zero_disk_kms`). All three invoke a removed PHP helper in `v0.2.4-dev`.
- **Resolution:** Re-run the wizard using **Fresh Install**, **Auto-generated (`tier1_hybrid_auto_unseal`)**, empty Security Entrance, and blank optional integrations. Configure integrations and SSO inside `novus-panel` after login.

### 3. Certbot / TLS failure on Step 8

- **Cause:** Missing DNS `A` record for `panel.domain.com` **or** `id.panel.domain.com`, firewall blocking port `80`, or Cloudflare token lacking `Zone:DNS:Edit`.
- **Note:** On `v0.2.4-dev+`, Certbot requests both `<domain>` and `id.<domain>` in one certificate. Earlier builds omitted `id.<domain>`, causing TLS hostname mismatch errors on the IdP vhost.
- **Verify:**
  ```bash
  dig +short panel.domain.com
  dig +short id.panel.domain.com
  sudo certbot certificates
  ```

### 4. PostgreSQL / PGDG installation or migration failure

- **Local mode:** Check whether an existing cluster is running (`pg_lsclusters`). The installer detects existing clusters to avoid pulling a conflicting major version (e.g., PostgreSQL 19). Check `/tmp/novus_pg_setup.sql` output in the installer PTY.
- **External mode:** Verify the role can connect from this host via `psql "<dsn>" -c "SELECT version();"`, that `novus_os`, `novus_id`, and `novus_sd` exist, and that SSL mode matches server settings (`CREATE DATABASE ... \gexec` uses `|| true`, so DB creation failures appear later during Step 10 migrations).

### 5. Step 13 `/api/health` loop fails or Panel fails after Step 15 restart

- **Cause:** Step 13 polls `http://127.0.0.1:18087/api/health` 20 times (ignoring non-502/503/504 status codes). Failures typically mean `novus-panel` crashed on startup (bad `master.sealed`, missing `node.kek`, wrong DSN, or failed migration). Note that Step 15 restarts `novus-panel` without a second health loop.
- **Check:** `sudo journalctl -u novus-panel -n 100 --no-pager` and verify `sudo -u novus /usr/local/bin/novus-panel --check-production-config 127.0.0.1:18087`.

### 6. Local `novus-agent` is offline or secrets are unsealed

- **Cause:** Step 14 wraps `seal-node-grpc-secrets --apply && seed-ref-options` with `|| true`, masking errors.
- **Check & recover:**
  ```bash
  sudo systemctl status novus-agent --no-pager
  sudo journalctl -u novus-agent -n 80 --no-pager
  sudo -u novus /usr/local/bin/novus-panel seal-node-grpc-secrets --apply
  sudo -u novus /usr/local/bin/novus-panel seed-ref-options
  ```

### 7. Wizard page stays blank in an air-gapped browser

- **Cause:** `web/dist/index.html` loads Vue 3, `vue-i18n`, `xterm`, and Google Fonts from public CDNs.
- **Resolution:** Access the tunneled URL (`http://127.0.0.1:8080/?token=...`) from a workstation browser that has internet access to `cdn.jsdelivr.net`.

### 8. Lost `novus-credentials.txt` or forgot initial password

- **Check:** Confirm the initial admin ID is **`NID-0000000`**.
- **Recover password via `novus-id` CLI:**
  ```bash
  sudo -u novus_id env $(grep -v '^#' /etc/novus/secrets/novus-id.env | xargs) \
    /usr/local/bin/novus-id recover-panel-password NID-0000000
  ```

### 9. `POST /api/setup` returns `422` on password or `400` on unknown field

- Ensure password meets all 5 UI criteria (length `>= 12`, uppercase, lowercase, digit, special character).
- Use `GitHubPAT` (not only `github_pat`) if calling `POST /api/setup` directly because `Validate()` checks `GitHubPAT` before alias merging.
