# NOVUS Installer Repository Rules

## Scope

The installer is an ephemeral bootstrapper only. It prepares host prerequisites, installs signed release artifacts, verifies integrity, writes initial configuration, and exits.

## AI Attribution Policy (Mandatory)

- Any reference claiming that code was written, generated, or developed by AI assistants is forbidden in this repository.
- Do not add AI-authorship notes to source files, commit messages, changelogs, manifests, release notes, or documentation.
- If imported content includes such references, remove them before merge.

## Boundary

- Installer must not become a persistent control plane service.
- Runtime operations after install belong to Agent and Panel contracts only.
