---
id: installer-frontend
title: Embedded Web UI
description: Architecture of the embedded Vue 3 wizard in web/dist, runtime CDN dependencies, locale handling, password policy differences, and UI caveats.
sidebar_position: 7
cluster: novus-os
category: installer-reference
order: 70
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Embedded Web UI

`novus-installer` embeds its frontend directly into the Go binary via `web/embed.go` (`//go:embed dist/*`). There is **no `package.json`, no Vite build step, and no `web/src/` directory** in this repository.

## File Layout

| Path | Purpose |
| --- | --- |
| `web/embed.go` | Embeds `web/dist/` into the Go binary |
| `web/dist/index.html` | Main HTML shell and Vue template (lines 4123–4969 are a disabled `type="text/plain" data-disabled="legacy-installer-script"` block; line 4970 loads `/app.js`) |
| `web/dist/app.js` | Active Vue 3 application logic (`wizardKeys`, validation, WebSocket client, `downloadCredentials()`) |
| `web/dist/installer.css` | Compiled stylesheet (generated with `tailwind.config.cjs` / `tailwind.input.css`) |
| `web/dist/assets/novus-logo-320.{png,webp}` | Installer brand assets |
| `internal/web/locales/{en,ru}.json` | **Authoritative** embedded locale files (365 leaf keys each) served via `GET /api/locales/{lang}` |
| `web/dist/api/locales/{en,ru}` | Stale static snapshot (348 keys each; not authoritative) |

> **Repo hygiene note:** `web/dist/` is listed in `.gitignore` yet currently tracked in git so Go builds work without an external frontend build pipeline.

## Runtime CDN Dependencies

The browser loads these libraries from public CDNs at runtime:

- `https://cdn.jsdelivr.net` — `vue@3`, `vue-i18n@9`, `@xterm/xterm@5.5.0`, `@xterm/addon-fit@0.10.0`
- `https://fonts.googleapis.com` / `https://fonts.gstatic.com` — UI typography

If the operator's browser has no outbound internet access (air-gapped environment), the wizard UI will fail to initialize.

## Wizard Modes & Steps

- `wizardKeys`: `['welcome', 'mode', 'domain', 'admin', 'database', 'security', 'integrations']` (7 steps)
- `installing`: full-screen `xterm` PTY terminal + floating green banner with **`Download TXT`** (`downloadCredentials()` → `novus-credentials.txt`)
- `success`: completion card showing panel URL, **Open Panel** link, **`Download TXT`** button (`v0.2.4-dev+` fix so credentials remain downloadable after transition from `installing`), and Restart button

## Localization Negotiation

When serving `/` or `/index.html`, `internal/web/server.go` resolves the initial locale in priority order:

1. Query parameter `?lang=en|ru`
2. Cookie `novus_installer_lang`
3. RFC 7231 `Accept-Language` header

The server writes `lang="..."` and `translate="no"` (`notranslate` class) on `<html>`, plus `Content-Language` and `Vary: Accept-Language`. In the browser, the active locale is stored in `localStorage['novus_installer_locale']` and mirrored to `novus_installer_lang`.

## Known UI Discrepancies

- **Password rules:** `app.js` enforces all 5 checks (length `>= 12`, uppercase, lowercase, digit, special character), while backend `validators.go` accepts length `>= 12` with 3 of 4 character classes.
- **Legacy fallback strings:** `inlineFallbackMessages` inside `app.js` and the disabled script inside `index.html` still contain a few legacy references to MariaDB (runtime locales served from `internal/web/locales/` are accurate).
- **Client-side secret redaction:** regex masking in `app.js` runs only on malformed non-JSON *text* frames, never on binary PTY `ArrayBuffer` frames.
- **Selectable unimplemented options:** the UI still renders selectors for Restore, Security Entrance, 11 Integrations, Cloudflare KMS, and TPM2 even though step 16 fails with `legacy_php_bootstrap_removed` and TPM2 is a no-op.
