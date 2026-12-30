package orchestrator

import (
	"strings"
	"testing"
)

func TestSystemAndStackCommands(t *testing.T) {
	if !strings.Contains(systemDependenciesCommand(), "apt-get install") {
		t.Error("system deps should install packages")
	}
	stack := stackInstallCommand()
	for _, want := range []string{"nginx", "postgresql", "postgresql-client", "certbot", "useradd --system"} {
		if !strings.Contains(stack, want) {
			t.Errorf("stack install missing %q", want)
		}
	}
	for _, forbid := range []string{"mariadb-server", "php8", "php-fpm", "composer"} {
		if strings.Contains(stack, forbid) {
			t.Errorf("Go stack install must not reference legacy %q", forbid)
		}
	}
}

func TestRepositoriesCommandPerPlatform(t *testing.T) {
	debian := repositoriesCommand(platformProfile{ID: "debian", VersionID: "12"})
	if !strings.Contains(debian, "apt.postgresql.org") || !strings.Contains(debian, "bookworm") {
		t.Error("debian repo should use PGDG bookworm")
	}
	ubuntu := repositoriesCommand(platformProfile{ID: "ubuntu", VersionID: "24.04"})
	if !strings.Contains(ubuntu, "apt.postgresql.org") || !strings.Contains(ubuntu, "noble") {
		t.Error("ubuntu repo should use PGDG noble")
	}
	if strings.Contains(ubuntu, "ondrej/php") || strings.Contains(debian, "sury.org") {
		t.Error("repositories must not add legacy PHP PPAs")
	}
}

func TestPostgresConfigurationCommandLeastPrivilege(t *testing.T) {
	cmd := postgresConfigurationCommand(SetupRequest{})
	for _, want := range []string{
		"NOSUPERUSER NOCREATEDB NOCREATEROLE",
		"novus_os", "novus_id", "novus_sd", "novus_panel",
		"sudo -u postgres psql -v ON_ERROR_STOP=1",
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("postgres setup missing %q", want)
		}
	}
}

func TestAgentInstallCommand(t *testing.T) {
	cmd := agentInstallCommand("https://example.com/novus-agent")
	if !strings.Contains(cmd, "curl -fL") {
		t.Error("should download via curl")
	}
	if !strings.Contains(cmd, "/usr/local/bin/novus-agent") {
		t.Error("should install to /usr/local/bin")
	}
}

func TestNginxAndSSLCommandModes(t *testing.T) {
	base := SetupRequest{Domain: "panel.example.com"}

	le := base
	le.SSLMode = "letsencrypt"
	if cmd := nginxAndSSLCommand(le, "panel.example.com", "admin@example.com"); !strings.Contains(cmd, "certbot --nginx") {
		t.Error("letsencrypt should run certbot --nginx")
	}

	cf := base
	cf.SSLMode = "cloudflare"
	cf.CloudflareAPIToken = "cf-token"
	if cmd := nginxAndSSLCommand(cf, "panel.example.com", "admin@example.com"); !strings.Contains(cmd, "dns-cloudflare") {
		t.Error("cloudflare should use dns-cloudflare")
	}

	custom := base
	custom.SSLMode = "custom"
	custom.CustomCertificate = "CERT"
	custom.CustomPrivateKey = "KEY"
	if cmd := nginxAndSSLCommand(custom, "panel.example.com", "admin@example.com"); !strings.Contains(cmd, "ssl_certificate") {
		t.Error("custom should write TLS vhost")
	}

	ip := base
	ip.SSLMode = "letsencrypt"
	if cmd := nginxAndSSLCommand(ip, "192.168.1.10", "admin@example.com"); strings.Contains(cmd, "certbot") {
		t.Error("IP host should not invoke certbot")
	}
}

func TestGoPanelCommands(t *testing.T) {
	deploy := panelDeploymentCommand("https://example.com/novus-panel-go-linux-amd64.tar.gz", "")
	for _, want := range []string{"tar -tzf", "/usr/local/bin/novus-panel", "/usr/local/bin/novus-id"} {
		if !strings.Contains(deploy, want) {
			t.Errorf("panel deploy missing %q", want)
		}
	}
	for _, forbid := range []string{"unzip", "composer", "www-data"} {
		if strings.Contains(deploy, forbid) {
			t.Errorf("Go panel deploy must not reference legacy %q", forbid)
		}
	}
	bridge := panelBridgeCommand()
	if !strings.Contains(bridge, "migrate-postgres.sh") || !strings.Contains(bridge, "novus-id-postgres-grants.sql") {
		t.Errorf("bridge should invoke migrate-postgres.sh and grants SQL, got: %s", bridge)
	}
	if strings.Contains(bridge, "composer") || strings.Contains(bridge, "artisan") {
		t.Error("bridge must not reference composer or artisan")
	}
}

