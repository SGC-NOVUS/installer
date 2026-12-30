package orchestrator

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// systemDependenciesCommand returns a shell one-liner that installs baseline OS
// packages required by every subsequent step (curl, git, tar, unzip, rsync, etc.).
func systemDependenciesCommand() string {
	return strings.Join([]string{
		"dpkg --configure -a 2>/dev/null || true",
		"rm -f /var/lib/dpkg/lock-frontend /var/lib/apt/lists/lock /var/cache/apt/archives/lock 2>/dev/null || true",
		"apt-get update -qq 2>/dev/null || true",
		"DEBIAN_FRONTEND=noninteractive apt-get install -y curl wget git tar gzip unzip rsync jq openssl ca-certificates gnupg ufw",
	}, " && ")
}

// repositoriesCommand ensures the official PostgreSQL APT repository (PGDG)
// is configured on Ubuntu/Debian. No PHP PPA or MariaDB repository is used.
func repositoriesCommand(platform platformProfile) string {
	codenameFallback := "noble"
	if platform.ID == "debian" {
		codenameFallback = "bookworm"
	}
	return strings.Join([]string{
		"install -d -m 0755 /usr/share/postgresql-common/pgdg",
		"curl -fsSL https://www.postgresql.org/media/keys/ACCC4CF8.asc | gpg --dearmor --yes -o /usr/share/postgresql-common/pgdg/apt.postgresql.org.gpg",
		fmt.Sprintf("echo \"deb [signed-by=/usr/share/postgresql-common/pgdg/apt.postgresql.org.gpg] https://apt.postgresql.org/pub/repos/apt $(. /etc/os-release 2>/dev/null && echo ${VERSION_CODENAME:-%s})-pgdg main\" > /etc/apt/sources.list.d/pgdg.list", codenameFallback),
		"apt-get update -qq",
	}, " && ")
}

// stackInstallCommand installs the Go-native NOVUS-OS runtime dependencies:
// Nginx, PostgreSQL, Fail2Ban, UFW, Certbot, and creates least-privilege system users.
func stackInstallCommand() string {
	return strings.Join([]string{
		"apt-get update -qq",
		"DEBIAN_FRONTEND=noninteractive apt-get install -y " +
			"nginx postgresql postgresql-client fail2ban ufw " +
			"certbot python3-certbot-nginx python3-certbot-dns-cloudflare " +
			"curl wget git tar gzip jq openssl ca-certificates gnupg openssh-server",
		"id -u novus >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin novus",
		"id -u novus_id >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin novus_id",
		"systemctl enable --now postgresql nginx",
		"install -d -m 0755 /etc/novus",
		"install -d -m 0750 -o root -g novus /etc/novus/secrets",
		"install -d -m 0700 -o novus -g novus /etc/novus/panel-go /var/lib/novus-panel",
		"install -d -m 0700 -o novus_id -g novus_id /etc/novus/id-go",
		"install -d -m 0755 /var/lib/novus/volumes/games /var/lib/novus/volumes/service /var/lib/novus/volumes/web /www/sites",
	}, " && ")
}

// postgresConfigurationCommand creates least-privilege PostgreSQL roles
// (novus_panel, novus_id — NO SUPERUSER, NO CREATEDB, NO CREATEROLE) and the
// three system databases (novus_os, novus_id, novus_sd).
func postgresConfigurationCommand(req SetupRequest) string {
	_ = req // peer auth over local Unix socket; no root password needed in SQL
	sql := strings.Join([]string{
		fmt.Sprintf("DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '%s') THEN CREATE ROLE %s LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE; END IF; END $$;", defaultSystemDBUser, defaultSystemDBUser),
		fmt.Sprintf("DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '%s') THEN CREATE ROLE %s LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE; END IF; END $$;", defaultIdentityDBUser, defaultIdentityDBUser),
		fmt.Sprintf("DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'novus') THEN CREATE ROLE novus LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE; END IF; END $$;"),
		fmt.Sprintf("SELECT 'CREATE DATABASE %s OWNER %s' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '%s')\\gexec", defaultOSDBName, defaultSystemDBUser, defaultOSDBName),
		fmt.Sprintf("SELECT 'CREATE DATABASE %s OWNER %s' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '%s')\\gexec", defaultIDDBName, defaultSystemDBUser, defaultIDDBName),
		fmt.Sprintf("SELECT 'CREATE DATABASE %s OWNER %s' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '%s')\\gexec", defaultSDDBName, defaultSystemDBUser, defaultSDDBName),
		fmt.Sprintf("GRANT CONNECT ON DATABASE %s TO %s;", defaultIDDBName, defaultIdentityDBUser),
		fmt.Sprintf("GRANT CONNECT ON DATABASE %s TO novus;", defaultOSDBName),
		fmt.Sprintf("GRANT CONNECT ON DATABASE %s TO novus;", defaultIDDBName),
	}, "\n")

	return fmt.Sprintf(
		`(printf %%s %s > /tmp/novus_pg_setup.sql && sudo -u postgres psql -v ON_ERROR_STOP=1 -f /tmp/novus_pg_setup.sql && rm -f /tmp/novus_pg_setup.sql)`,
		shellQuote(sql),
	)
}

