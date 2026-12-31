---
id: installer-security
title: Installer Security Model & Hardening
description: Transparent security posture of novus-installer, covering bootstrap transport, tokens, cookies, download verification gaps, secret storage, and post-install backup checklist.
sidebar_position: 8
cluster: novus-os
category: installer-security
order: 80
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Installer Security Model & Hardening

Because `novus-installer` runs as `root` and provisions cryptographic keys, database credentials, and initial admin access, operators must treat the installation window as high-sensitivity.

## Security Properties & Known Gaps

| Area | Current Implementation (`v0.2.4-dev`) | Operator Mitigation |
| --- | --- | --- |
| **Bootstrap UI transport** | Plain HTTP (`--listen :8080` default); no built-in TLS or HTTPS redirect | Always bind to localhost (`--listen 127.0.0.1:8080`) and connect via SSH port forwarding (`ssh -L 8080:127.0.0.1:8080 ...`). Do not expose `:8080` directly to the internet. |
| **Access token** | 16-byte (`crypto/rand`, 128-bit) hex token, reusable for the lifetime of the installer process | Stop the installer immediately with `Ctrl+C` if abandoned; never share the tokenized URL in tickets or chat logs. |
| **Session cookie** | `novus_installer_token` (`HttpOnly`, `SameSite=Strict`, `MaxAge=3600`, no `Secure` flag) | Acceptable over `127.0.0.1` SSH tunnel; avoid plain HTTP over untrusted networks. |
| **WebSocket origin check** | Accepts empty `Origin` or same `Host` | Rely on SSH tunnel + cookie auth. |
| **Unauthenticated assets** | `GET /favicon.ico` and `GET /logo.png` bypass auth | Non-sensitive static images only. |
| **Artifact integrity** | Installer checks HTTP success, minimum size, and `tar -tzf` readability for downloaded `novus-panel` / `novus-agent` artifacts — **no SHA-256 or signature verification yet** | Always verify `novus-installer` itself against `checksums.txt`. For high-assurance environments, host verified mirrors and override `NOVUS_INSTALLER_PANEL_RELEASE_URL` / `NOVUS_INSTALLER_AGENT_BINARY_URL`. |
| **PTY log streaming** | Raw binary PTY bytes are relayed to WebSocket clients without server-side secret masking | Treat browser sessions and terminal recordings as sensitive until setup finishes. |
| **Audit log** | `/etc/novus/installer-audit.log` (`0600`, JSON lines, no rotation) | Inspect and archive/remove if desired after verifying deployment. |
| **License enforcement** | Written as `NOVUS_LICENSE_ENFORCEMENT=off` in `novus-panel.env` | Enable explicitly in `novus-panel` configuration when enforcing license tokens. |
| **Self-removal** | `os.Remove(os.Executable())` on non-`--dev`, non-`--dry-run` success | Verify removal after completion; remove manually if `--dev` was used. |

## Host Secret Isolation

The installer places all runtime secrets outside web roots and container mounts:

| Path | Mode / Owner | Contents |
| --- | --- | --- |
| `/etc/novus/secrets/` | `0750 root:novus` | Secrets directory |
| `/etc/novus/secrets/novus-panel.env` | `0640 root:novus` | Panel DSNs, JWT secret, PTY ticket secret, agent shared secret, panel UUID |
| `/etc/novus/secrets/novus-id.env` | `0640 root:novus_id` | IdP DSN, issuer URL, signer path |
| `/etc/novus/secrets/master.sealed` | `0640 root:novus` | Hardware-bound AES-256-GCM sealed 32-byte master key |
| `/etc/novus/secrets/module_registry_public_keys.json` | `0640 root:novus` | Public key for verifying signed module releases (`sgc-novus-modules`) |
| `/etc/novus/panel-go/node.kek` | `0600 novus:novus` | Node credential KEK (32-byte base64) |
| `/etc/novus/id-go/active.pem` | `0600 novus_id:novus_id` | RSA-2048 OIDC signing key |
| `/etc/novus/tls/ca.key`, `agent.key`, `panel-client.key` | `0600` | Internal ECDSA P-256 mTLS private keys |
| `/etc/novus/agent.yaml` | `0600` | AES-256-GCM encrypted agent pairing state |
| `/etc/novus/novus-agent.env` | `0600` | `NOVUS_AGENT_STATE_ENCRYPTION_KEY`, shared secret, resource profile |
| `/root/.secrets/certbot/cloudflare.ini` | `0600` | Cloudflare DNS API token (only if Cloudflare SSL mode was chosen) |
| `/etc/novus/ssl/<domain>.{crt,key}` | `0600` | Custom TLS certificate and key (only if Custom SSL mode was chosen) |

Never mount `/etc/novus` into tenant Docker containers.

## Secret Backup Checklist

Immediately after a successful install, copy the following off-host into encrypted backup storage (separate from database backups):

- `novus-credentials.txt` (initial `NID-0000000` login details)
- `/etc/novus/secrets/master.sealed` (and the raw master key if you use manual mode)
- `/etc/novus/panel-go/node.kek`
- `/etc/novus/id-go/active.pem`
- `/etc/novus/tls/ca.crt` and `/etc/novus/tls/ca.key`
- `/etc/novus/agent.yaml` and `NOVUS_AGENT_STATE_ENCRYPTION_KEY` from `/etc/novus/novus-agent.env`
- `/etc/novus/manifest.json`

## Post-Install Hardening

1. Confirm `novus-installer` removed itself and no process listens on `:8080`.
2. Verify `ufw status` allows only `22/tcp`, `80/tcp`, `443/tcp`, and `9443/tcp` (restrict `9443/tcp` to trusted Panel IPs if you do not run remote nodes).
3. Enroll a WebAuthn Passkey and TOTP 2FA on `NID-0000000`, save recovery codes offline, and consider creating a dedicated `system_admin` account.
4. Confirm `https://id.<domain>/health` returns `404` externally through Nginx.
5. Note that the initial `novus-agent` unit listens on `127.0.0.1:9443`, `127.0.0.1:8080`, and SFTP `:2022` — review firewall rules for `:2022` if unused.
