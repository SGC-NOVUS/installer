---
id: installer-architecture
title: Installer Architecture
description: Internal design of novus-installer, covering startup lifecycle, pipeline orchestration, hybrid master.sealed encryption, ECDSA mTLS CA generation, and UUIDv7 agent pre-pairing.
sidebar_position: 3
cluster: novus-os
category: installer-architecture
order: 30
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Installer Architecture

`novus-installer` is a single static Go binary (`./cmd/installer`) with an embedded web frontend (`web/embed.go` → `web/dist/`). It coordinates host preparation, release deployment, database migration, secret sealing, internal PKI generation, local agent pre-pairing, and service activation, then terminates and removes itself.

## High-Level Lifecycle

```mermaid
sequenceDiagram
  actor Admin
  participant Bin as novus-installer
  participant Web as Embedded HTTP/WS Server
  participant Host as Target Linux Host
  participant PG as PostgreSQL 18
  participant Services as novus-id / novus-panel / novus-agent

  Admin->>Bin: sudo ./novus-installer --listen 127.0.0.1:8080
  Bin->>Host: preflight.Run() (1s deadline)
  Bin->>Bin: Generate 16-byte random token (32 hex)
  Bin->>Web: ListenAndServe (plain HTTP, cookie auth)
  Admin->>Web: GET /?token=... (sets HttpOnly cookie)
  Admin->>Web: GET /api/stream (WebSocket PTY + status)
  Admin->>Web: POST /api/setup (SetupRequest JSON)
  Web->>Host: Execute 17 mandatory (+ up to 3 conditional) PTY steps
  Host->>PG: Create roles/DBs + run migrate-postgres.sh
  Host->>Host: Seal master.sealed + generate ECDSA P-256 mTLS CA/certs
  Host->>Services: Start novus-id & novus-panel + retry /api/health (20x)
  Host->>Services: Pre-pair agent.yaml + start novus-agent + seal panel_nodes
  Host->>PG: Insert NID-0000000 (global_admin) + restart novus-panel
  Host->>Host: Write /etc/novus/manifest.json + strip /tmp artifacts
  Web-->>Admin: WS {"type":"finish","url":"https://panel.domain.com"}
  Bin->>Bin: os.Remove(os.Executable()) (prod only)
  Bin->>Web: Graceful shutdown after 3s delay
```

## Source Package Layout

| Package | Files | Responsibility |
| --- | --- | --- |
| `cmd/installer` | `main.go` | Flag parsing (`--dev`, `--dry-run`, `--listen`, `--version`), 1s preflight gate, token generation, public IP hint (`api.ipify.org`, `ifconfig.me`), HTTP server lifecycle, signal handling |
| `internal/version` | `version.go` | Build metadata (`Version`, `GitCommit`, `BuildDate`) injected via `-ldflags -X` |
| `internal/preflight` | `preflight.go` | Root UID check, `/etc/os-release`, `/proc/meminfo`, `statfs("/")`, tool warnings (`ssh`, `sudo`, `jq`, `openssl`), TCP bind probes (`80`, `443`) |
| `internal/web` | `server.go`, `api.go`, `locales.go`, `stream.go` | Static SPA embedding, token-to-cookie authentication, RFC 7231 `Accept-Language` injection, strict JSON `POST /api/setup`, WebSocket broadcaster with last-frame replay, embedded `en`/`ru` locale catalogs |
| `internal/orchestrator` | `runner.go`, `steps_system.go`, `bootstrap_go.go`, `master_key_seal.go`, `audit.go`, `validators.go` | Step pipeline definition, PTY execution (`bash -lc`, 15m per-step timeout), PostgreSQL admin bootstrap, `NOVUS_HYBRID_AUTO_UNSEAL_V1` sealing, ECDSA P-256 PKI generation, JSON-lines audit logger, rollback handlers |
| `web` | `embed.go`, `dist/` | `go:embed dist/*` static UI (`index.html`, `app.js`, `installer.css`, logo assets) |

## Startup & Token Gate

1. `main.go` parses CLI flags and exits immediately if `--version` is set.
2. `preflight.Run()` runs with `preflightDeadline = 1s`. Failure prints a fallback diagnostic banner (note: the message text mentions ports `80`/`443` even for other failure causes) and exits via `log.Fatalf`.
3. A 16-byte cryptographically random token (`crypto/rand`, encoded as 32 hex characters) is generated per process start.
4. `detectHostHint()` performs 2-second outbound HTTPS GET requests to `https://api.ipify.org` and `https://ifconfig.me/ip` to print a reachable public IP on cloud VMs when `--listen` starts with `:`. If outbound HTTPS is unavailable, it falls back to the first non-loopback IPv4 interface, then `127.0.0.1`.
5. `internal/web` binds plain HTTP (`ReadHeaderTimeout: 5s`, `IdleTimeout: 30s`). Visiting `/` with `?token=<token>` sets the `novus_installer_token` cookie (`HttpOnly`, `SameSite=Strict`, `MaxAge=3600`, no `Secure` flag). The token remains reusable for the lifetime of the installer process.

## Master Key Sealing (`master_key_seal.go`)