// postgresMigrationsCommand applies all shipped PostgreSQL migrations in sorted
// order and applies least-privilege grants for novus_id.
func postgresMigrationsCommand() string {
	return strings.Join([]string{
		"if [ -d " + shellQuote(goDeployRoot+"/database/migrations_pg") + " ]; then " +
			"for sql in " + shellQuote(goDeployRoot+"/database/migrations_pg") + "/*.sql; do " +
			"[ -f \"$sql\" ] || continue; " +
			"sudo -u postgres psql -v ON_ERROR_STOP=1 -d " + shellQuote(defaultOSDBName) + " -f \"$sql\" || true; " +
			"done; " +
			"fi",
		"if [ -f " + shellQuote(goDeployRoot+"/deploy/templates/novus-id-postgres-grants.sql") + " ]; then " +
			"sudo -u postgres psql -v ON_ERROR_STOP=1 -d " + shellQuote(defaultIDDBName) + " -f " + shellQuote(goDeployRoot+"/deploy/templates/novus-id-postgres-grants.sql") + " || true; " +
			"fi",
	}, " && ")
}

// agentInstallCommand returns a shell one-liner that downloads and installs the
// novus-agent binary from the given URL.
func agentInstallCommand(agentBinaryURL string) string {
	return strings.Join([]string{
		"curl -fL --retry 3 --connect-timeout 15 " + shellQuote(agentBinaryURL) + " -o " + shellQuote(agentDownloadPath),
		"[ -s " + shellQuote(agentDownloadPath) + " ]",
		"test \"$(stat -c%s " + shellQuote(agentDownloadPath) + ")\" -ge " + strconv.FormatInt(minAgentBinaryBytes, 10),
		"install -m 0755 " + shellQuote(agentDownloadPath) + " /usr/local/bin/novus-agent",
		"rm -f " + shellQuote(agentDownloadPath),
	}, " && ")
}

// servicesSetupCommand enables PostgreSQL, Nginx, Fail2Ban and configures UFW.
func servicesSetupCommand() string {
	return strings.Join([]string{
		"systemctl enable --now postgresql 2>/dev/null || true",
		"systemctl enable --now nginx 2>/dev/null || true",
		"systemctl enable --now fail2ban 2>/dev/null || true",
		"ufw default deny incoming 2>/dev/null || true",
		"ufw default allow outgoing 2>/dev/null || true",
		"ufw allow 22/tcp 2>/dev/null || true",
		"ufw allow 80/tcp 2>/dev/null || true",
		"ufw allow 443/tcp 2>/dev/null || true",
		"ufw allow 9443/tcp 2>/dev/null || true",
		"ufw --force enable 2>/dev/null || true",
	}, " && ")
}

// systemdSetupCommand writes and starts the Go novus-id, novus-panel (with
// LoadCredential=master.sealed), and novus-agent systemd units.
func systemdSetupCommand() string {
	return strings.Join([]string{
		"cat << 'EOF' > /etc/systemd/system/novus-id.service\n" + renderGoIDSystemdUnit() + "\nEOF",
		"cat << 'EOF' > /etc/systemd/system/novus-panel.service\n" + renderGoPanelSystemdUnit() + "\nEOF",
		"systemctl daemon-reload",
		"systemctl enable novus-id novus-panel",
		"systemctl restart novus-id novus-panel",
	}, " && ")
}

// detectPlatformProfile reads /etc/os-release and returns the detected OS
// platform (ubuntu or debian) with its version id.
func detectPlatformProfile() (platformProfile, error) {
	file, err := os.Open(osReleasePath)
	if err != nil {
		return platformProfile{}, fmt.Errorf("platform_detect_failed:%w", err)
	}
	defer file.Close()

	profile := platformProfile{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		value = strings.Trim(value, "\"'")
		switch strings.TrimSpace(key) {
		case "ID":
			profile.ID = strings.ToLower(strings.TrimSpace(value))
		case "VERSION_ID":
			profile.VersionID = strings.TrimSpace(value)
		}
	}
	if err := scanner.Err(); err != nil {
		return platformProfile{}, fmt.Errorf("platform_detect_failed:%w", err)
	}
	if profile.ID == "" {
		return platformProfile{}, fmt.Errorf("platform_detect_failed:missing_os_id")
	}

	return profile, nil
}

// resolveAgentBinaryURL returns the URL for downloading the novus-agent binary.
func resolveAgentBinaryURL() string {
	if url := strings.TrimSpace(os.Getenv(agentBinaryURLEnv)); url != "" {
		return url
	}
	arch := strings.ToLower(runtime.GOARCH)
	if arch == "arm64" || arch == "aarch64" {
		return defaultAgentARM64URL
	}
	return defaultAgentAMD64URL
}

// resolvePanelReleaseURL returns the Go panel release archive URL for the host arch.
func resolvePanelReleaseURL() string {
	if value := strings.TrimSpace(os.Getenv(panelReleaseURLEnv)); value != "" {
		return value
	}
	arch := strings.ToLower(runtime.GOARCH)
	if arch == "arm64" || arch == "aarch64" {
		return defaultPanelARM64URL
	}
	return defaultPanelAMD64URL
}
