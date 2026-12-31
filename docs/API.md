---
id: installer-api
title: Installer HTTP & WebSocket API
description: Exact contract for the temporary web server endpoints exposed by novus-installer, including cookie authentication, SetupRequest fields, WebSocket frames, and integration provider keys.
sidebar_position: 6
cluster: novus-os
category: installer-reference
order: 60
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Installer HTTP & WebSocket API

The embedded server in `internal/web/` exposes a minimal, temporary setup protocol. It is **not** a persistent Panel API and does not configure CORS headers.

## Authentication Model

| Route | Auth Required | Behavior |
| --- | --- | --- |
| `GET /favicon.ico` | None | Serves embedded PNG icon (`Cache-Control: public, max-age=3600`) |
| `GET /logo.png` | None | Serves embedded PNG logo (`Cache-Control: public, max-age=3600`) |
| `GET /` (and `/index.html`) | `?token=<token>` query param **or** `novus_installer_token` cookie | Validates the 32-hex process token; sets cookie `novus_installer_token=<token>; HttpOnly; SameSite=Strict; Max-Age=3600` (no `Secure` attribute). Injects negotiated locale (`?lang` > `novus_installer_lang` cookie > RFC 7231 `Accept-Language`) into `<html lang="...">`. |
| `GET /api/locales/{lang}` | Cookie only | Serves embedded locale JSON (`en` or `ru`, normalizing tags like `en-US` → `en`). Sets `Content-Language`. |
| `GET /api/stream` | Cookie only | Upgrades to WebSocket (`CheckOrigin`: allows empty `Origin` or same `Host`). Sends ping every `25s`, read deadline `60s`, outbound queue `256` frames, replays the last status message on connect. |
| `POST /api/setup` | Cookie only | Decodes JSON with `DisallowUnknownFields()`, validates input, starts the asynchronous installation runner. |

Invalid or missing tokens return `401 Unauthorized`.

## `POST /api/setup`

### Responses

| HTTP Status | Payload | Condition |
| --- | --- | --- |
| `200 OK` | `{"status":"installing"}` | Runner started — **also returned if a run is already active (`ErrAlreadyRunning`)** |
| `400 Bad Request` | `{"status":"invalid_request","error":"..."}` | Malformed JSON or unknown field (`DisallowUnknownFields()`) |
| `422 Unprocessable Entity` | `{"status":"validation_failed","error":"..."}` | Request failed `SetupRequest.Validate()` |
| `500 Internal Server Error` | `{"status":"error","error":"..."}` | Unexpected runner startup failure |

### Key `SetupRequest` Fields

| Group | Fields | Notes / Defaults |
| --- | --- | --- |
| **Mode** | `InstallMode` | `"fresh"` (supported) or `"restore"` (hits removed step 16) |
| **Domain & TLS** | `Domain`, `SSLMode`, `AdminEmail`, `CloudflareAPIToken`, `CustomCertificate`, `CustomPrivateKey` | `SSLMode`: `letsencrypt`, `cloudflare`, `custom`, `none`. IP hosts downgrade to `none` unless `custom`. |
| **Admin** | `AdminUsername`, `AdminEmail`, `AdminPassword` | Password validated backend-side (`>= 12` chars, 3/4 classes; UI enforces 5/5). Bootstrapped as `NID-0000000` with role `global_admin`. |
| **Database** | `DBMode`, `DBHost`, `DBPort`, `DBUser`, `DBPassword`, `DBSSLMode`, `DBPanelPassword`, `DBNameOS`, `DBNameID`, `DBNameSD` | `DBMode`: `local` (default) or `external`. Default port `5432`; default DB names `novus_os`, `novus_id`, `novus_sd`. |
| **Master Key** | `MasterKeyMode`, `MasterKey`, `MasterKeyBackend` | Backends: `tier1_hybrid_auto_unseal` (default, working), `tier2_cloudflare_zero_disk_kms` (fails at step 16), `tier3_tpm2_hardware_sealing` (no TPM logic). |
| **Release auth** | `GitHubPAT` (or alias `github_pat`) | Sent as `Authorization: token ...` only if the panel release URL contains `api.github.com`. Note: `Validate()` checks `GitHubPAT` before `resolveGitHubPAT()` merges `github_pat`. |
| **Integrations** | `Integrations` (map) & Security Entrance fields | **Avoid on `v0.2.4-dev`:** non-empty values trigger step 16 (`legacy_php_bootstrap_removed`). |

### Integration Provider Keys (UI Catalog)

The wizard defines **11** provider slots (currently post-install only due to step 16):

`cloudflare`, `steam`, `telegram`, `discord_notifications`, `discord`, `google`, `github`, `github_cli`, `gemini`, `smtp`, `novus_agent`.

## `GET /api/stream` (WebSocket Protocol)

Two frame types are emitted over `/api/stream`:

1. **Text frames (JSON status messages):**

```json
{"type":"step","text":"[4/18] Stack packages & system users"}
{"type":"error","text":"step_failed: ..."}
{"type":"finish","text":"Installation complete","url":"https://panel.domain.com"}
```

2. **Binary frames:** raw PTY stdout/stderr bytes from `bash -lc`. There is **no server-side secret masking** on binary frames.

Keep connections alive by responding to standard WebSocket ping frames (`25s` interval).