func TestExternalPostgresAzureMode(t *testing.T) {
	req := SetupRequest{
		Domain:          "panel.example.com",
		AdminEmail:      "admin@example.com",
		AdminPassword:   "StrongPass!2026",
		DBMode:          "external",
		DBHost:          "myserver.postgres.database.azure.com",
		DBPort:          5432,
		DBUser:          "pgadmin",
		DBPanelPassword: "PgStrongPass!2026",
		DBSSLMode:       "require",
		DBOSName:        "novus_os",
		DBIDName:        "novus_id",
		DBSDName:        "novus_sd",
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("external Azure PG request should be valid: %v", err)
	}
	stack := stackInstallCommandForDB("external")
	if strings.Contains(stack, "postgresql postgresql-client") {
		t.Error("external DB mode should not install local postgresql server")
	}
	if !strings.Contains(stack, "postgresql-client") {
		t.Error("external DB mode must still install postgresql-client")
	}
	panelEnv := renderPanelEnvironment(req, "https://panel.example.com", "", "", "")
	if !strings.Contains(panelEnv, "myserver.postgres.database.azure.com:5432/novus_os?sslmode=require") {
		t.Errorf("panel env missing external Azure DSN: %s", panelEnv)
	}
	idEnv := renderGoIDEnvironmentWithDB(req, "example.com")
	if !strings.Contains(idEnv, "myserver.postgres.database.azure.com:5432/novus_id?sslmode=require") {
		t.Errorf("id env missing external Azure DSN: %s", idEnv)
	}
	if !strings.Contains(idEnv, "NOVUS_ID_PORTAL_URL=") || !strings.Contains(idEnv, "NOVUS_ID_PUBLIC_SITE_URL=") {
		t.Errorf("id env missing portal/public URLs: %s", idEnv)
	}
	mig := postgresMigrationsCommand(req)
	if !strings.Contains(mig, "NOVUS_PG_MIGRATE_AS_DATABASE_OWNER=0") || !strings.Contains(mig, "migrate-postgres.sh") {
		t.Errorf("external migration command unexpected: %s", mig)
	}
}

func TestHybridMasterKeySealAndRSASigner(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	fp := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	payload, err := encodeHybridSealedMasterKey(key, fp)
	if err != nil {
		t.Fatalf("encodeHybridSealedMasterKey failed: %v", err)
	}
	if !strings.Contains(string(payload), hybridMasterKeySealSignature) {
		t.Errorf("missing signature in sealed payload: %s", string(payload))
	}
	rsaPEM, err := generateRSASignerKeyPEM()
	if err != nil {
		t.Fatalf("generateRSASignerKeyPEM failed: %v", err)
	}
	if !strings.Contains(string(rsaPEM), "BEGIN PRIVATE KEY") {
		t.Error("expected PKCS#8 PRIVATE KEY PEM")
	}
	bundle, err := generateInternalMTLSBundle()
	if err != nil {
		t.Fatalf("generateInternalMTLSBundle failed: %v", err)
	}
	for name, pemBytes := range map[string][]byte{
		"ca.crt":           bundle.CACertPEM,
		"ca.key":           bundle.CAKeyPEM,
		"agent.crt":        bundle.AgentCertPEM,
		"agent.key":        bundle.AgentKeyPEM,
		"panel-client.crt": bundle.ClientCertPEM,
		"panel-client.key": bundle.ClientKeyPEM,
	} {
		if len(pemBytes) == 0 || !strings.Contains(string(pemBytes), "BEGIN ") {
			t.Errorf("invalid PEM for %s", name)
		}
	}
}

func TestRenderNginxIdentitySplitVHost(t *testing.T) {
	httpVHost := renderNginxVHost("panel.example.com")
	if !strings.Contains(httpVHost, "server_name id.panel.example.com;") || !strings.Contains(httpVHost, "proxy_pass http://127.0.0.1:18086;") {
		t.Errorf("HTTP vhost missing dedicated id.* block:\n%s", httpVHost)
	}
	tlsVHost := renderNginxTLSVHost("panel.example.com", "/c.pem", "/k.pem")
	if !strings.Contains(tlsVHost, "server_name id.panel.example.com;") || !strings.Contains(tlsVHost, "proxy_pass http://127.0.0.1:18086;") {
		t.Errorf("TLS vhost missing dedicated id.* block:\n%s", tlsVHost)
	}
}

