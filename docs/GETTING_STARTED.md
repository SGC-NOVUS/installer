---
id: installer-getting-started
title: Getting Started with NOVUS Installer
description: Step-by-step guide to installing NOVUS-OS on a clean Linux host, from prerequisites and SSH tunneling through the 7-step web wizard and first login.
sidebar_position: 2
cluster: novus-os
category: installer-getting-started
order: 20
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Getting Started with NOVUS Installer

This guide walks you from a clean Linux VPS or dedicated server to a running **NOVUS-OS** instance (`novus-panel`, `novus-id`, `novus-agent`, PostgreSQL 18, Nginx, and internal mTLS certificates).

> **Important:** All hostnames below (`panel.domain.com`, `id.domain.com`, `db.domain.com`, `admin@domain.com`) are examples. Substitute your own DNS names and email address.

## 1. Before You Begin

Confirm every prerequisite before launching `novus-installer`:

1. **Operating System:** Ubuntu `22.04`, `24.04`, `26.04`, `26.10` or Debian `12`, `13` (`amd64` or `arm64`).
2. **Hardware:** At least **2 GiB RAM** and **10 GiB free disk space** on `/` (more is recommended if you plan to host containers, websites, or backups on the same node).
3. **Privileges:** Root access (`sudo` or UID `0`). Root is required even in `--dev` and `--dry-run` modes.
4. **Network & Ports:**
   - Inbound TCP `22` (SSH), `80` (HTTP/ACME challenge), `443` (HTTPS).
   - Ports `80` and `443` must be free before preflight runs.
   - Outbound HTTPS access to APT repositories, PGDG (`apt.postgresql.org`), GitHub Releases (`github.com`), Let's Encrypt (if selected), and public CDNs from your **browser** (Vue, `vue-i18n`, `xterm`, Google Fonts).
5. **DNS Records (for domain + TLS installations):**
   - Create an `A` (and optionally `AAAA`) record for **`panel.domain.com`** pointing to the server's public IP.
   - Create an `A` (and optionally `AAAA`) record for **`id.domain.com`** pointing to the same server IP (used by the standalone `novus-id` OIDC issuer).
   - Wait for DNS propagation before requesting Let's Encrypt HTTP certificates.
6. **External PostgreSQL (optional):** If you choose External Database mode on Step 5, ensure the PostgreSQL 18 server is reachable from this host, accepts TLS/credentials, and grants the configured role permission to create/migrate the three databases (`novus_os`, `novus_id`, `novus_sd`).

## 2. Download and Verify the Installer Binary

Download the architecture-matching release binary and `checksums.txt` from the official release page, then verify the SHA-256 checksum:

```bash
# For amd64 (replace with arm64 on ARM servers)
VERSION="v0.2.4-dev"
curl -fL "https://github.com/SGC-NOVUS/installer/releases/download/${VERSION}/novus-installer-linux-amd64" -o novus-installer
curl -fL "https://github.com/SGC-NOVUS/installer/releases/download/${VERSION}/checksums.txt" -o checksums.txt

grep "novus-installer-linux-amd64" checksums.txt \
  | sed 's/novus-installer-linux-amd64/novus-installer/' \
  | sha256sum -c -

chmod +x novus-installer
./novus-installer --version
```

## 3. Launch Safely Using an SSH Tunnel

The installer's embedded HTTP server does **not** terminate TLS and issues a reusable 128-bit URL token for the lifetime of the process. Binding to `127.0.0.1:8080` and tunneling over SSH keeps the session encrypted and prevents exposing the setup UI to the public internet:

```bash
# Terminal 1 (on target server)
sudo ./novus-installer --listen 127.0.0.1:8080
```

```bash
# Terminal 2 (on your local workstation)
ssh -N -L 8080:127.0.0.1:8080 root@panel.domain.com
```

Preflight runs with a **1-second timeout**. When preflight succeeds, the installer prints a URL similar to:

