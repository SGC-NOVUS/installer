# NOVUS Installer Repository Rules

## Scope

The installer is an ephemeral bootstrapper only. It prepares host prerequisites, downloads release artifacts, verifies integrity (checksum/signature enforcement is tracked as an active requirement), writes initial configuration, runs initial PostgreSQL migrations and bootstrap, checks health, and exits.

## AI Attribution Policy (Mandatory)

- Any reference claiming that code was written, generated, or developed by AI assistants is forbidden in this repository.
- Do not add AI-authorship notes to source files, commit messages, changelogs, manifests, release notes, or documentation.
- If imported content includes such references, remove them before merge.

## Boundary

- Installer must not become a persistent control plane service.
- Runtime operations after install belong to Agent and Panel contracts only.
- On non-development, non-dry-run success paths, remove the installer executable after emitting the completion event.

## Documentation & Hygiene Standards

- `docs/` and `README.md` are authored in **English** as the Single Source of Truth for downstream localization in `projects-docs`.
- Never include real production domains, IPs, tokens, or private keys in documentation; use placeholder domains (`panel.domain.com`, `id.domain.com`, `node1.domain.com`, `admin@domain.com`).
- Document unsupported, stubbed, or broken features honestly with explicit status notes.
- Update `CHANGELOG.md` and affected `docs/` in the same change set as code changes.
- Run `gofmt -l .`, `go vet ./...`, and `go test ./... -count=1` before submitting changes.
