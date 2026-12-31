# NOVUS Installer Ecosystem Manifest

**Status:** repository-scoped summary aligned with `panel-core/docs/architecture/ECOSYSTEM_MANIFEST.md`

- `installer` is strictly the **ephemeral bootstrapper** for the Go NOVUS-OS stack (`novus-panel`, `novus-id`, `novus-agent`, PostgreSQL 18, Nginx, internal ECDSA P-256 mTLS CA, `master.sealed`).
- It prepares host prerequisites, downloads release artifacts (SHA-256/signature enforcement tracked as a required hardening item), writes initial runtime configuration, runs PostgreSQL migrations, bootstraps `NID-0000000` (`global_admin`), pre-pairs the local agent, verifies health, and self-removes on production success.
- It must never become a persistent control-plane or runtime management service.
- No AI-authorship or AI-generation attribution is allowed in source, commits, changelogs, manifests, release notes, or docs.
- Documentation is authored in English with neutral placeholder domains (`panel.domain.com`, `id.domain.com`) and zero secrets/private keys.
