# Changelog

All notable changes to `novus-installer` are documented in this file.
Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
this repository follows [SemVer 2.0.0](https://semver.org/) on the `0.x.y` pre-release line.

## [Unreleased]

### Fixed
- Include `id.<domain>` as a SAN in both Let's Encrypt HTTP and Cloudflare DNS `certbot` invocations so the generated `id.<domain>` Nginx TLS vhost receives a valid matching certificate.
- Write the actual external PostgreSQL `host:port` to `manifest.json` `db_target` instead of hardcoding `"localhost"`.
- Remove legacy `mysqldump` check from preflight tool warnings.
- Update installer startup banner and dry-run admin seed log to reflect the real Go + PostgreSQL 18 + `NID-0000000` (`global_admin`) stack instead of legacy PHP/MariaDB/`system_admin`.
- Keep the `Download TXT` (`novus-credentials.txt`) action available on the `success` completion screen.
- Inject `Version`, `GitCommit`, and `BuildDate` via `-ldflags -X` in `.github/workflows/release.yml` and align release note disk/OS prerequisites with preflight checks (`10 GiB`, Ubuntu `22.04`–`26.10`, Debian `12`–`13`).

### Changed
- Rewrote `README.md` and `docs/` in English as the Single Source of Truth using neutral placeholder domains (`panel.domain.com`, `id.domain.com`), aligned with `v0.2.4-dev` code reality.
- Archived legacy `docs/GROUND_TRUTH_IMPLEMENTATION_2026-09-28.md` under `docs/dev/archive/`.

## [0.2.4-dev] - 2026-12-30

### Fixed
- Always issue canonical `NID-0000000` for the initial bootstrapped administrator (instead of a random NID) and mark `nomenclature_counters` (`shared`, `identity.nid`) `initial_nid_issued = true, current_value >= 1`.

## [0.2.3-dev] - 2026-12-30

### Fixed
- Assign `global_admin` (instead of `system_admin`) to the initial bootstrapped account because `system_admin` strictly requires a pre-enrolled WebAuthn Passkey (`identity_mfa_unavailable`) before first login.

## [0.2.2-dev] - 2026-12-30

### Added
- Automated initial `system_admin` user creation in `novus_id` (`users` + `user_roles`, bcrypt password hash, Gmail canonical email) using the exact credentials entered in the wizard.
- Automated local `novus-agent` pairing: writes pre-paired encrypted `/etc/novus/agent.yaml` (AES-256-GCM envelope matching `agentstate.Store`), inserts the local `panel_nodes` record with matching `node_uuid = node_agent_id = agent_uuid`, seals `grpc_master_secret_envelope` via `novus-panel seal-node-grpc-secrets --apply`, runs `seed-ref-options`, sets `NOVUS_LOCAL_AGENT_ID`, and restarts `novus-panel`.
- Switched generated `NOVUS_PANEL_UUID` to RFC 9562 UUIDv7 to satisfy `agentstate.ValidateUUIDv7`.

## [0.2.1-dev] - 2026-12-30

### Added
- Pure-Go internal mTLS CA, agent server certificate (`DNS:localhost,IP:127.0.0.1`), and panel client certificate generation in `/etc/novus/tls/` so `novus-panel --production` passes strict Agent TLS validation on fresh installs.
- 20-second retry loop in `runSystemHealthCheck()` after starting `novus-panel` and `novus-id`.

### Fixed
- Added missing `downloadCredentials` handler to `web/dist/app.js` (so the **Скачать TXT** button actually downloads `novus-credentials.txt` with PostgreSQL/admin details).
- Removed misleading `"purging system packages"` / `"System packages purged."` rollback lines when `hardCleanup()` preserves host packages.

## [0.2.0-dev] - 2026-12-30

### Added
- Rewrote `internal/orchestrator` to deploy the Go-native NOVUS-OS stack (`novus-panel`, `novus-id`, `novus-agent`) on PostgreSQL with zero PHP/MariaDB dependencies.
- Added External PostgreSQL support (e.g. Azure Database for PostgreSQL Flexible Server with 3 logical DBs in one slot and `sslmode=require`) in both backend validation/DSN rendering and wizard UI.
- Added `-listen` CLI flag (default `:8080`) and dynamic `Accept-Language` / `Content-Language` / `notranslate` handling with extensible `locales/*.json` discovery.
- Added `NOVUS_HYBRID_AUTO_UNSEAL_V1` `master.sealed` sealing, RSA-2048 PKCS#8 signer key generation for `novus-id`, dedicated `id.<domain>` Nginx vhost block, `NOVUS_PANEL_UUID` / `NOVUS_AGENT_SHARED_SECRET` generation, and `deploy/migrate-postgres.sh` + `novus-id-postgres-grants.sql` migration invocation.

### Fixed
- Separated `systemdSetupCommand()` heredocs with newlines instead of `&&` so both `novus-id.service` and `novus-panel.service` are written cleanly.
- Made `softCleanup()` and `hardCleanup()` non-destructive (never remove shared `/etc/novus/{certs,ssl}`, unrelated secrets, or purge `nginx`/`postgresql`/`certbot`/`fail2ban`).
- Avoided pulling `postgresql-19` from PGDG when a PostgreSQL cluster (e.g. PG 18) is already installed.
- Replaced hardcoded mojibake (`U+FFFD`) in the credentials banner with i18n keys (`install.credentialsSaved`, `install.downloadTxt`), updated downloaded TXT template to PostgreSQL, extended blob URL revoke delay to 10s, and wired `DBMode`/external DB fields into inline `submitSetup`.
- Fixed `detectHostHint()` to prefer the external public IP and fixed `formatInstallerURL()` for explicit host:port `-listen` values.
- Replaced missing `.mode-grid`/`.mode-card` classes on Step 4 with native `.choice-grid`/`.choice-card` classes.
- При отмене install step audit trail теперь записывает ровно одно событие `step_canceled`, без дублирования lifecycle telemetry.

## [0.1.0] — 2026-07-18

### Added
- Полный пакет архитектурной и технической документации в директории `docs/` (Architecture, API, Install Steps, Security, Rollback, Frontend, Development).
- Интерактивный Web-Wizard первичной настройки на Vue 3 и Tailwind CSS (SPA с live-стримингом терминала xterm.js по WebSocket).
- Двухуровневая стратегия отката (Soft rollback созданных конфигураций/сертификатов и Hard rollback через `cleanup.sh`).
- Пакет `internal/version` со стандартизированным SemVer 2.0.0 версионированием и `-ldflags`.
- Preflight валидация окружения для Ubuntu 22.04/24.04 и Debian 12.
- Автоматический pairing локального агента `novus-agent`.
- Генерация криптографических конвертов секретов (master envelope, canary).

### Changed
- Устранен произвольный хардкод версии 1.0.0; проект переведен на честный pre-release `0.1.0-dev`.
- Улучшена обработка ошибок PTY выполнения команд при установке пакетов.

### Security
- Изоляция секретов в `/etc/novus/secrets` с правами доступа `0750` / `0640`.
- Защита канарейки от подделки через сверку с PHP-рантаймом панели.

## [0.0.6] — 2026-06-20

### Added
- Шаг автоматического сопряжения (auto-pair) локального демона `novus-agent` с разворачиваемой панелью.
- Автоматическая инициализация учетной записи супер-администратора (identity bootstrap).
- Загрузка учетных данных установки через плавающий баннер в UI с поддержкой скачивания Blob/data URI в обход CSP.

### Fixed
- Генерация канарейки (canary) через нативный PHP CLI для 100% совпадения алгоритма хеширования с ядром панели.
- Разрешение прав чтения скрипта canary для пользователя `www-data` и очистка устаревших emergency-блокировок.

## [0.0.5] — 2026-06-19

### Added
- Механизм отката (rollback cleanup) и сценарий `cleanup.sh` для полного сброса окружения VPS при сбое установки.
- Автоматическое выключение процесса инсталлятора (auto-shutdown) после завершения всех шагов развертывания.

### Fixed
- Исправление переопределения systemd drop-in для PHP-FPM, вызывавшего ошибку 502 Bad Gateway.
- Корректная обработка распаковки вложенных поддиректорий из архивов GitHub zipball.
- Изоляция пользователей БД MariaDB на `127.0.0.1` с аварийным fallback на root пароль.

## [0.0.4] — 2026-06-19

### Added
- Автоматическая установка и запуск `composer install` перед запуском миграций Artisan.
- Автоматическое временное отключение несовместимого расширения `grpc` перед выполнением консольных команд Artisan.
- Безопасное выполнение SQL скриптов MariaDB через конвейер `stdin` без утечки паролей в командную строку shell.

### Fixed
- Устранена ошибка перехвата системных вызовов `pkill`, приводившая к завершению собственного процесса apt.
- Корректное определение конфигурационных ini-файлов расширений PHP с помощью `sed`.

## [0.0.3] — 2026-06-18

### Added
- Enterprise-редизайн веб-интерфейса мастера установки (Tailwind CSS, темная тема, маскирование секретов в окне консоли).
- Интеграция системных компонентов: Redis, Supervisor, Fail2Ban, межсетевого экрана UFW и системного cron.
- Добавление обязательных расширений PHP: `grpc`, `redis`, `intl`, `gd`, `bcmath`.
- Автоматическое подключение официальных системных репозиториев для PHP, MariaDB и Redis.

### Security
- Маскирование конфиденциальных токенов, ключей и паролей в реальном времени при трансляции логов установки в Web UI.

## [0.0.2] — 2026-06-17

### Added
- Поддержка дистрибутивов Ubuntu 22.04/24.04/26.04 и Debian 12/13.
- Автоматическая очистка поврежденных и устаревших репозиториев APT перед началом установки.
- Механизм получения GitHub Personal Access Token (PAT) из переменных окружения, CLI и формы веб-мастера.

### Fixed
- Переход на единую поддерживаемую версию PHP 8.5.
- Устранение обрезки левой границы терминала веб-интерфейса и улучшение ANSI-подсветки.

## [0.0.1] — 2026-06-17

### Added
- Первоначальный установочный скрипт `install.sh` для развертывания платформы NOVUS.
- Базовая preflight-проверка системных требований (ОЗУ, CPU, свободное место на диске).
- Скачивание и компиляция ядра инсталлятора, копирование бинарного файла в `/usr/local/bin/novus-installer`.
- Базовый пайплайн скачивания приватного ядра панели и последнего публичного бинарника агента.

[0.1.0]: https://github.com/SGC-NOVUS/installer/releases/tag/v0.1.0
[0.0.6]: https://github.com/SGC-NOVUS/installer/releases/tag/v0.0.6
[0.0.5]: https://github.com/SGC-NOVUS/installer/releases/tag/v0.0.5
[0.0.4]: https://github.com/SGC-NOVUS/installer/releases/tag/v0.0.4
[0.0.3]: https://github.com/SGC-NOVUS/installer/releases/tag/v0.0.3
[0.0.2]: https://github.com/SGC-NOVUS/installer/releases/tag/v0.0.2
[0.0.1]: https://github.com/SGC-NOVUS/installer/releases/tag/v0.0.1
