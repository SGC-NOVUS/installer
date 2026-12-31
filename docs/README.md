---
id: installer-docs-index
title: NOVUS Installer Documentation
description: Complete index of user, operator, reference, security, and developer documentation for novus-installer.
sidebar_position: 1
cluster: novus-os
category: installer-general
order: 10
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# NOVUS Installer Documentation

Welcome to the documentation for **`novus-installer` (`v0.2.4-dev`)**, the single-binary Go bootstrapper for deploying **NOVUS-OS** (`novus-panel`, `novus-id`, `novus-agent`, PostgreSQL 18, Nginx, internal mTLS CA, and `master.sealed`).

> **Scope note:** All examples in these guides use neutral placeholder domains (`panel.domain.com`, `id.domain.com`, `db.domain.com`, `admin@domain.com`). Replace them with your real DNS names and addresses.

## Start by Role

| Role | Recommended Reading Path |
| --- | --- |
| **First-time user / administrator** | [Getting Started](GETTING_STARTED.md) → [Security](SECURITY.md) → [Troubleshooting](TROUBLESHOOTING.md) |
| **Systems administrator / SRE** | [Architecture](ARCHITECTURE.md) → [Installation Steps](INSTALL_STEPS.md) → [Operations](OPERATIONS.md) → [Reference](REFERENCE.md) → [Rollback](ROLLBACK.md) |
| **Security reviewer** | [Security](SECURITY.md) → [Architecture](ARCHITECTURE.md) → [Reference](REFERENCE.md) |
| **Developer / contributor** | [Development](DEVELOPMENT.md) → [HTTP & WebSocket API](API.md) → [Embedded Web UI](FRONTEND.md) |

## Complete Documentation Index

### User & Setup Guides

- **[Getting Started](GETTING_STARTED.md)** — Prerequisites, DNS layout, binary verification, safe SSH-tunneled launch, complete walkthrough of all 7 wizard steps, credential export, and first login as `NID-0000000` (`global_admin`).
- **[Troubleshooting](TROUBLESHOOTING.md)** — Symptom-based playbooks covering preflight errors, APT/PGDG/PostgreSQL 19 conflicts, Certbot failures, `/api/health` retries, mTLS pairing, `legacy_php_bootstrap_removed`, audit logs, and `journalctl`.

### Architecture & Operations

- **[Architecture](ARCHITECTURE.md)** — Process lifecycle, 17 mandatory + 3 conditional pipeline steps, `NOVUS_HYBRID_AUTO_UNSEAL_V1` (`master.sealed`), pure-Go ECDSA P-256 mTLS CA, RFC 9562 UUIDv7 local agent pre-pairing, and self-removal.
- **[Installation Steps](INSTALL_STEPS.md)** — Detailed map of every step executed by `internal/orchestrator/runner.go`, including exact commands, files created, ownership/permissions, systemd units, and firewall rules.
- **[Operations](OPERATIONS.md)** — External PostgreSQL setup, custom TLS certificates, IP-only host downgrade behavior, air-gapped limitations, missing headless/uninstall/upgrade modes, and host migration risks for `master.sealed`.
- **[Rollback & Manual Cleanup](ROLLBACK.md)** — Exact behavior of `softCleanup`, no-op `hardCleanup`, files/databases left intact on failure, and step-by-step manual cleanup and reinstall instructions.

### Reference & Contracts

- **[Reference](REFERENCE.md)** — CLI flags, runtime environment variables (active and dead/unused), `NOVUS_AGENT_RESOURCE_PROFILE` systemd drop-in table, port/UFW matrix, filesystem map, system users, and systemd units.
- **[HTTP & WebSocket API](API.md)** — Routes registered in `internal/web/server.go`, authentication cookie rules, strict JSON `POST /api/setup` request schema, WebSocket `/api/stream` frame formats, and the 11 integration provider definitions.
- **[Embedded Web UI](FRONTEND.md)** — Structure of `web/dist/`, runtime CDN dependencies, locale negotiation (`en`/`ru`), password policy difference between UI and backend, and known UI caveats.
- **[Security](SECURITY.md)** — Transparent security baseline covering plain HTTP bootstrap transport, token/cookie attributes, download integrity status, PTY stream redaction gap, secret backup checklist, and post-install hardening.

### Contributor Documentation

- **[Development](DEVELOPMENT.md)** — Go module layout, dependencies, running the 91 unit tests, CI/CD workflows (`.github/workflows/ci.yml` and `release.yml`), and versioning rules.

## Documentation Language & Source of Truth

This directory is authored in **English** as the Single Source of Truth. Downstream translations (`ru`, `uk`) are generated and published through `projects-docs` (`POST /api/docs`). Historical pre-Go snapshots are archived under `docs/dev/archive/` and excluded from public export.
