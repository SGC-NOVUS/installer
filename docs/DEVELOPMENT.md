---
id: installer-development
title: Installer Development & Releases
description: Contributor guide covering Go module layout, dependencies, tests, CI/CD workflows, embedded UI assets, and release versioning for novus-installer.
sidebar_position: 12
cluster: novus-os
category: installer-development
order: 120
status: active
version: 0.2.4-dev
last_updated: 2026-12-31
---

# Installer Development & Releases

This document is for engineers maintaining and releasing `novus-installer`.

## Toolchain & Dependencies

- **Module path:** `github.com/sgc-novus/novus-installer`
- **Go directive (`go.mod`):** `go 1.26.0` (note: `.github/workflows/release.yml` compiles release binaries with Go `1.27.5`; `.github/workflows/ci.yml` uses `go-version-file: go.mod`).
- **Direct dependencies:**
  - `github.com/creack/pty v1.1.21` — PTY execution for installer steps
  - `github.com/gorilla/websocket v1.5.3` — `/api/stream` WebSocket server
- **Indirect / transitive import note:** `golang.org/x/crypto v0.62.0` is currently marked `// indirect` in `go.mod` even though `internal/orchestrator/bootstrap_go.go` imports `golang.org/x/crypto/bcrypt` directly (`go mod tidy` promotes it when refreshed).
- **Frontend assets:** No Node/Vite build pipeline exists in this repo (`web/dist/` is embedded via `web/embed.go`). Authoritative locale files live in `internal/web/locales/{en,ru}.json`.

## Local Validation Commands

Run before submitting any pull request:

```bash
gofmt -l .
go vet ./...
go test ./... -count=1 -v
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o /tmp/novus-installer-amd64 ./cmd/installer
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o /tmp/novus-installer-arm64 ./cmd/installer
```

## Test Suite Overview

The repository contains **91 tests across 11 `*_test.go` files**:

- `internal/orchestrator/` (8 test files): `audit_rollback_test.go`, `bootstrap_go_test.go`, `commands_render_test.go`, `credential_validation_test.go`, `runner_helpers_test.go`, `runner_pure_test.go`, `security_validation_test.go`, `validate_test.go`.
- `internal/preflight/` (1 test file): `preflight_test.go`.
- `internal/web/` (2 test files): `locales_test.go`, `stream_test.go`.

## CI/CD Workflows

| Workflow | Trigger | Actions |
| --- | --- | --- |
| `.github/workflows/ci.yml` | PRs & pushes | `gofmt -l .`, `go vet ./...`, `go test ./... -count=1 -v`, builds `linux/amd64` and `linux/arm64` |
| `.github/workflows/release.yml` | Tags `v*` & `workflow_dispatch` | Cross-compiles `CGO_ENABLED=0` static binaries with `-ldflags` injecting `Version`, `GitCommit`, and `BuildDate`, generates `checksums.txt`, publishes GitHub Release to `SGC-NOVUS/installer` |

## Versioning & Changelog Rules

- Keep `internal/version/version.go` and `CHANGELOG.md` synchronized under SemVer `0.x.y` (Keep a Changelog format).
- Update affected `docs/*.md` in the same change set as code changes.
- Author all documentation in English using neutral placeholder domains (`panel.domain.com`, `id.domain.com`, `admin@domain.com`).
- Never add AI-authorship or AI-generation references to source, commits, changelogs, manifests, release notes, or docs.