func TestRenderGoSystemdAndEnv(t *testing.T) {
	panelUnit := renderGoPanelSystemdUnit()
	for _, want := range []string{"User=novus", "LoadCredential=master.sealed:/etc/novus/secrets/master.sealed", "ExecStart=/usr/local/bin/novus-panel --production"} {
		if !strings.Contains(panelUnit, want) {
			t.Errorf("panel systemd unit missing %q", want)
		}
	}
	idUnit := renderGoIDSystemdUnit()
	for _, want := range []string{"User=novus_id", "ExecStartPre=/usr/local/bin/novus-id --check", "ExecStart=/usr/local/bin/novus-id"} {
		if !strings.Contains(idUnit, want) {
			t.Errorf("novus-id systemd unit missing %q", want)
		}
	}
	panelEnv := renderPanelEnvironment(SetupRequest{}, "https://panel.example.com", "", "", "")
	for _, want := range []string{"NOVUS_PANEL_HTTP_ADDR=", "NOVUS_POSTGRES_DSN=", "NOVUS_ID_POSTGRES_DSN=", "NOVUS_NODE_SECRET_KEK_FILE=", "NOVUS_PANEL_JWT_SECRET="} {
		if !strings.Contains(panelEnv, want) {
			t.Errorf("panel env missing %q", want)
		}
	}
	idEnv := renderGoIDEnvironment("example.com")
	if !strings.Contains(idEnv, "NOVUS_ID_ISSUER=\"https://id.example.com\"") || !strings.Contains(idEnv, "NOVUS_ID_SIGNER_FILE=") {
		t.Errorf("id env unexpected: %s", idEnv)
	}
	setup := systemdSetupCommand()
	if !strings.Contains(setup, "novus-id.service") || !strings.Contains(setup, "novus-panel.service") {
		t.Error("systemdSetupCommand should install both Go units")
	}
	if strings.Contains(setup, "EOF &&") {
		t.Errorf("systemdSetupCommand must separate heredocs with newlines, not &&:\n%s", setup)
	}
	if !strings.Contains(setup, "\nEOF\ncat << 'EOF'") {
		t.Errorf("systemdSetupCommand heredoc terminator broken:\n%s", setup)
	}
}

func TestRenderNginxVHost(t *testing.T) {
	vhost := renderNginxVHost("panel.example.com")
	if !strings.Contains(vhost, "server_name panel.example.com") {
		t.Error("missing server_name")
	}
	if !strings.Contains(vhost, "proxy_pass http://127.0.0.1:18087") {
		t.Error("missing Go panel proxy_pass")
	}
	if strings.Contains(vhost, "php") || strings.Contains(vhost, "fastcgi") {
		t.Error("Nginx vhost must not reference PHP/fastcgi")
	}
}

func TestRenderNginxTLSVHost(t *testing.T) {
	vhost := renderNginxTLSVHost("panel.example.com", "/c.pem", "/k.pem")
	for _, want := range []string{
		"ssl_certificate /c.pem;",
		"ssl_certificate_key /k.pem;",
		"return 301 https://",
		"Strict-Transport-Security",
		"proxy_pass http://127.0.0.1:18087",
		"proxy_read_timeout 600s;",
	} {
		if !strings.Contains(vhost, want) {
			t.Errorf("TLS vhost missing %q", want)
		}
	}
}

func TestRenderAgentResourceProfileDropIn(t *testing.T) {
	standard := renderAgentResourceProfileDropIn("standard")
	if !strings.Contains(standard, "MemoryMax=256M") || !strings.Contains(standard, "CPUQuota=40%") {
		t.Error("standard profile should set 256M/40%")
	}
	tiny := renderAgentResourceProfileDropIn("tiny")
	if !strings.Contains(tiny, "MemoryMax=128M") || !strings.Contains(tiny, "CPUQuota=20%") {
		t.Error("tiny profile should set 128M/20%")
	}
	performance := renderAgentResourceProfileDropIn("performance")
	if !strings.Contains(performance, "MemoryMax=512M") || !strings.Contains(performance, "CPUQuota=80%") {
		t.Error("performance profile should set 512M/80%")
	}
}

func TestQuoteEnvValueEscaping(t *testing.T) {
	got := quoteEnvValue("a\"b\\c\nd")
	if !strings.Contains(got, "\\\"") || !strings.Contains(got, "\\\\") || !strings.Contains(got, "\\n") {
		t.Errorf("quoteEnvValue did not escape correctly: %q", got)
	}
}