The installer seals the 32-byte control-plane master key (randomly generated or supplied by the operator) into `/etc/novus/secrets/master.sealed` (`0640 root:novus`) using the **`NOVUS_HYBRID_AUTO_UNSEAL_V1`** format:

- **Algorithm:** AES-256-GCM.
- **Hardware fingerprint:** `SHA-256(machine_id + primary_mac)`.
- **Wrapping key:** `SHA-256(fingerprint)`.
- **AAD:** `NOVUS_HYBRID_AUTO_UNSEAL_V1|<sha256_hex(fingerprint)>`.
- **Systemd delivery:** Loaded into `novus-panel.service` via `LoadCredential=master.sealed:/etc/novus/secrets/master.sealed`.
- An empty placeholder `/etc/novus/secrets/master.sealed.next` (`0600`) is also created for subsequent rotation flows.

Because the sealing key derives from `/etc/machine-id` and the primary MAC address, cloning the disk or changing the primary NIC breaks automatic unsealing until re-sealed on the target host.

## Internal mTLS PKI Generation

If `/etc/novus/tls/ca.crt` does not already exist, the installer generates a pure-Go **ECDSA P-256** internal CA and leaf certificates under `/etc/novus/tls/`:

| Artifact | Lifetime | Subject / SAN | Purpose |
| --- | --- | --- | --- |
| `ca.crt` / `ca.key` (`0600`) | 10 years | CN `novus-internal-ca` | Root CA authenticating local Panel ↔ Agent gRPC |
| `agent.crt` / `agent.key` | 3 years | CN `localhost`, SAN `DNS:localhost, IP:127.0.0.1` | `novus-agent` gRPC server identity |
| `panel-client.crt` / `panel-client.key` | 3 years | CN `novus-panel` (`ExtKeyUsageClientAuth`) | `novus-panel` gRPC client certificate |

Additional host keys created if absent:

- `/etc/novus/panel-go/node.kek` (`0600 novus:novus`) — 32-byte base64 key-encryption key for node credentials.
- `/etc/novus/id-go/active.pem` (`0600 novus_id:novus_id`) — RSA-2048 PKCS#8 signing key for `novus-id` OIDC tokens (RS256).

## Local Agent Pre-Pairing (`panel_nodes` Sealing)

Rather than requiring a manual pairing step after first boot, Step 14:

1. Generates an RFC 9562 **UUIDv7** `agentUUID` and a 32-byte `stateKey`.
2. Writes an AES-256-GCM encrypted `/etc/novus/agent.yaml` (`0600`) matching `agent-core`'s `agentstate.Store` YAML envelope so `novus-agent` starts already paired with `NOVUS_PANEL_UUID`.
3. Writes `/etc/novus/novus-agent.env` (`0600`) with `NOVUS_AGENT_GRPC_LISTEN=127.0.0.1:9443`, TLS paths, `NOVUS_AGENT_RESOURCE_PROFILE="standard"`, and `NOVUS_AGENT_VFS_POLICY_MODE="scoped_runtime"`.
4. Upserts `NOVUS_LOCAL_AGENT_ID=<agentUUID>` into `/etc/novus/secrets/novus-panel.env`.
5. Installs `novus-agent.service` and `novus-agent.service.d/20-resource-profile.conf`, then enables and starts `novus-agent`.
6. Inserts the local row (`127.0.0.1:9443`, `connection_type='direct'`, `meta.is_local=true`, `meta.grpc_tls_server_name='localhost'`) into `panel_nodes`.
7. Runs `novus-panel seal-node-grpc-secrets --apply` and `novus-panel seed-ref-options` (currently wrapped with `|| true`, so check `journalctl` if node secrets appear unsealed).

## Initial Administrator Bootstrap (`bootstrap_go.go`)

Step 15 hashes the operator's password with **bcrypt** (`DefaultCost`, max 72 bytes), applies Gmail dot/`+`/`googlemail` email canonicalization, and inserts directly into PostgreSQL `novus_id`:

- `public_id = nid_id = 'NID-0000000'`
- `language_pref = 'ru'`, `security_level = 'standard'`, `status = 'active'`
- Role assignment: **`global_admin`** (not `system_admin`, avoiding the WebAuthn Passkey login gate)
- Updates `nomenclature_counters` (`shared`, `identity.nid`) to `initial_nid_issued = true` and `current_value = GREATEST(current_value, 1)`
- Restarts `novus-panel` (without a second `/api/health` loop afterward)

## Audit Logging & Self-Removal

- **Audit log:** Opens `/etc/novus/installer-audit.log` (`0600`, JSON lines, no log rotation). Falls back to `os.Stderr` if the file cannot be opened.
- **Self-removal (`maybeSelfDestruct()`):** Executes `os.Remove(os.Executable())` after emitting the `finish` WebSocket frame **only** when `!devMode && !dryRun` and all steps succeeded.
- **Shutdown:** `OnComplete` sleeps `3s` after completion and cancels the root context, triggering graceful HTTP shutdown with a `5s` timeout. On installation failure, the server remains running until `SIGINT` or `SIGTERM` so the operator can inspect the terminal output.