```text
http://127.0.0.1:8080/?token=<32-hex-chars>
```

Open that exact URL in your browser. The server sets an `HttpOnly`, `SameSite=Strict` cookie (`novus_installer_token`) that authenticates subsequent API and WebSocket requests.

> **Tip — Testing safely without changes:** Run `sudo ./novus-installer --dry-run --listen 127.0.0.1:8080` to preview the wizard and simulate steps without modifying the server. Use `--dev` only on lab/reinstall hosts where OS, RAM, disk, or port checks should downgrade to warnings.

## 4. Complete the 7-Step Web Wizard

The wizard uses seven sequential steps: `welcome`, `mode`, `domain`, `admin`, `database`, `security`, and `integrations`.

### Step 1 — Welcome (`welcome`)

- Choose the UI language (`EN` or `RU`; the UI stores your choice in `localStorage` and the `novus_installer_lang` cookie).
- Toggle Light or Dark theme if desired.
- Review the preflight summary and click **Next**.

### Step 2 — Installation Mode (`mode`)

- Select **Fresh Install** (recommended and fully supported on the Go stack).
- > **Status note:** Selecting **Restore** adds conditional step 16, which currently fails in Go mode with `legacy_php_bootstrap_removed`. Do not use Restore mode on `v0.2.4-dev`; perform restores through `novus-panel` or PostgreSQL backups after a fresh install.

### Step 3 — Domain & TLS (`domain`)

| Field | Guidance |
| --- | --- |
| **Panel Domain** | Enter `panel.domain.com` (without `https://`). The installer automatically creates a second Nginx vhost for `id.panel.domain.com` (or `id.<domain>` — so for `panel.example.com`, the IdP vhost becomes `id.panel.example.com`; for `domain.com`, it becomes `id.domain.com`). Ensure DNS exists for **both** hostnames. |
| **SSL Mode** | `letsencrypt` (HTTP-01 via `certbot --nginx`), `cloudflare` (DNS-01 via `certbot certonly --dns-cloudflare`), `custom` (paste fullchain PEM certificate and private key), or `none` (HTTP only). |
| **Contact Email** | Used by Certbot for Let's Encrypt registration and expiry alerts (e.g., `admin@domain.com`). |
| **Cloudflare API Token** | Required only when `cloudflare` is selected. Needs `Zone:DNS:Edit` permission for the target zone. Stored at `/root/.secrets/certbot/cloudflare.ini` (`0600`). |

> **IP address hosts:** If you enter a bare IP address (e.g., `203.0.113.10`), the installer silently downgrades SSL mode to `none` (HTTP) unless you explicitly select `custom`. Note that `novus-id.env` still writes `https://` URLs — a real domain with TLS is strongly recommended for production OIDC/Passkeys.

### Step 4 — Administrator Account (`admin`)

Configure the initial **NOVUS-ID** administrator account:

- **Email:** Normalized (trimmed, lowercased; Gmail dot/`+`/`googlemail` canonicalization applied on insert).
- **Username:** Stored in `novus_id.users`.
- **Password:** Must pass **all 5 checks in the UI** (minimum 12 characters, uppercase letter, lowercase letter, digit, and special character). *(Note: the backend validator accepts 12+ characters with 3 of 4 character classes, so following the stricter UI rule guarantees acceptance.)*
- **Resulting identity:** The installer always assigns canonical ID **`NID-0000000`** with role **`global_admin`** (not `system_admin`, because `system_admin` enforces a pre-enrolled WebAuthn Passkey before password login).

### Step 5 — Database (`database`)

Choose between two PostgreSQL 18 modes:

| Option | Behavior |
| --- | --- |
| **Local PostgreSQL (`local`)** | Installs PostgreSQL 18 from PGDG (or reuses an existing cluster detected via `pg_lsclusters`), creates `NOSUPERUSER NOCREATEDB NOCREATEROLE` roles `novus_panel`, `novus_id`, and `novus` using peer auth over `/var/run/postgresql`, and creates `novus_os`, `novus_id`, and `novus_sd`. |
| **External PostgreSQL (`external`)** | Prompts for host, port (default `5432`), admin/migration username, password, SSL mode (`require`, `verify-full`, etc.), database names (`novus_os`, `novus_id`, `novus_sd`), and panel runtime password. Runs migrations directly via DSN (`MIGRATE_AS_DATABASE_OWNER=0`). |

> **Important:** In external mode, database creation uses `|| true`, so verify databases already exist or inspect the terminal log if migration fails.

### Step 6 — Security (`security`)

Select how the 32-byte master key is initialized:

- **Auto-generated (`tier1_hybrid_auto_unseal`) — Recommended:** Generates a random 32-byte master key and seals it to `/etc/novus/secrets/master.sealed` (`0640 root:novus`) using `NOVUS_HYBRID_AUTO_UNSEAL_V1` (AES-256-GCM bound to `/etc/machine-id` + primary MAC address).
- **Manual master key:** Provide your own key material if required by your recovery procedure.
- > **Status note:** `tier2_cloudflare_zero_disk_kms` (Cloudflare KMS) fails at conditional step 16 with `legacy_php_bootstrap_removed`. `tier3_tpm2_hardware_sealing` (TPM2) does not perform TPM hardware sealing yet. **Security Entrance** fields also trigger step 16 and fail in Go mode — leave them empty during install and configure access policies inside `novus-panel` afterward.

### Step 7 — Optional Integrations (`integrations`)

The UI displays 11 provider templates (`cloudflare`, `steam`, `telegram`, `discord_notifications`, `discord`, `google`, `github`, `github_cli`, `gemini`, `smtp`, `novus_agent`).

> **Status note:** In `v0.2.4-dev`, supplying integration credentials in this wizard step triggers conditional step 16 (`applyPanelConfiguration`), which calls a removed PHP bootstrap helper and exits with `legacy_php_bootstrap_removed`. Leave optional integrations blank during initial installation and configure them in `novus-panel` → **Settings** after first login.

Click **Start Installation** to trigger `POST /api/setup`.

## 5. Monitor Installation & Download Credentials

During installation the wizard switches to the live `xterm` PTY stream (`GET /api/stream`) showing each step in real time (each step has a 15-minute timeout).

1. **Click `Download TXT`** in the green banner (or on the **Success** completion screen) to save **`novus-credentials.txt`** locally on your workstation.
2. Store that file in a password manager immediately — the installer does **not** retain credentials after exit, and on production success it deletes its own executable.
3. Wait for the completion screen confirming `finish` and showing your panel URL (`https://panel.domain.com`).
4. Within 3 seconds of emitting `finish`, the installer shuts down its HTTP server cleanly.

## 6. Post-Install Verification & First Login

On the server, confirm all three services are active:

```bash
systemctl status novus-id novus-panel novus-agent --no-pager
curl -sfS -H "Host: panel.domain.com" http://127.0.0.1:18087/api/health
```

Then verify login and complete initial hardening:

1. Open `https://panel.domain.com` in your browser.
2. Sign in with **`NID-0000000`** (or the admin email you configured) and your password.
3. Enroll a **WebAuthn Passkey** and **TOTP 2FA** under your profile / security settings, and save your recovery codes offline.
4. Once a Passkey is enrolled, promote or provision a dedicated `system_admin` account if required by your security policy.
5. Verify the local agent node appears online in **Infrastructure → Nodes** (`127.0.0.1:9443`).
6. Back up your host secrets off-server (see [Security — Secret Backup Checklist](SECURITY.md#secret-backup-checklist)).

If any step fails, inspect `/etc/novus/installer-audit.log` and follow [Troubleshooting](TROUBLESHOOTING.md) or [Rollback & Manual Cleanup](ROLLBACK.md).
