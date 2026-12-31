package orchestrator

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const (
	osReleasePath                   = "/etc/os-release"
	defaultOSDBName                 = "novus_os"
	defaultIDDBName                 = "novus_id"
	defaultSDDBName                 = "novus_sd"
	defaultSystemDBUser             = "novus_panel"
	defaultIdentityDBUser           = "novus_id"
	defaultAgentAMD64URL            = "https://github.com/SGC-NOVUS/agent/releases/latest/download/novus-agent-linux-amd64"
	defaultAgentARM64URL            = "https://github.com/SGC-NOVUS/agent/releases/latest/download/novus-agent-linux-arm64"
	agentBinaryURLEnv               = "NOVUS_INSTALLER_AGENT_BINARY_URL"
	defaultPanelAMD64URL            = "https://github.com/SGC-NOVUS/panel/releases/latest/download/novus-panel-go-linux-amd64.tar.gz"
	defaultPanelARM64URL            = "https://github.com/SGC-NOVUS/panel/releases/latest/download/novus-panel-go-linux-arm64.tar.gz"
	defaultPanelReleaseURL          = defaultPanelAMD64URL
	panelReleaseURLEnv              = "NOVUS_INSTALLER_PANEL_RELEASE_URL"
	panelGithubPATEnv               = "NOVUS_INSTALLER_GITHUB_PAT"
	installerModuleRegistryURLEnv   = "NOVUS_INSTALLER_MODULE_REGISTRY_URL"
	installerModuleBootstrapPoolEnv = "NOVUS_INSTALLER_MODULE_BOOTSTRAP_POOL"
	defaultModuleRegistryURL        = "https://raw.githubusercontent.com/SGC-NOVUS/modules/main/registry/index.json"
	defaultModuleBootstrapPool      = "overview,users,profile,security,settings,monitoring,files,services,websites,databases,scheduler,terminal,backups"
	panelInstallRoot                = "/var/lib/novus-panel"
	goDeployRoot                    = "/opt/novus-deploy"
	panelPublicRoot                 = "/var/lib/novus-panel/public"
	panelEnvPath                    = "/etc/novus/secrets/novus-panel.env"
	panelSecretsDir                 = "/etc/novus/secrets"
	panelSecretsEnvPath             = "/etc/novus/secrets/novus-panel.env"
	idSecretsEnvPath                = "/etc/novus/secrets/novus-id.env"
	masterSealedPath                = "/etc/novus/secrets/master.sealed"
	panelNodeKEKPath                = "/etc/novus/panel-go/node.kek"
	idSignerKeyPath                 = "/etc/novus/id-go/active.pem"
	panelHTTPAddr                   = "127.0.0.1:18087"
	idHTTPAddr                      = "127.0.0.1:18086"
	moduleRegistryPublicKeysPath    = "/etc/novus/secrets/module_registry_public_keys.json"
	moduleRegistrySignatureKeyID    = "sgc-novus-modules"
	masterKeyFilePath               = "/etc/novus/secrets/master.sealed"
	pendingMasterKeyPath            = "/etc/novus/secrets/master.sealed.next"
	cloudflareSharedSecret          = "/etc/novus/secrets/cloudflare_kms_shared_secret"
	nginxSitePath                   = "/etc/nginx/sites-available/novus-installer.conf"
	nginxSiteEnabledPath            = "/etc/nginx/sites-enabled/novus-installer.conf"
	manifestDir                     = "/etc/novus"
	sslAssetDir                     = "/etc/novus/ssl"
	manifestPath                    = "/etc/novus/manifest.json"
	panelArchivePath                = "/tmp/novus-panel-go.tar.gz"
	agentDownloadPath               = "/tmp/novus-agent"
	cloudflareCredsPath             = "/root/.secrets/certbot/cloudflare.ini"
	localHealthCheckURL             = "http://127.0.0.1:18087/api/health"
	defaultDryRunDelay              = time.Second
	healthCheckTimeout              = 5 * time.Second
	minPanelArchiveBytes            = int64(10 * 1024)
	minAgentBinaryBytes             = int64(1024)
	restorePayloadMaxBytes          = int64(32 * 1024 * 1024)

	// defaultPTYStepTimeout is the maximum wall-clock time a single install
	// step may spend in its PTY command before the context is cancelled.
	defaultPTYStepTimeout = 15 * time.Minute
)

//go:embed assets/module_registry_public_key.txt
var moduleRegistryPublicKeyPEM string

var ErrAlreadyRunning = errors.New("install_already_running")

var securityEntranceReservedSegments = map[string]struct{}{
	"api":                   {},
	"assets":                {},
	"auth":                  {},
	"build":                 {},
	"favicon.ico":           {},
	"g":                     {},
	"index.php":             {},
	"login":                 {},
	"p":                     {},
	"public":                {},
	"setup":                 {},
	"apple-touch-icon.png":  {},
	"safari-pinned-tab.svg": {},
}

var integrationRequiredFields = map[string][]string{
	"telegram":              {"telegram_bot_token", "telegram_admin_chat_id", "telegram_client_secret"},
	"discord_notifications": {"discord_bot_token", "discord_admin_id", "discord_client_secret"},
	"google":                {"google_client_id", "google_client_secret"},
	"github":                {"github_client_id", "github_client_secret"},
	"github_cli":            {"github_pat"},
	"gemini":                {"gemini_api_key"},
	"discord":               {"discord_client_id", "discord_client_secret"},
	"cloudflare":            {"cloudflare_api_token", "cloudflare_account_id"},
	"steam":                 {"steam_web_api_key"},
	"smtp":                  {"smtp_host", "smtp_port", "smtp_user", "smtp_password", "smtp_from_name", "smtp_from_email"},
	"novus_agent":           {"installer_url", "installer_auth_header"},
}

type StatusMessage struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	URL  string `json:"url,omitempty"`
}

type OutputSink interface {
	io.Writer
	EmitStatus(StatusMessage) error
}

type RunnerOptions struct {
	DevMode     bool
	DryRun      bool
	DryRunDelay time.Duration
	// AuditWriter overrides the destination for the JSON-line audit trail. When
	// nil the runner appends to defaultInstallAuditLogPath (falling back to
	// stderr if that path cannot be opened). Primarily used by tests.
	AuditWriter io.Writer
	// AuditDisabled turns the audit trail into a no-op.
	AuditDisabled bool
	// OnComplete is an optional callback invoked when the orchestrator finishes successfully.
	OnComplete func()
}

type SecurityEntranceConfig struct {
	Enabled       bool
	Path          string
	Port          int
	WindowSeconds int
	MaxAttempts   int
	BlockSeconds  int
}

type RestoreConfig struct {
	SourceType     string
	BackupURL      string
	BackupFile     string
	BackupPayload  string
	KeyMaterial    string
	RecoveryPhrase string
	ImportMode     string
}

type CloudflareKMSConfig struct {
	Enabled        bool
	APIToken       string
	AccountID      string
	ScriptName     string
	NamespaceTitle string
	ZoneID         string
	RoutePattern   string
	WorkerURL      string
}

type IntegrationConfig struct {
	Key     string
	Enabled bool
	Fields  map[string]string
}

type SetupRequest struct {
	Domain             string
	InstallMode        string
	UseLetsEncrypt     bool
	SSLMode            string
	CloudflareAPIToken string
	CustomCertificate  string
	CustomPrivateKey   string
	AdminEmail         string
	AdminUsername      string
	AdminPassword      string
	DBRootPassword     string
	DBPanelPassword    string
	DBMode             string
	DBHost             string
	DBPort             int
	DBUser             string
	DBSSLMode          string
	DBOSName           string
	DBIDName           string
	DBSDName           string
	MasterKeyMode      string
	MasterKey          string
	MasterKeyBackend   string
	GitHubPAT          string `json:"github_pat"` // GitHub PAT: backend receives as "github_pat" (via env) or "GitHubPAT" (from web form)
	GitHubPATAlt       string `json:"GitHubPAT"`  // Web form sends this casing — will be merged in Validate()
	SecurityEntrance   SecurityEntranceConfig
	Restore            RestoreConfig
	CloudflareKMS      CloudflareKMSConfig
	TelegramEnabled    bool
	TelegramBotToken   string
	TelegramAdminID    string
	DiscordEnabled     bool
	DiscordBotToken    string
	DiscordAdminID     string
	Integrations       []IntegrationConfig
}

type Step struct {
	Name string
	Run  func(context.Context, SetupRequest, *Runner) error
	// Rollback is an optional compensating action invoked when a later step
	// fails. It is only registered for steps that create installer-owned
	// artifacts that are safe to remove on abort (never secrets, databases, or
	// the master key). Rollback must be idempotent.
	Rollback func(context.Context, SetupRequest, *Runner) error
}

type Runner struct {
	output          OutputSink
	devMode         bool
	dryRun          bool
	dryRunDelay     time.Duration
	onComplete      func()
	agentBinaryURL  string
	panelReleaseURL string
	audit           *InstallAuditLogger

	mu      sync.Mutex
	running bool
}

func NewRunner(output OutputSink, options RunnerOptions) *Runner {
	dryRunDelay := options.DryRunDelay
	if dryRunDelay <= 0 {
		dryRunDelay = defaultDryRunDelay
	}

	auditWriter := options.AuditWriter
	if auditWriter == nil {
		auditWriter = resolveInstallAuditWriter(defaultInstallAuditLogPath)
	}
	auditEnabled := !options.AuditDisabled

	return &Runner{
		output:          output,
		devMode:         options.DevMode,
		dryRun:          options.DryRun,
		dryRunDelay:     dryRunDelay,
		onComplete:      options.OnComplete,
		agentBinaryURL:  resolveAgentBinaryURL(),
		panelReleaseURL: resolvePanelReleaseURL(),
		audit:           NewInstallAuditLogger(auditWriter, auditEnabled),
	}
}

func (r *Runner) Start(ctx context.Context, request SetupRequest) error {
	if err := request.Validate(); err != nil {
		return err
	}

	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return ErrAlreadyRunning
	}
	r.running = true
	r.mu.Unlock()

	go r.run(ctx, request)
	return nil
}

func (r *Runner) run(ctx context.Context, request SetupRequest) {
	defer func() {
		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
	}()

	domain, err := normalizeDomain(request.Domain)
	if err != nil {
		r.emitStatus(StatusMessage{Type: "error", Text: err.Error()})
		r.writeLine(fmt.Sprintf("\x1b[31m[FAILED]\x1b[0m %s\r\n", err.Error()))
		log.Printf("novus-installer invalid domain: %v", err)
		return
	}

	r.writeLine("\x1b[36m================================================\x1b[0m\r\n")
	r.writeLine("\x1b[36m[i] Components to be installed:\x1b[0m\r\n")
	r.writeLine(" - Nginx, PostgreSQL 18, Fail2Ban, UFW, Certbot\r\n")
	r.writeLine(" - Go binaries: novus-panel, novus-id, novus-agent\r\n")
	r.writeLine(" - Internal ECDSA P-256 mTLS CA and master.sealed\r\n")
	r.writeLine("\x1b[36m================================================\x1b[0m\r\n\r\n")

	platform, err := detectPlatformProfile()
	if err != nil {
		r.emitStatus(StatusMessage{Type: "error", Text: err.Error()})
		r.writeLine(fmt.Sprintf("\x1b[31m[FAILED]\x1b[0m %s\r\n", err.Error()))
		log.Printf("novus-installer platform detection failed: %v", err)
		return
	}

	// Resolve GitHub PAT from all sources before passing to install steps.
	request.resolveGitHubPAT()

	finishURL := buildFinishURL(domain, request.effectiveSSLMode())
	steps := r.buildInstallSteps(request, domain, platform)

	r.emitStatus(StatusMessage{Type: "step", Text: "Подготовка install pipeline"})
	r.writeLine("\x1b[35m[NOVUS]\x1b[0m Installer orchestration started.\r\n")
	r.writeLine(fmt.Sprintf("\x1b[2mTarget domain: %s | Admin email: %s | OS: %s %s\x1b[0m\r\n", domain, sanitizeField(request.AdminEmail), platform.ID, platform.VersionID))

	r.audit.Log(InstallAuditEvent{Event: "install_start", Total: len(steps)})

	completed := make([]Step, 0, len(steps))
	for index, step := range steps {
		r.emitStatus(StatusMessage{Type: "step", Text: step.Name})
		r.writeLine(fmt.Sprintf("\r\n\x1b[34m==> [%d/%d] %s\x1b[0m\r\n", index+1, len(steps), step.Name))
		r.audit.Log(InstallAuditEvent{Event: "step_start", Step: step.Name, Index: index + 1, Total: len(steps)})

		started := time.Now()
		stepCtx, stepCancel := context.WithTimeout(ctx, defaultPTYStepTimeout)
		if err := step.Run(stepCtx, request, r); err != nil {
			stepCancel()
			r.audit.Log(InstallAuditEvent{Event: "step_failed", Step: step.Name, Index: index + 1, Total: len(steps), Outcome: "error", Reason: err.Error(), DurationMs: time.Since(started).Milliseconds()})
			r.emitStatus(StatusMessage{Type: "error", Text: fmt.Sprintf("%s: %s", step.Name, err.Error())})
			r.writeLine(fmt.Sprintf("\x1b[31m[FAILED]\x1b[0m %s\r\n", err.Error()))
			log.Printf("novus-installer orchestrator failed: %v", err)
			r.rollback(ctx, request, completed)
			r.audit.Log(InstallAuditEvent{Event: "install_aborted", Step: step.Name, Index: index + 1, Total: len(steps), Reason: err.Error()})
			return
		}
		stepCancel()
		if err := ctx.Err(); err != nil {
			r.audit.Log(InstallAuditEvent{Event: "step_canceled", Step: step.Name, Index: index + 1, Total: len(steps), Outcome: "canceled", Reason: err.Error(), DurationMs: time.Since(started).Milliseconds()})
			r.emitStatus(StatusMessage{Type: "error", Text: fmt.Sprintf("%s: %v", step.Name, err)})
			r.writeLine(fmt.Sprintf("\x1b[31m[FAILED]\x1b[0m orchestration canceled: %v\r\n", err))
			log.Printf("novus-installer orchestrator canceled: %v", err)
			r.rollback(ctx, request, completed)
			r.audit.Log(InstallAuditEvent{Event: "install_aborted", Step: step.Name, Index: index + 1, Total: len(steps), Reason: err.Error()})
			return
		}

		r.audit.Log(InstallAuditEvent{Event: "step_success", Step: step.Name, Index: index + 1, Total: len(steps), Outcome: "ok", DurationMs: time.Since(started).Milliseconds()})
		completed = append(completed, step)
	}

	r.audit.Log(InstallAuditEvent{Event: "install_complete", Total: len(steps), Outcome: "ok"})
	r.emitStatus(StatusMessage{Type: "finish", Text: "Установка успешно завершена", URL: finishURL})
	r.writeLine("\r\n\x1b[32m[SUCCESS]\x1b[0m Installation steps completed successfully.\r\n")
	log.Printf("novus-installer orchestrator finished successfully")
	r.maybeSelfDestruct()

	if r.onComplete != nil {
		r.onComplete()
	}
}

// rollback invokes the compensating action of every completed step that defines
// one, in reverse order. Rollback is best-effort: a failing compensator is
// logged and the sweep continues so the remaining artifacts are still cleaned.
func (r *Runner) rollback(ctx context.Context, request SetupRequest, completed []Step) {
	hasRollback := false
	for _, step := range completed {
		if step.Rollback != nil {
			hasRollback = true
			break
		}
	}
	if !hasRollback {
		return
	}

	r.audit.Log(InstallAuditEvent{Event: "rollback_start"})
	r.emitStatus(StatusMessage{Type: "step", Text: "Полный откат установки — удаление всех артефактов"})
	r.writeLine("\r\n\x1b[33m==> Полный откат установки\x1b[0m\r\n")

	// 1. Per-step rollback handlers (reverse order).
	for i := len(completed) - 1; i >= 0; i-- {
		step := completed[i]
		if step.Rollback == nil {
			continue
		}
		r.audit.Log(InstallAuditEvent{Event: "rollback_step_start", Step: step.Name})
		started := time.Now()
		if err := step.Rollback(ctx, request, r); err != nil {
			r.audit.Log(InstallAuditEvent{Event: "rollback_step_failed", Step: step.Name, Outcome: "error", Reason: err.Error(), DurationMs: time.Since(started).Milliseconds()})
			r.writeLine(fmt.Sprintf("\x1b[31m[ROLLBACK FAILED]\x1b[0m %s: %s\r\n", step.Name, err.Error()))
			log.Printf("novus-installer rollback failed for %q: %v", step.Name, err)
			continue
		}
		r.audit.Log(InstallAuditEvent{Event: "rollback_step_success", Step: step.Name, Outcome: "ok", DurationMs: time.Since(started).Milliseconds()})
		r.writeLine(fmt.Sprintf("\x1b[33m[ROLLBACK]\x1b[0m %s\r\n", step.Name))
	}

	// 2. Soft cleanup: remove installer artifacts (configs, temp files, DBs)
	// but do NOT purge system packages — they may be needed by other services.
	r.writeLine("\x1b[33m[ROLLBACK]\x1b[0m Soft cleanup — removing installer artifacts...\r\n")
	if err := r.softCleanup(ctx, request); err != nil {
		r.writeLine(fmt.Sprintf("\x1b[31m[CLEANUP FAILED]\x1b[0m %s\r\n", err.Error()))
	} else {
		r.writeLine("\x1b[33m[ROLLBACK]\x1b[0m Installer artifacts removed.\r\n")
	}

	// 3. Hard cleanup: intentionally non-destructive (preserves system packages).
	if r.devMode {
		if err := r.hardCleanup(ctx, request); err != nil {
			r.writeLine(fmt.Sprintf("\x1b[31m[HARD CLEANUP FAILED]\x1b[0m %s\r\n", err.Error()))
		}
	}

	r.audit.Log(InstallAuditEvent{Event: "rollback_complete"})
}

// softCleanup removes ONLY installer-created NOVUS-OS artifacts and preserves
// shared host directories (/etc/novus/certs, /etc/novus/ssl, unrelated secrets)
// as well as system services (nginx, postgresql, certbot, fail2ban).
func (r *Runner) softCleanup(ctx context.Context, _ SetupRequest) error {
	if r.dryRun {
		r.writeLine("[DRY-RUN] Would remove installer-owned NOVUS-OS artifacts.\r\n")
		return nil
	}

	// Stop ONLY panel/id/agent — never stop shared nginx or postgresql.
	for _, svc := range []string{"novus-panel", "novus-id", "novus-agent"} {
		_ = r.runPTYCommand(ctx, "systemctl stop "+svc+" 2>/dev/null || true")
	}

	// Remove ONLY installer-owned paths (never wipe all of /etc/novus, /etc/novus/secrets, /etc/novus/ssl, or /etc/novus/certs).
	for _, path := range []string{
		panelInstallRoot,
		goDeployRoot,
		"/etc/novus/panel-go",
		"/etc/novus/id-go",
		panelSecretsEnvPath,
		idSecretsEnvPath,
		masterSealedPath,
		pendingMasterKeyPath,
		moduleRegistryPublicKeysPath,
		cloudflareSharedSecret,
		"/etc/novus/novus-agent.env",
		"/etc/novus/agent.yaml",
		manifestPath,
		nginxSiteEnabledPath,
		nginxSitePath,
		panelArchivePath,
		agentDownloadPath,
	} {
		if err := os.RemoveAll(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("softCleanup: remove %s: %v", path, err)
		}
	}

	// Remove Go binaries and systemd units.
	for _, p := range []string{
		"/usr/local/bin/novus-panel",
		"/usr/local/bin/novus-id",
		"/usr/local/bin/novus-agent",
		"/etc/systemd/system/novus-panel.service",
		"/etc/systemd/system/novus-id.service",
		"/etc/systemd/system/novus-agent.service",
	} {
		_ = os.Remove(p)
	}
	_ = r.runPTYCommand(ctx, "systemctl daemon-reload 2>/dev/null || true")
	_ = r.runPTYCommand(ctx, "nginx -t >/dev/null 2>&1 && systemctl reload nginx >/dev/null 2>&1 || true")

	return nil
}

// hardCleanup intentionally NEVER purges system packages (nginx, postgresql,
// certbot, fail2ban) so rollback cannot break co-hosted sites or databases.
func (r *Runner) hardCleanup(_ context.Context, _ SetupRequest) error {
	r.writeLine("[ROLLBACK] Preserving system packages (nginx, postgresql, certbot, fail2ban) for host safety.\r\n")
	return nil
}

// removeInstallerArtifacts deletes installer-owned files created during this
// run. It is a no-op in dry-run mode and ignores already-absent paths so it can
// be invoked safely from compensating rollback handlers.
func (r *Runner) removeInstallerArtifacts(paths ...string) error {
	if r.dryRun {
		return nil
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (req SetupRequest) Validate() error {
	checks := map[string]string{
		"Domain":          req.Domain,
		"AdminEmail":      req.AdminEmail,
		"AdminPassword":   req.AdminPassword,
		"DBPanelPassword": req.DBPanelPassword,
	}
	dbMode := req.effectiveDBMode()
	if dbMode != "local" && dbMode != "external" {
		return fmt.Errorf("setup_request_invalid:db_mode_invalid")
	}
	if dbMode == "local" {
		checks["DBRootPassword"] = req.DBRootPassword
	} else {
		checks["DBHost"] = req.DBHost
		checks["DBUser"] = req.DBUser
	}

	for field, value := range checks {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("setup_request_invalid:%s_required", strings.ToLower(field))
		}
	}

	if err := validateInstallHost(req.Domain); err != nil {
		return err
	}
	if err := validateAdminEmail(req.AdminEmail); err != nil {
		return err
	}
	if err := validatePasswordStrength("admin_password", req.AdminPassword); err != nil {
		return err
	}
	if dbMode == "local" {
		if err := validatePasswordStrength("db_root_password", req.DBRootPassword); err != nil {
			return err
		}
	} else {
		if err := validateInstallHost(req.DBHost); err != nil {
			return fmt.Errorf("setup_request_invalid:db_host_invalid")
		}
		if port := req.effectiveDBPort(); port < 1 || port > 65535 {
			return fmt.Errorf("setup_request_invalid:db_port_invalid")
		}
		if strings.ContainsAny(req.DBUser, "\x00\r\n'\"`$;&|<>()\\") {
			return fmt.Errorf("setup_request_invalid:db_user_invalid")
		}
		switch req.effectiveDBSSLMode() {
		case "require", "verify-full", "verify-ca", "prefer", "disable":
		default:
			return fmt.Errorf("setup_request_invalid:db_ssl_mode_invalid")
		}
		osDB, idDB, sdDB := req.effectiveDBNames()
		for _, dbName := range []string{osDB, idDB, sdDB} {
			if !pgIdentifierPattern.MatchString(dbName) {
				return fmt.Errorf("setup_request_invalid:db_name_invalid")
			}
		}
	}
	if err := validatePasswordStrength("db_panel_password", req.DBPanelPassword); err != nil {
		return err
	}

	switch req.effectiveInstallMode() {
	case "new_install", "restore":
		// Supported install surfaces.
	default:
		return fmt.Errorf("setup_request_invalid:install_mode_invalid")
	}

	switch req.effectiveSSLMode() {
	case "letsencrypt":
		// No additional payload fields required.
	case "cloudflare":
		if strings.TrimSpace(req.CloudflareAPIToken) == "" {
			return fmt.Errorf("setup_request_invalid:cloudflare_api_token_required")
		}
	case "custom":
		if strings.TrimSpace(req.CustomCertificate) == "" {
			return fmt.Errorf("setup_request_invalid:custom_certificate_required")
		}
		if strings.TrimSpace(req.CustomPrivateKey) == "" {
			return fmt.Errorf("setup_request_invalid:custom_private_key_required")
		}
		if err := validateCustomTLSMaterial(req.CustomCertificate, req.CustomPrivateKey); err != nil {
			return err
		}
	default:
		return fmt.Errorf("setup_request_invalid:ssl_mode_invalid")
	}

	switch req.effectiveMasterKeyMode() {
	case "automatic":
		// Generated during environment rendering.
	case "manual":
		if strings.TrimSpace(req.MasterKey) == "" {
			return fmt.Errorf("setup_request_invalid:master_key_required")
		}
	default:
		return fmt.Errorf("setup_request_invalid:master_key_mode_invalid")
	}

	if req.SecurityEntrance.Enabled {
		if err := validateSecurityEntranceConfig(req.SecurityEntrance); err != nil {
			return err
		}
	}

	if req.effectiveInstallMode() == "restore" {
		if req.effectiveRestoreSourceType() == "" {
			return fmt.Errorf("setup_request_invalid:restore_source_required")
		}
		if strings.TrimSpace(req.effectiveRestoreKeyMaterial()) == "" {
			return fmt.Errorf("setup_request_invalid:restore_key_material_required")
		}
	}

	if req.effectiveMasterKeyBackend() == "tier2_cloudflare_zero_disk_kms" {
		if strings.TrimSpace(req.effectiveCloudflareKMSAPIToken()) == "" {
			return fmt.Errorf("setup_request_invalid:cloudflare_kms_api_token_required")
		}
		if strings.TrimSpace(req.CloudflareKMS.AccountID) == "" {
			return fmt.Errorf("setup_request_invalid:cloudflare_kms_account_id_required")
		}
		if strings.TrimSpace(req.CloudflareKMS.WorkerURL) == "" {
			return fmt.Errorf("setup_request_invalid:cloudflare_kms_worker_url_required")
		}
	}

	// GitHub PAT: validate format if present; warn if missing (deferred to panel deploy step).
	if strings.TrimSpace(req.GitHubPAT) != "" {
		pat := strings.TrimSpace(req.GitHubPAT)
		if !strings.HasPrefix(pat, "github_pat_") && !strings.HasPrefix(pat, "ghp_") {
			return fmt.Errorf("setup_request_invalid:github_pat_format_invalid")
		}
	}

	for _, integration := range req.normalizedIntegrations() {
		if !integration.Enabled {
			continue
		}
		required, ok := integrationRequiredFields[integration.Key]
		if !ok {
			return fmt.Errorf("setup_request_invalid:integration_provider_invalid:%s", integration.Key)
		}
		for _, field := range required {
			if strings.TrimSpace(integration.Fields[field]) == "" {
				return fmt.Errorf("setup_request_invalid:%s_required", field)
			}
		}
	}

	return nil
}

func (req SetupRequest) effectiveInstallMode() string {
	if strings.EqualFold(strings.TrimSpace(req.InstallMode), "restore") {
		return "restore"
	}

	return "new_install"
}

// resolveGitHubPAT merges GitHub PAT from all sources: direct field, alt casing,
// github_cli integration, and environment variable. The result is stored in req.GitHubPAT.
func (req *SetupRequest) resolveGitHubPAT() {
	if strings.TrimSpace(req.GitHubPAT) != "" {
		return
	}
	if pat := strings.TrimSpace(req.GitHubPATAlt); pat != "" {
		req.GitHubPAT = pat
		return
	}
	// Check integrations (normalized — handles any casing from web form).
	for _, integration := range req.normalizedIntegrations() {
		if integration.Key == "github_cli" && integration.Enabled {
			if pat := strings.TrimSpace(integration.Fields["github_pat"]); pat != "" {
				req.GitHubPAT = pat
				return
			}
		}
	}
	if pat := strings.TrimSpace(os.Getenv(panelGithubPATEnv)); pat != "" {
		req.GitHubPAT = pat
	}
}

func (req SetupRequest) effectiveSSLMode() string {
	mode := strings.ToLower(strings.TrimSpace(req.SSLMode))
	switch mode {
	case "letsencrypt", "cloudflare", "custom":
		return mode
	}

	if strings.TrimSpace(req.CloudflareAPIToken) != "" {
		return "cloudflare"
	}
	if strings.TrimSpace(req.CustomCertificate) != "" || strings.TrimSpace(req.CustomPrivateKey) != "" {
		return "custom"
	}
	if req.UseLetsEncrypt {
		return "letsencrypt"
	}

	return "letsencrypt"
}

func (req SetupRequest) effectiveMasterKeyMode() string {
	mode := strings.ToLower(strings.TrimSpace(req.MasterKeyMode))
	if mode == "manual" || mode == "import" {
		return "manual"
	}

	return "automatic"
}

func (req SetupRequest) effectiveMasterKeyBackend() string {
	switch strings.ToLower(strings.TrimSpace(req.MasterKeyBackend)) {
	case "tier2", "cloudflare", "cloudflare_kms", "tier2_cloudflare_zero_disk_kms":
		return "tier2_cloudflare_zero_disk_kms"
	case "tier3", "tpm2", "hardware_tpm", "tier3_tpm2_hardware_sealing":
		return "tier3_tpm2_hardware_sealing"
	default:
		if req.CloudflareKMS.Enabled {
			return "tier2_cloudflare_zero_disk_kms"
		}
		return "tier1_hybrid_auto_unseal"
	}
}

func (req SetupRequest) effectiveRestoreSourceType() string {
	mode := strings.ToLower(strings.TrimSpace(req.Restore.SourceType))
	switch mode {
	case "url", "file", "inline":
		return mode
	}

	if strings.TrimSpace(req.Restore.BackupPayload) != "" {
		return "inline"
	}
	if strings.TrimSpace(req.Restore.BackupFile) != "" {
		return "file"
	}
	if strings.TrimSpace(req.Restore.BackupURL) != "" {
		return "url"
	}

	return ""
}

func (req SetupRequest) effectiveRestoreImportMode() string {
	mode := strings.ToLower(strings.TrimSpace(req.Restore.ImportMode))
	if mode == "skip_existing" {
		return "skip_existing"
	}

	if mode == "report_only" {
		return "report_only"
	}

	return "overwrite"
}

func (req SetupRequest) effectiveRestoreKeyMaterial() string {
	if value := strings.TrimSpace(req.Restore.KeyMaterial); value != "" {
		return value
	}

	return normalizeWhitespace(strings.ToLower(strings.TrimSpace(req.Restore.RecoveryPhrase)))
}

func (req SetupRequest) effectiveCloudflareKMSAPIToken() string {
	if value := strings.TrimSpace(req.CloudflareKMS.APIToken); value != "" {
		return value
	}

	return strings.TrimSpace(req.CloudflareAPIToken)
}

func (req SetupRequest) normalizedIntegrations() []IntegrationConfig {
	if len(req.Integrations) > 0 {
		seen := make(map[string]struct{}, len(req.Integrations))
		integrations := make([]IntegrationConfig, 0, len(req.Integrations))
		for _, item := range req.Integrations {
			key := strings.ToLower(strings.TrimSpace(item.Key))
			if key == "" {
				continue
			}
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			fields := make(map[string]string, len(item.Fields))
			for fieldKey, fieldValue := range item.Fields {
				fields[strings.ToLower(strings.TrimSpace(fieldKey))] = strings.TrimSpace(fieldValue)
			}
			integrations = append(integrations, IntegrationConfig{
				Key:     key,
				Enabled: item.Enabled,
				Fields:  fields,
			})
		}
		return integrations
	}

	legacy := make([]IntegrationConfig, 0, 2)
	if req.TelegramEnabled || strings.TrimSpace(req.TelegramBotToken) != "" || strings.TrimSpace(req.TelegramAdminID) != "" {
		legacy = append(legacy, IntegrationConfig{
			Key:     "telegram",
			Enabled: req.TelegramEnabled || strings.TrimSpace(req.TelegramBotToken) != "" || strings.TrimSpace(req.TelegramAdminID) != "",
			Fields: map[string]string{
				"telegram_bot_token":     strings.TrimSpace(req.TelegramBotToken),
				"telegram_admin_chat_id": strings.TrimSpace(req.TelegramAdminID),
			},
		})
	}
	if req.DiscordEnabled || strings.TrimSpace(req.DiscordBotToken) != "" || strings.TrimSpace(req.DiscordAdminID) != "" {
		legacy = append(legacy, IntegrationConfig{
			Key:     "discord_notifications",
			Enabled: req.DiscordEnabled || strings.TrimSpace(req.DiscordBotToken) != "" || strings.TrimSpace(req.DiscordAdminID) != "",
			Fields: map[string]string{
				"discord_bot_token": strings.TrimSpace(req.DiscordBotToken),
				"discord_admin_id":  strings.TrimSpace(req.DiscordAdminID),
			},
		})
	}

	return legacy
}

func (req SetupRequest) hasPanelRuntimeConfiguration() bool {
	return req.SecurityEntrance.Enabled || len(req.normalizedIntegrations()) > 0
}

// [Extracted to steps_system.go: detectPlatformProfile, resolveAgentBinaryURL, resolvePanelReleaseURL]
// [Extracted to validators.go: validateSecurityEntranceConfig]

func normalizeDomain(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("domain_required")
	}

	parseTarget := trimmed
	if !strings.Contains(parseTarget, "://") {
		parseTarget = "https://" + parseTarget
	}

	parsed, err := url.Parse(parseTarget)
	if err != nil {
		return "", fmt.Errorf("domain_invalid:%w", err)
	}

	host := strings.TrimSpace(parsed.Hostname())
	if host == "" {
		return "", fmt.Errorf("domain_invalid:host_missing")
	}

	return host, nil
}

func (r *Runner) buildInstallSteps(request SetupRequest, domain string, platform platformProfile) []Step {
	steps := []Step{
		{
			Name: "Очистка кэша APT и удаление несовместимых репозиториев",
			Run: func(ctx context.Context, _ SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, "rm -f /etc/apt/sources.list.d/ondrej*.list /etc/apt/sources.list.d/sury-php.list /etc/apt/sources.list.d/mariadb*.list 2>/dev/null; apt-get update -qq 2>/dev/null || apt-get update -o Acquire::AllowInsecureRepositories=true -o Acquire::AllowDowngradeToInsecureRepositories=true || true")
			},
		},
		{
			Name: "Системные зависимости",
			Run: func(ctx context.Context, _ SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, systemDependenciesCommand())
			},
		},
		{
			Name: "Репозитории PostgreSQL (PGDG)",
			Run: func(ctx context.Context, _ SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, repositoriesCommand(platform))
			},
		},
		{
			Name: "Установка стека Nginx и PostgreSQL",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, stackInstallCommandForDB(req.effectiveDBMode()))
			},
		},
		{
			Name: "Настройка PostgreSQL (роли и БД)",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, postgresConfigurationCommand(req))
			},
		},
		{
			Name: "Установка и настройка сервисов (PostgreSQL, Nginx, Fail2Ban, UFW)",
			Run: func(ctx context.Context, _ SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, servicesSetupCommand())
			},
		},
		{
			Name: "Установка novus-agent",
			Run: func(ctx context.Context, _ SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, agentInstallCommand(runner.agentBinaryURL))
			},
		},
		{
			Name: "Конфигурация Nginx и SSL",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, nginxAndSSLCommand(req, domain, req.AdminEmail))
			},
			Rollback: func(_ context.Context, _ SetupRequest, runner *Runner) error {
				return runner.removeInstallerArtifacts(nginxSiteEnabledPath, nginxSitePath)
			},
		},
		{
			Name: "Развертывание кода Панели",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				// Resolve PAT one final time from ALL sources before deploying.
				pat := strings.TrimSpace(req.GitHubPAT)
				if pat == "" {
					pat = strings.TrimSpace(os.Getenv(panelGithubPATEnv))
				}
				if pat == "" {
					// Try integrations as last resort.
					for _, integration := range req.normalizedIntegrations() {
						if integration.Key == "github_cli" && integration.Enabled {
							pat = strings.TrimSpace(integration.Fields["github_pat"])
							break
						}
					}
				}
				req.GitHubPAT = pat

				panelURL := strings.TrimSpace(runner.panelReleaseURL)
				if strings.TrimSpace(panelURL) == "" {
					return fmt.Errorf("panel_release_url_missing: set NOVUS_INSTALLER_PANEL_RELEASE_URL")
				}
				return runner.runPTYCommand(ctx, panelDeploymentCommand(panelURL, req.GitHubPAT))
			},
		},
		{
			Name: "Миграции PostgreSQL",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, postgresMigrationsCommand(req))
			},
		},
		{
			Name: "Генерация секретов, master.sealed и env",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				return runner.generatePanelEnvironment(ctx, req, domain)
			},
		},
		{
			Name: "Настройка и запуск systemd (novus-id, novus-panel)",
			Run: func(ctx context.Context, _ SetupRequest, runner *Runner) error {
				return runner.runPTYCommand(ctx, systemdSetupCommand())
			},
		},
		{
			Name: "Проверка здоровья панели (/api/health)",
			Run: func(ctx context.Context, _ SetupRequest, runner *Runner) error {
				return runner.runSystemHealthCheck(ctx, domain)
			},
		},
	}

	steps = append(steps, Step{
		Name: "Настройка локального узла (Agent Node Bootstrap)",
		Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
			domain, _ := normalizeDomain(req.Domain)
			scheme := "https://"
			if req.SSLMode == "none" {
				scheme = "http://"
			}
			fullURL := scheme + domain
			var agentUUID string
			if err := runner.runLocalAction(ctx, "pair local agent, write novus-agent.env and agent.yaml", func() error {
				panelUUID := readEnvKeyFromFile(panelSecretsEnvPath, "NOVUS_PANEL_UUID")
				sharedSecret := readEnvKeyFromFile(panelSecretsEnvPath, "NOVUS_AGENT_SHARED_SECRET")
				if panelUUID == "" || sharedSecret == "" {
					return fmt.Errorf("agent_bootstrap_missing_panel_binding")
				}
				agentUUID = newUUIDv7()
				stateKeyBytes := make([]byte, 32)
				_, _ = rand.Read(stateKeyBytes)
				stateKey := hex.EncodeToString(stateKeyBytes)

				agentStateYAML, err := encodeAgentStateYAML(agentUUID, panelUUID, sharedSecret, stateKey)
				if err != nil {
					return err
				}
				if err := ensureOwnedDirectory(manifestDir, 0o755, 0, 0); err != nil {
					return err
				}
				if err := writeOwnedFile("/etc/novus/agent.yaml", agentStateYAML, 0o600, 0, 0); err != nil {
					return err
				}
				envBody := strings.Join([]string{
					"NOVUS_AGENT_GRPC_LISTEN=127.0.0.1:9443",
					"NOVUS_AGENT_TLS_CERT=/etc/novus/tls/agent.crt",
					"NOVUS_AGENT_TLS_KEY=/etc/novus/tls/agent.key",
					"NOVUS_AGENT_TLS_AUTOGEN_DIR=/etc/novus/tls",
					"NOVUS_AGENT_GRPC_CLIENT_CA=/etc/novus/tls/ca.crt",
					"NOVUS_AGENT_DOCKER_SOCKET=/var/run/docker.sock",
					"NOVUS_AGENT_STATE_FILE=/etc/novus/agent.yaml",
					"NOVUS_AGENT_STATE_ENCRYPTION_KEY=" + stateKey,
					"NOVUS_AGENT_PANEL_URL=" + quoteEnvValue(fullURL),
					"NOVUS_AGENT_SHARED_SECRET=" + quoteEnvValue(sharedSecret),
					"NOVUS_AGENT_RESOURCE_PROFILE=\"standard\"",
					"NOVUS_AGENT_VFS_POLICY_MODE=\"scoped_runtime\"",
				}, "\n") + "\n"
				if err := writeOwnedFile("/etc/novus/novus-agent.env", []byte(envBody), 0o600, 0, 0); err != nil {
					return err
				}
				return upsertEnvLine(panelSecretsEnvPath, "NOVUS_LOCAL_AGENT_ID", agentUUID)
			}); err != nil {
				return err
			}

			serviceScript := renderGoAgentSystemdUnit()
			applyProfileCommand := strings.Replace(
				renderAgentResourceProfileApplyCommand(),
				"__DROPIN_STANDARD__",
				renderAgentResourceProfileDropIn("standard"),
				1,
			)
			applyProfileCommand = strings.Replace(
				applyProfileCommand,
				"__DROPIN_TINY__",
				renderAgentResourceProfileDropIn("tiny"),
				1,
			)
			applyProfileCommand = strings.Replace(
				applyProfileCommand,
				"__DROPIN_PERFORMANCE__",
				renderAgentResourceProfileDropIn("performance"),
				1,
			)
			if err := runner.runPTYCommand(
				ctx,
				"cat << 'EOF' > /etc/systemd/system/novus-agent.service\n"+serviceScript+"\nEOF\n"+applyProfileCommand+"\nsystemctl daemon-reload && systemctl enable --now novus-agent",
			); err != nil {
				return err
			}

			if !runner.dryRun {
				osDB, _, _ := req.effectiveDBNames()
				hostname, _ := os.Hostname()
				publicIP := detectExternalIPForNode()
				sharedSecret := readEnvKeyFromFile(panelSecretsEnvPath, "NOVUS_AGENT_SHARED_SECRET")
				nodeSQL := bootstrapLocalNodeSQL(agentUUID, hostname, publicIP, sharedSecret)
				var nodeCmd string
				if req.effectiveDBMode() == "external" {
					nodeCmd = fmt.Sprintf("psql -v ON_ERROR_STOP=1 --dbname=%s -c %s", shellQuote(buildPostgresDSN(req, osDB)), shellQuote(nodeSQL))
				} else {
					nodeCmd = fmt.Sprintf("sudo -u postgres psql -v ON_ERROR_STOP=1 -d %s -c %s", shellQuote(osDB), shellQuote(nodeSQL))
				}
				if err := runner.runPTYCommand(ctx, nodeCmd); err != nil {
					return err
				}
				sealCmd := "sudo -u novus bash -c 'set -a; source " + panelSecretsEnvPath + "; set +a; /usr/local/bin/novus-panel seal-node-grpc-secrets --apply && /usr/local/bin/novus-panel seed-ref-options || true'"
				if err := runner.runPTYCommand(ctx, sealCmd); err != nil {
					return err
				}
			}
			return nil
		},
	})

	steps = append(steps, Step{
		Name: "Создание администратора NOVUS-ID",
		Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
			if runner.dryRun {
				return runner.runLocalAction(ctx, "seed initial NID-0000000 (global_admin) user in novus_id", func() error { return nil })
			}
			passwordHash, err := hashAdminPassword(req.AdminPassword)
			if err != nil {
				return err
			}
			_, idDB, _ := req.effectiveDBNames()
			adminSQL := bootstrapAdminSQL(req, deriveBootstrapAdminNID(), passwordHash)
			var cmd string
			if req.effectiveDBMode() == "external" {
				cmd = fmt.Sprintf("psql -v ON_ERROR_STOP=1 --dbname=%s -c %s", shellQuote(buildPostgresDSN(req, idDB)), shellQuote(adminSQL))
			} else {
				cmd = fmt.Sprintf("sudo -u postgres psql -v ON_ERROR_STOP=1 -d %s -c %s", shellQuote(idDB), shellQuote(adminSQL))
			}
			if err := runner.runPTYCommand(ctx, cmd); err != nil {
				return err
			}
			return runner.runPTYCommand(ctx, "systemctl restart novus-panel")
		},
	})

	if request.effectiveInstallMode() == "restore" {
		steps = append(steps, Step{
			Name: "Восстановление конфигурации панели",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				return runner.applyRestoreBundle(ctx, req)
			},
		})
	}

	if request.hasPanelRuntimeConfiguration() {
		steps = append(steps, Step{
			Name: "Настройка Security Entrance и интеграций",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				return runner.applyPanelConfiguration(ctx, req)
			},
		})
	}

	if request.effectiveMasterKeyBackend() == "tier2_cloudflare_zero_disk_kms" {
		steps = append(steps, Step{
			Name: "Развёртывание Cloudflare KMS",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				return runner.deployCloudflareKMS(ctx, req)
			},
		})
	}

	steps = append(steps, Step{
		Name: "Удаление setup-артефактов панели",
		Run: func(ctx context.Context, _ SetupRequest, runner *Runner) error {
			return runner.runPTYCommand(ctx, panelSetupStripCommand())
		},
	})

	steps = append(steps,
		Step{
			Name: "Canonical Bootstrap Manifest",
			Run: func(ctx context.Context, req SetupRequest, runner *Runner) error {
				return runner.writeBootstrapManifest(ctx, req, domain)
			},
			Rollback: func(_ context.Context, _ SetupRequest, runner *Runner) error {
				return runner.removeInstallerArtifacts(manifestPath)
			},
		},
	)

	return steps
}

func (r *Runner) runPTYCommand(ctx context.Context, command string) error {
	if r.dryRun {
		r.writeLine(fmt.Sprintf("\x1b[33m[DRY-RUN] Would execute command\x1b[0m\r\n"))
		return sleepContext(ctx, r.dryRunDelay)
	}

	cmd := exec.CommandContext(ctx, "bash", "-lc", command)
	cmd.Env = append(os.Environ(),
		"DEBIAN_FRONTEND=noninteractive",
		"LC_ALL=C.UTF-8",
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"FORCE_COLOR=1",
		"COLUMNS=120",
		"LINES=40",
	)

	ptmx, err := pty.Start(cmd)
	if err != nil {
		return fmt.Errorf("pty_start_failed:%s: %w", command, err)
	}

	copyDone := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(r.output, ptmx)
		copyDone <- copyErr
	}()

	waitErr := cmd.Wait()
	_ = ptmx.Close()
	copyErr := <-copyDone

	if ignorePTYReadError(copyErr) {
		copyErr = nil
	}

	truncate := func(s string) string {
		if len(s) > 150 {
			return s[:147] + "..."
		}
		return s
	}

	if waitErr != nil {
		return fmt.Errorf("command_failed:%s: %w", truncate(command), waitErr)
	}
	if copyErr != nil {
		return fmt.Errorf("pty_stream_failed:%s: %w", truncate(command), copyErr)
	}

	return nil
}

func (r *Runner) runLocalAction(ctx context.Context, description string, action func() error) error {
	if r.dryRun {
		r.writeLine(fmt.Sprintf("\x1b[33m[DRY-RUN] Would execute local action: %s\x1b[0m\r\n", description))
		return sleepContext(ctx, r.dryRunDelay)
	}

	r.writeLine(fmt.Sprintf("\x1b[36m➜\x1b[0m \x1b[32m%s\x1b[0m\r\n", description))
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := action(); err != nil {
		return fmt.Errorf("action_failed:%s: %w", description, err)
	}

	return nil
}

func (r *Runner) emitStatus(message StatusMessage) {
	if err := r.output.EmitStatus(message); err != nil {
		log.Printf("novus-installer status emit failed: %v", err)
	}
}

func (r *Runner) writeLine(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	_, _ = io.WriteString(r.output, line)
}

// [Extracted to steps_system.go]

// [Extracted to steps_system.go: stackInstallCommand, mariaDBConfigurationCommand,
// agentInstallCommand, servicesSetupCommand, cronSetupCommand, detectPlatformProfile,
// resolveAgentBinaryURL, resolvePanelReleaseURL]

func nginxAndSSLCommand(req SetupRequest, domain string, email string) string {
	commands := []string{
		"mkdir -p " + shellQuote(panelPublicRoot),
	}

	effectiveSSLMode := req.effectiveSSLMode()
	if isIPAddressHost(domain) && effectiveSSLMode != "custom" {
		effectiveSSLMode = "none"
	}

	switch effectiveSSLMode {
	case "cloudflare":
		commands = append(commands,
			writeFileCommand(nginxSitePath, renderNginxVHost(domain)),
			"ln -sf "+shellQuote(nginxSitePath)+" "+shellQuote(nginxSiteEnabledPath),
			"rm -f /etc/nginx/sites-enabled/default",
			"nginx -t",
			"systemctl reload nginx || systemctl restart nginx",
			"install -d -m 0700 "+shellQuote("/root/.secrets/certbot"),
			writeFileCommand(cloudflareCredsPath, "dns_cloudflare_api_token = "+strings.TrimSpace(req.CloudflareAPIToken)+"\n"),
			"chmod 600 "+shellQuote(cloudflareCredsPath),
			"certbot certonly --dns-cloudflare --dns-cloudflare-credentials "+shellQuote(cloudflareCredsPath)+" -d "+shellQuote(domain)+" -d "+shellQuote("id."+domain)+" -m "+shellQuote(strings.TrimSpace(email))+" --non-interactive --agree-tos",
			writeFileCommand(nginxSitePath, renderNginxTLSVHost(domain, letsEncryptFullchainPath(domain), letsEncryptPrivkeyPath(domain))),
			"nginx -t",
			"systemctl reload nginx || systemctl restart nginx",
		)
	case "custom":
		certPath := customCertificatePath(domain)
		keyPath := customPrivateKeyPath(domain)
		commands = append(commands,
			"install -d -m 0700 "+shellQuote(sslAssetDir),
			writeFileCommand(certPath, strings.TrimSpace(req.CustomCertificate)+"\n"),
			writeFileCommand(keyPath, strings.TrimSpace(req.CustomPrivateKey)+"\n"),
			"chmod 600 "+shellQuote(certPath)+" "+shellQuote(keyPath),
			writeFileCommand(nginxSitePath, renderNginxTLSVHost(domain, certPath, keyPath)),
			"ln -sf "+shellQuote(nginxSitePath)+" "+shellQuote(nginxSiteEnabledPath),
			"rm -f /etc/nginx/sites-enabled/default",
			"nginx -t",
			"systemctl reload nginx || systemctl restart nginx",
		)
	default:
		commands = append(commands,
			writeFileCommand(nginxSitePath, renderNginxVHost(domain)),
			"ln -sf "+shellQuote(nginxSitePath)+" "+shellQuote(nginxSiteEnabledPath),
			"rm -f /etc/nginx/sites-enabled/default",
			"nginx -t",
			"systemctl reload nginx || systemctl restart nginx",
		)
		if effectiveSSLMode == "letsencrypt" {
			commands = append(commands, "certbot --nginx -d "+shellQuote(domain)+" -d "+shellQuote("id."+domain)+" -m "+shellQuote(strings.TrimSpace(email))+" --non-interactive --agree-tos")
		}
	}

	return strings.Join(commands, " && ")
}

func isIPAddressHost(host string) bool {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return false
	}

	if strings.Contains(trimmed, "://") {
		parsed, err := url.Parse(trimmed)
		if err == nil {
			trimmed = parsed.Hostname()
		}
	}

	trimmed = strings.TrimPrefix(strings.TrimSuffix(trimmed, "]"), "[")
	return net.ParseIP(trimmed) != nil
}

func buildFinishURL(domain string, sslMode string) string {
	scheme := "https"
	if isIPAddressHost(domain) && strings.TrimSpace(sslMode) != "custom" {
		scheme = "http"
	}

	return scheme + "://" + domain
}

func panelDeploymentCommand(panelReleaseURL string, githubPAT string) string {
	pat := strings.TrimSpace(githubPAT)
	if pat == "" {
		pat = strings.TrimSpace(os.Getenv(panelGithubPATEnv))
	}

	curlCmd := "curl -fL --retry 3 --connect-timeout 15 " + shellQuote(panelReleaseURL) + " -o " + shellQuote(panelArchivePath)
	if pat != "" && strings.Contains(panelReleaseURL, "api.github.com") {
		curlCmd = "curl -fL --retry 3 --connect-timeout 15 -H " +
			shellQuote("Authorization: token "+pat) + " " +
			shellQuote(panelReleaseURL) + " -o " + shellQuote(panelArchivePath)
	}

	return strings.Join([]string{
		"install -d -m 0755 " + shellQuote(goDeployRoot),
		"install -d -m 0700 -o novus -g novus " + shellQuote(panelInstallRoot),
		"install -d -m 0755 /www/sites /var/lib/novus/volumes/games /var/lib/novus/volumes/service /var/lib/novus/volumes/web",
		curlCmd,
		"[ -s " + shellQuote(panelArchivePath) + " ]",
		"test \"$(stat -c%s " + shellQuote(panelArchivePath) + ")\" -ge " + strconv.FormatInt(minPanelArchiveBytes, 10),
		"tar -tzf " + shellQuote(panelArchivePath) + " >/dev/null",
		"rm -rf /tmp/novus_panel_extract && mkdir -p /tmp/novus_panel_extract",
		"tar -C /tmp/novus_panel_extract -xzf " + shellQuote(panelArchivePath),
		"install -m 0755 /tmp/novus_panel_extract/bin/novus-panel /usr/local/bin/novus-panel",
		"install -m 0755 /tmp/novus_panel_extract/bin/novus-id /usr/local/bin/novus-id",
		"cp -a /tmp/novus_panel_extract/deploy /tmp/novus_panel_extract/database " + shellQuote(goDeployRoot) + "/",
		"rm -rf /tmp/novus_panel_extract " + shellQuote(panelArchivePath),
	}, " && ")
}

func panelBridgeCommand() string {
	return postgresMigrationsCommand(SetupRequest{})
}

func panelSetupStripCommand() string {
	return strings.Join([]string{
		"rm -rf " + shellQuote(panelArchivePath) + " /tmp/novus_panel_extract /tmp/novus_pg_setup.sql",
		"chmod 0755 /usr/local/bin/novus-panel /usr/local/bin/novus-id 2>/dev/null || true",
	}, " && ")
}

func (r *Runner) generatePanelEnvironment(ctx context.Context, req SetupRequest, domain string) error {
	masterKey, err := resolveInstallerMasterKey(req)
	if err != nil {
		return err
	}
	sharedSecret, err := resolveCloudflareSharedSecret(req)
	if err != nil {
		return err
	}
	moduleRegistryPublicKeysPayload, err := renderModuleRegistryPublicKeysFile()
	if err != nil {
		return err
	}
	appURL := buildFinishURL(domain, req.effectiveSSLMode())
	panelEnvContents := renderPanelEnvironment(req, appURL, "", masterKey, sharedSecret)
	idEnvContents := renderGoIDEnvironmentWithDB(req, domain)
	description := "generate Go panel/id env, master.sealed, node.kek, and RSA-2048 signing key"

	return r.runLocalAction(ctx, description, func() error {
		novusUID, novusGID, err := lookupUserIDs("novus")
		if err != nil {
			return err
		}
		idUID, idGID, err := lookupUserIDs("novus_id")
		if err != nil {
			return err
		}
		if err := ensureOwnedDirectory(manifestDir, 0o755, 0, 0); err != nil {
			return err
		}
		if err := ensureOwnedDirectory(panelInstallRoot, 0o700, novusUID, novusGID); err != nil {
			return err
		}
		if err := ensureOwnedDirectory(panelSecretsDir, 0o750, 0, novusGID); err != nil {
			return err
		}
		if err := ensureOwnedDirectory(filepath.Dir(panelNodeKEKPath), 0o700, novusUID, novusGID); err != nil {
			return err
		}
		if err := ensureOwnedDirectory(filepath.Dir(idSignerKeyPath), 0o700, idUID, idGID); err != nil {
			return err
		}

		// Seal master.sealed in NOVUS_HYBRID_AUTO_UNSEAL_V1 format expected by novus-panel.
		masterKeyBytes, err := resolveMasterKeyBytes(masterKey)
		if err != nil {
			return err
		}
		fingerprint, err := hybridHardwareFingerprint()
		if err != nil {
			return fmt.Errorf("master_key_fingerprint_failed:%w", err)
		}
		sealedPayload, err := encodeHybridSealedMasterKey(masterKeyBytes, fingerprint)
		if err != nil {
			return err
		}
		if err := writeOwnedFile(masterSealedPath, sealedPayload, 0o640, 0, novusGID); err != nil {
			return err
		}
		if err := writeOwnedFile(pendingMasterKeyPath, []byte{}, 0o600, 0, 0); err != nil {
			return err
		}
		if err := writeOwnedFile(moduleRegistryPublicKeysPath, moduleRegistryPublicKeysPayload, 0o640, 0, novusGID); err != nil {
			return err
		}
		if err := writeOwnedFile(panelSecretsEnvPath, []byte(panelEnvContents), 0o640, 0, novusGID); err != nil {
			return err
		}
		if err := writeOwnedFile(idSecretsEnvPath, []byte(idEnvContents), 0o640, 0, idGID); err != nil {
			return err
		}
		if sharedSecret != "" {
			if err := writeOwnedFile(cloudflareSharedSecret, []byte(sharedSecret+"\n"), 0o600, 0, novusGID); err != nil {
				return err
			}
		}

		// Generate internal mTLS CA + agent server cert + panel client cert required by novus-panel --production.
		if err := ensureInternalMTLS("/etc/novus/tls", novusGID); err != nil {
			return fmt.Errorf("internal_mtls_generate_failed:%w", err)
		}

		// Generate node KEK (32 random bytes, base64) if not already present.
		if _, statErr := os.Stat(panelNodeKEKPath); errors.Is(statErr, os.ErrNotExist) {
			kek := make([]byte, 32)
			if _, err := rand.Read(kek); err != nil {
				return fmt.Errorf("node_kek_generate_failed:%w", err)
			}
			if err := writeOwnedFile(panelNodeKEKPath, []byte(base64.StdEncoding.EncodeToString(kek)+"\n"), 0o600, novusUID, novusGID); err != nil {
				return err
			}
		}

		// Generate RSA-2048 PKCS#8 OIDC signer key required by novus-id if not already present.
		if _, statErr := os.Stat(idSignerKeyPath); errors.Is(statErr, os.ErrNotExist) {
			pemBytes, err := generateRSASignerKeyPEM()
			if err != nil {
				return err
			}
			if err := writeOwnedFile(idSignerKeyPath, pemBytes, 0o600, idUID, idGID); err != nil {
				return err
			}
		}

		return nil
	})
}

func (r *Runner) writeBootstrapManifest(ctx context.Context, req SetupRequest, domain string) error {
	dbTarget := "localhost"
	if req.effectiveDBMode() == "external" {
		dbTarget = net.JoinHostPort(strings.TrimSpace(req.DBHost), strconv.Itoa(req.effectiveDBPort()))
	}
	manifest := bootstrapManifest{
		SchemaVersion:    "1.1",
		InstallMode:      req.effectiveInstallMode(),
		PanelVersion:     "latest",
		Timestamp:        time.Now().UTC().Format(time.RFC3339),
		DBTarget:         dbTarget,
		TargetDomain:     domain,
		SSLMode:          req.effectiveSSLMode(),
		MasterKeyBackend: req.effectiveMasterKeyBackend(),
		RestoreSource:    req.effectiveRestoreSourceType(),
	}
	payload, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("manifest_json_encode_failed:%w", err)
	}
	payload = append(payload, '\n')

	return r.runLocalAction(ctx, "write "+manifestPath, func() error {
		if err := os.MkdirAll(manifestDir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(manifestPath, payload, 0o600); err != nil {
			return err
		}
		return os.Chmod(manifestPath, 0o600)
	})
}

func (r *Runner) applyRestoreBundle(ctx context.Context, req SetupRequest) error {
	if req.effectiveInstallMode() != "restore" {
		return nil
	}

	payload, err := resolveRestorePayload(req)
	if err != nil {
		return err
	}

	config := map[string]string{
		"payload":      payload,
		"passphrase":   req.effectiveRestoreKeyMaterial(),
		"import_mode":  req.effectiveRestoreImportMode(),
		"source_type":  req.effectiveRestoreSourceType(),
		"source_label": restoreSourceLabel(req),
	}

	script := `<?php
declare(strict_types=1);

chdir('/www/panel');
require '/www/panel/bootstrap/app.php';

$raw = @file_get_contents($argv[1] ?? '');
$input = json_decode((string) $raw, true);
if (!is_array($input)) {
	fwrite(STDERR, "restore_payload_invalid\n");
	exit(1);
}

$payload = trim((string) ($input['payload'] ?? ''));
$passphrase = trim((string) ($input['passphrase'] ?? ''));
$mode = trim((string) ($input['import_mode'] ?? 'overwrite'));
if ($payload === '' || $passphrase === '') {
	fwrite(STDERR, "restore_arguments_missing\n");
	exit(1);
}

$previewMode = $mode;
if ($previewMode === 'report_only') {
	$previewMode = 'overwrite';
}

$extract = static function (string $rawPayload): string {
	$rawPayload = trim($rawPayload);
	if ($rawPayload === '') {
		throw new RuntimeException('restore_payload_empty');
	}

	$decoded = json_decode($rawPayload, true);
	if (is_array($decoded)) {
		$isEnvelope = ($decoded['v'] ?? null) === 1
			&& isset($decoded['salt'])
			&& isset($decoded['iv'])
			&& isset($decoded['tag'])
			&& isset($decoded['ct']);
		if ($isEnvelope) {
			return $rawPayload;
		}

		$candidate = $decoded['settings_payload'] ?? null;
		if (is_string($candidate) && trim($candidate) !== '') {
			return trim($candidate);
		}

		$candidateEnvelope = $decoded['settings_envelope'] ?? null;
		if (is_array($candidateEnvelope)) {
			$json = json_encode($candidateEnvelope, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
			if ($json !== false) {
				return $json;
			}
		}
	}

	throw new RuntimeException('restore_bundle_unsupported');
};

try {
	$envelope = $extract($payload);
	$container = app();
	$settings = $container->resolve(\App\Services\Settings\SettingsService::class);
	$preview = $settings->previewImportAll($envelope, $passphrase, $previewMode);
	fwrite(STDOUT, json_encode(['preview' => $preview], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . PHP_EOL);
	if (($preview['ok'] ?? false) !== true) {
		throw new RuntimeException('restore_preview_failed:' . (string) ($preview['error'] ?? 'unknown'));
	}
	if ($mode === 'report_only') {
		fwrite(STDOUT, json_encode(['import' => ['ok' => true, 'skipped' => true, 'reason' => 'report_only']], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . PHP_EOL);
		exit(0);
	}
	$result = $settings->importAll($envelope, $passphrase, $mode);
	fwrite(STDOUT, json_encode(['import' => $result], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . PHP_EOL);
	if (($result['ok'] ?? false) !== true) {
		throw new RuntimeException('restore_import_failed:' . (string) ($result['error'] ?? 'unknown'));
	}
} catch (Throwable $e) {
	fwrite(STDERR, $e->getMessage() . PHP_EOL);
	exit(1);
}
`

	return r.runPanelBootstrapJSONTask(ctx, "restore panel settings bundle", config, script)
}

func (r *Runner) applyPanelConfiguration(ctx context.Context, req SetupRequest) error {
	if !req.hasPanelRuntimeConfiguration() {
		return nil
	}

	config := map[string]any{
		"security_entrance": map[string]any{
			"enabled":        req.SecurityEntrance.Enabled,
			"path":           strings.Trim(req.SecurityEntrance.Path, " /"),
			"port":           req.SecurityEntrance.Port,
			"window_seconds": req.SecurityEntrance.WindowSeconds,
			"max_attempts":   req.SecurityEntrance.MaxAttempts,
			"block_seconds":  req.SecurityEntrance.BlockSeconds,
		},
		"integrations": req.normalizedIntegrations(),
	}

	script := `<?php
declare(strict_types=1);

chdir('/www/panel');
require '/www/panel/bootstrap/app.php';

try {
	$raw = @file_get_contents($argv[1] ?? '');
	$input = json_decode((string) $raw, true);
	if (!is_array($input)) {
		fwrite(STDERR, "panel_configuration_payload_invalid\n");
		exit(1);
	}

	$container = app();
	$settings = $container->resolve(\App\Services\Settings\SettingsService::class);

	$set = static function ($result, string $field): void {
		if (!is_array($result) || (($result['ok'] ?? false) !== true && !array_key_exists('created', $result))) {
			$message = is_array($result) ? (string) ($result['error'] ?? 'unknown') : 'unknown';
			throw new RuntimeException('panel_setting_save_failed:' . $field . ':' . $message);
		}
	};
	$securityEntrance = is_array($input['security_entrance'] ?? null) ? $input['security_entrance'] : [];
	if (($securityEntrance['enabled'] ?? false) === true) {
		$service = $container->resolve(\App\Services\Security\SecurityEntranceService::class);
		$saved = $service->save([
			'path' => (string) ($securityEntrance['path'] ?? ''),
			'port' => (int) ($securityEntrance['port'] ?? 0),
			'window_seconds' => (int) ($securityEntrance['window_seconds'] ?? 300),
			'max_attempts' => (int) ($securityEntrance['max_attempts'] ?? 8),
			'block_seconds' => (int) ($securityEntrance['block_seconds'] ?? 900),
		]);
		fwrite(STDOUT, json_encode(['security_entrance' => $saved], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . PHP_EOL);
	}

	$providers = is_array($input['integrations'] ?? null) ? $input['integrations'] : [];
	$providerService = $container->resolve(\App\Services\Integrations\IntegrationProviderService::class);
	foreach ($providers as $provider) {
		if (!is_array($provider) || (($provider['enabled'] ?? false) !== true)) {
			continue;
		}
		$key = strtolower(trim((string) ($provider['key'] ?? '')));
		$fields = is_array($provider['fields'] ?? null) ? $provider['fields'] : [];

		if ($key === 'discord_notifications') {
			$set($settings->set('integrations', 'discord_bot_token', (string) ($fields['discord_bot_token'] ?? ''), true, 'Installer-managed Discord bot token.'), 'discord_bot_token');
			$set($settings->set('integrations', 'discord_admin_id', (string) ($fields['discord_admin_id'] ?? ''), false, 'Installer-managed Discord admin/channel id.'), 'discord_admin_id');
			fwrite(STDOUT, json_encode(['integration' => ['provider' => $key, 'saved' => true]], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . PHP_EOL);
			continue;
		}

		$saved = $providerService->saveProvider($key, $fields, ['enabled' => true]);
		if (($saved['ok'] ?? false) !== true) {
			throw new RuntimeException('integration_save_failed:' . $key . ':' . (string) ($saved['error'] ?? 'unknown'));
		}
		fwrite(STDOUT, json_encode(['integration' => $saved], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . PHP_EOL);
	}
} catch (Throwable $e) {
	fwrite(STDERR, $e->getMessage() . PHP_EOL);
	exit(1);
}
`

	return r.runPanelBootstrapJSONTask(ctx, "apply panel settings and integration catalog", config, script)
}

func (r *Runner) deployCloudflareKMS(ctx context.Context, req SetupRequest) error {
	config := map[string]string{
		"api_token":       req.effectiveCloudflareKMSAPIToken(),
		"account_id":      strings.TrimSpace(req.CloudflareKMS.AccountID),
		"script_name":     strings.TrimSpace(req.CloudflareKMS.ScriptName),
		"namespace_title": strings.TrimSpace(req.CloudflareKMS.NamespaceTitle),
		"zone_id":         strings.TrimSpace(req.CloudflareKMS.ZoneID),
		"route_pattern":   strings.TrimSpace(req.CloudflareKMS.RoutePattern),
		"worker_url":      strings.TrimSpace(req.CloudflareKMS.WorkerURL),
		"shared_secret":   strings.TrimSpace(readOptionalFile(cloudflareSharedSecret)),
		"master_key_hex":  strings.TrimSpace(readOptionalFile(masterKeyFilePath)),
	}

	script := `<?php
declare(strict_types=1);

chdir('/www/panel');
require '/www/panel/bootstrap/app.php';

$raw = @file_get_contents($argv[1] ?? '');
$input = json_decode((string) $raw, true);
if (!is_array($input)) {
	fwrite(STDERR, "cloudflare_kms_payload_invalid\n");
	exit(1);
}

try {
	$service = app()->resolve(\App\Services\Security\CloudflareKmsDeployerService::class);
	$result = $service->deploy($input);
	fwrite(STDOUT, json_encode(['cloudflare_kms' => $result], JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES) . PHP_EOL);
} catch (Throwable $e) {
	fwrite(STDERR, $e->getMessage() . PHP_EOL);
	exit(1);
}
`

	return r.runPanelBootstrapJSONTask(ctx, "deploy Cloudflare KMS backend", config, script)
}

func (r *Runner) runPanelBootstrapJSONTask(ctx context.Context, description string, payload any, script string) error {
	if r.dryRun {
		r.writeLine(fmt.Sprintf("\x1b[33m[DRY-RUN] Would execute: %s\x1b[0m\r\n", description))
		return sleepContext(ctx, r.dryRunDelay)
	}

	return r.runLocalAction(ctx, description, func() error {
		encodedPayload, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("panel_task_payload_encode_failed:%w", err)
		}

		// The PHP task runs as www-data via sudo, so the secret-bearing temp
		// files must be readable by that user while staying private to others.
		taskUID, taskGID, err := lookupUserIDs("www-data")
		if err != nil {
			return fmt.Errorf("panel_task_owner_lookup_failed:%w", err)
		}

		phpFile, err := os.CreateTemp("/tmp", "novus-installer-*.php")
		if err != nil {
			return fmt.Errorf("panel_task_php_tempfile_failed:%w", err)
		}
		phpPath := phpFile.Name()
		defer os.Remove(phpPath)
		// Restrict permissions before writing: these files may carry secrets
		// (master key, KMS config) and /tmp is world-readable.
		if err := phpFile.Chmod(0o600); err != nil {
			_ = phpFile.Close()
			return fmt.Errorf("panel_task_php_chmod_failed:%w", err)
		}
		if err := phpFile.Chown(taskUID, taskGID); err != nil {
			_ = phpFile.Close()
			return fmt.Errorf("panel_task_php_chown_failed:%w", err)
		}
		if _, err := phpFile.WriteString(script); err != nil {
			_ = phpFile.Close()
			return fmt.Errorf("panel_task_php_write_failed:%w", err)
		}
		if err := phpFile.Close(); err != nil {
			return fmt.Errorf("panel_task_php_close_failed:%w", err)
		}

		jsonFile, err := os.CreateTemp("/tmp", "novus-installer-*.json")
		if err != nil {
			return fmt.Errorf("panel_task_json_tempfile_failed:%w", err)
		}
		jsonPath := jsonFile.Name()
		defer os.Remove(jsonPath)
		if err := jsonFile.Chmod(0o600); err != nil {
			_ = jsonFile.Close()
			return fmt.Errorf("panel_task_json_chmod_failed:%w", err)
		}
		if err := jsonFile.Chown(taskUID, taskGID); err != nil {
			_ = jsonFile.Close()
			return fmt.Errorf("panel_task_json_chown_failed:%w", err)
		}
		if _, err := jsonFile.Write(encodedPayload); err != nil {
			_ = jsonFile.Close()
			return fmt.Errorf("panel_task_json_write_failed:%w", err)
		}
		if err := jsonFile.Close(); err != nil {
			return fmt.Errorf("panel_task_json_close_failed:%w", err)
		}

		return fmt.Errorf("legacy_php_bootstrap_removed: %s (configure via Go novus-panel env/API)", description)
	})
}

func (r *Runner) runSystemHealthCheck(ctx context.Context, domain string) error {
	description := fmt.Sprintf("http GET %s with Host: %s", localHealthCheckURL, domain)

	return r.runLocalAction(ctx, description, func() error {
		client := &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
		}

		// Retry up to 20s so newly started novus-panel has time to connect to PG and bind :18087.
		var lastErr error
		for attempt := 0; attempt < 20; attempt++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, localHealthCheckURL, nil)
			if err != nil {
				return fmt.Errorf("health_check_request_build_failed:%w", err)
			}
			req.Host = domain

			resp, err := client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
				switch resp.StatusCode {
				case http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusServiceUnavailable:
					lastErr = fmt.Errorf("health_check_failed:status_%d", resp.StatusCode)
				default:
					return nil
				}
			} else if isTimeoutError(err) {
				lastErr = fmt.Errorf("health_check_timeout:%w", err)
			} else {
				lastErr = fmt.Errorf("health_check_request_failed:%w", err)
			}
			if sleepErr := sleepContext(ctx, time.Second); sleepErr != nil {
				return lastErr
			}
		}
		return lastErr
	})
}

func (r *Runner) maybeSelfDestruct() {
	if r.devMode || r.dryRun {
		return
	}

	executablePath, err := os.Executable()
	if err != nil {
		log.Printf("novus-installer self-destruct skipped: executable path unavailable: %v", err)
		return
	}

	if err := os.Remove(executablePath); err != nil {
		log.Printf("novus-installer self-destruct failed: %v", err)
		return
	}

	log.Printf("novus-installer self-destruct removed executable: %s", executablePath)
}

// nginxErrorPagesBlock renders NOVUS-branded static error pages for ANY HTTP
// status code. 404/502/50x have dedicated pages; every other code falls back to
// the universal error.html, into which nginx injects the real status code via
// sub_filter (the page's inline JS then resolves a localized title/description).
// These pages live in panel public/ and are served by nginx even when PHP-FPM is
// down. __CODE__ is the placeholder substituted with $status.
const nginxErrorPagesBlock = `
	# NOVUS OS — branded error pages for any status code.
	error_page 404 /404.html;
	error_page 502 /502.html;
	error_page 500 503 504 /50x.html;
	error_page 400 401 402 403 405 406 407 408 409 410 411 412 413 414 415 416 417 418 421 422 423 424 425 426 428 429 431 451 501 505 506 507 508 510 511 /error.html;

	location = /404.html {
		internal;
		add_header Cache-Control "no-store" always;
	}

	location = /502.html {
		internal;
		add_header Cache-Control "no-store" always;
	}

	location = /50x.html {
		internal;
		add_header Cache-Control "no-store" always;
	}

	location = /error.html {
		internal;
		sub_filter '__CODE__' $status;
		sub_filter_once off;
		add_header Cache-Control "no-store" always;
	}
`

func nginxServerNames(domain string) string {
	return strings.TrimSpace(domain)
}

func renderNginxIdentityHTTPVHost(domain string) string {
	d := strings.TrimSpace(domain)
	if isIPAddressHost(d) {
		return ""
	}
	return fmt.Sprintf(`
server {
	listen 80;
	listen [::]:80;
	server_name id.%s;

	location ^~ /.well-known/acme-challenge/ {
		root %s;
		default_type text/plain;
	}

	location = /health {
		return 404;
	}

	location / {
		proxy_http_version 1.1;
		proxy_set_header Host $http_host;
		proxy_set_header X-Real-IP $remote_addr;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_read_timeout 15s;
		proxy_pass http://%s;
	}
}
`, d, panelPublicRoot, idHTTPAddr)
}

func renderNginxIdentityTLSVHost(domain string, certificatePath string, privateKeyPath string) string {
	d := strings.TrimSpace(domain)
	if isIPAddressHost(d) {
		return ""
	}
	return fmt.Sprintf(`
server {
	listen 80;
	listen [::]:80;
	server_name id.%s;
	return 301 https://$host$request_uri;
}

server {
	listen 443 ssl;
	listen [::]:443 ssl;
	http2 on;
	server_name id.%s;

	ssl_certificate %s;
	ssl_certificate_key %s;

	add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;
	add_header X-Content-Type-Options "nosniff" always;
	add_header X-Robots-Tag "noindex, nofollow" always;

	client_max_body_size 64k;

	location = /health {
		return 404;
	}

	location / {
		proxy_http_version 1.1;
		proxy_set_header Host $http_host;
		proxy_set_header X-Real-IP $remote_addr;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto https;
		proxy_read_timeout 15s;
		proxy_pass http://%s;
	}
}
`, d, d, certificatePath, privateKeyPath, idHTTPAddr)
}

func renderNginxVHost(domain string) string {
	return fmt.Sprintf(`server {
	listen 80;
	listen [::]:80;
	server_name %s;

	client_max_body_size 64m;

	location ^~ /.well-known/acme-challenge/ {
		root %s;
		default_type text/plain;
	}

	location ~ ^/api/nodes/[^/]+/os-lifecycle/(apply|major-upgrade|snapshots) {
		proxy_read_timeout 600s;
		proxy_send_timeout 600s;
		proxy_next_upstream off;
		proxy_set_header Host $http_host;
		proxy_set_header X-Real-IP $remote_addr;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_pass http://%s;
	}

	location / {
		proxy_http_version 1.1;
		proxy_set_header Host $http_host;
		proxy_set_header X-Real-IP $remote_addr;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_set_header Upgrade $http_upgrade;
		proxy_set_header Connection "upgrade";
		proxy_read_timeout 60s;
		proxy_pass http://%s;
	}

	location ~ /\.(?!well-known).* {
		deny all;
	}
%s}%s`,
		nginxServerNames(domain),
		panelPublicRoot,
		panelHTTPAddr,
		panelHTTPAddr,
		nginxErrorPagesBlock,
		renderNginxIdentityHTTPVHost(domain),
	)
}

func renderNginxTLSVHost(domain string, certificatePath string, privateKeyPath string) string {
	return fmt.Sprintf(`server {
	listen 80;
	listen [::]:80;
	server_name %s;
	return 301 https://$host$request_uri;
}

server {
	listen 443 ssl;
	listen [::]:443 ssl;
	http2 on;
	server_name %s;

	ssl_certificate %s;
	ssl_certificate_key %s;

	add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;
	add_header X-Content-Type-Options "nosniff" always;
	add_header X-Frame-Options "SAMEORIGIN" always;

	client_max_body_size 64m;

	location ~ ^/api/nodes/[^/]+/os-lifecycle/(apply|major-upgrade|snapshots) {
		proxy_read_timeout 600s;
		proxy_send_timeout 600s;
		proxy_next_upstream off;
		proxy_set_header Host $http_host;
		proxy_set_header X-Real-IP $remote_addr;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_pass http://%s;
	}

	location / {
		proxy_http_version 1.1;
		proxy_set_header Host $http_host;
		proxy_set_header X-Real-IP $remote_addr;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_set_header Upgrade $http_upgrade;
		proxy_set_header Connection "upgrade";
		proxy_read_timeout 60s;
		proxy_pass http://%s;
	}

	location ~ /\.(?!well-known).* {
		deny all;
	}
%s}%s`,
		nginxServerNames(domain),
		nginxServerNames(domain),
		certificatePath,
		privateKeyPath,
		panelHTTPAddr,
		panelHTTPAddr,
		nginxErrorPagesBlock,
		renderNginxIdentityTLSVHost(domain, certificatePath, privateKeyPath),
	)
}

func letsEncryptFullchainPath(domain string) string {
	return "/etc/letsencrypt/live/" + strings.TrimSpace(domain) + "/fullchain.pem"
}

func letsEncryptPrivkeyPath(domain string) string {
	return "/etc/letsencrypt/live/" + strings.TrimSpace(domain) + "/privkey.pem"
}

func customCertificatePath(domain string) string {
	return sslAssetDir + "/" + strings.TrimSpace(domain) + ".crt"
}

func customPrivateKeyPath(domain string) string {
	return sslAssetDir + "/" + strings.TrimSpace(domain) + ".key"
}

// [Duplicate normalizeDomain removed - canonical in runner.go]

func (req SetupRequest) effectiveDBMode() string {
	switch strings.ToLower(strings.TrimSpace(req.DBMode)) {
	case "", "local":
		return "local"
	default:
		return strings.ToLower(strings.TrimSpace(req.DBMode))
	}
}

func (req SetupRequest) effectiveDBPort() int {
	if req.DBPort <= 0 {
		return 5432
	}
	return req.DBPort
}

func (req SetupRequest) effectiveDBSSLMode() string {
	mode := strings.ToLower(strings.TrimSpace(req.DBSSLMode))
	if mode != "" {
		return mode
	}
	if req.effectiveDBMode() == "external" {
		return "require"
	}
	return "disable"
}

func (req SetupRequest) effectiveDBNames() (string, string, string) {
	osDB := firstNonEmpty(strings.TrimSpace(req.DBOSName), defaultOSDBName)
	idDB := firstNonEmpty(strings.TrimSpace(req.DBIDName), defaultIDDBName)
	sdDB := firstNonEmpty(strings.TrimSpace(req.DBSDName), defaultSDDBName)
	return osDB, idDB, sdDB
}

var pgIdentifierPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,62}$`)

func buildPostgresDSN(req SetupRequest, dbName string) string {
	if req.effectiveDBMode() != "external" {
		return "host=/var/run/postgresql port=5432 dbname=" + dbName + " user=novus"
	}
	u := &url.URL{
		Scheme:   "postgresql",
		User:     url.UserPassword(strings.TrimSpace(req.DBUser), req.DBPanelPassword),
		Host:     net.JoinHostPort(strings.TrimSpace(req.DBHost), strconv.Itoa(req.effectiveDBPort())),
		Path:     "/" + dbName,
		RawQuery: "sslmode=" + url.QueryEscape(req.effectiveDBSSLMode()),
	}
	return u.String()
}

func renderPanelEnvironment(req SetupRequest, appURL string, _ string, _ string, sharedSecret string) string {
	jwtBytes := make([]byte, 32)
	ptyBytes := make([]byte, 32)
	agentSecretBytes := make([]byte, 32)
	_, _ = rand.Read(jwtBytes)
	_, _ = rand.Read(ptyBytes)
	_, _ = rand.Read(agentSecretBytes)
	panelUUID := newUUIDv7()
	osDB, idDB, _ := req.effectiveDBNames()

	lines := []string{
		"NOVUS_PANEL_HTTP_ADDR=" + quoteEnvValue(panelHTTPAddr),
		"NOVUS_PANEL_TRUSTED_PROXY_IP=127.0.0.1",
		"NOVUS_PANEL_ENV_FILE=/dev/null",
		"NOVUS_POSTGRES_DSN=" + quoteEnvValue(buildPostgresDSN(req, osDB)),
		"NOVUS_ID_POSTGRES_DSN=" + quoteEnvValue(buildPostgresDSN(req, idDB)),
		"NOVUS_PTY_ALLOWED_ORIGINS=" + quoteEnvValue(appURL),
		"NOVUS_NODE_SECRET_KEK_FILE=" + quoteEnvValue(panelNodeKEKPath),
		"NOVUS_PANEL_UUID=" + quoteEnvValue(panelUUID),
		"NOVUS_AGENT_SHARED_SECRET=" + quoteEnvValue(hex.EncodeToString(agentSecretBytes)),
		"NOVUS_AGENT_GRPC_ENDPOINT=127.0.0.1:9443",
		"NOVUS_AGENT_TLS_SERVER_NAME=localhost",
		"NOVUS_AGENT_TLS_CA=/etc/novus/tls/ca.crt",
		"NOVUS_PANEL_TLS_CERT=/etc/novus/tls/panel-client.crt",
		"NOVUS_PANEL_TLS_KEY=/etc/novus/tls/panel-client.key",
		"NOVUS_PANEL_JWT_SECRET=" + quoteEnvValue(hex.EncodeToString(jwtBytes)),
		"NOVUS_PTY_TICKET_SECRET=" + quoteEnvValue(hex.EncodeToString(ptyBytes)),
		"NOVUS_LICENSE_ENFORCEMENT=off",
		"NOVUS_SSL_MODE=" + quoteEnvValue(req.effectiveSSLMode()),
		"NOVUS_MASTER_KEY_BACKEND=" + quoteEnvValue(req.effectiveMasterKeyBackend()),
		"MODULE_REGISTRY_URL=" + quoteEnvValue(resolveInstallerModuleRegistryURL()),
		"MODULE_REGISTRY_SIGNATURE_KEYS_FILE=" + quoteEnvValue(moduleRegistryPublicKeysPath),
	}
	if sharedSecret != "" {
		lines = append(lines, "NOVUS_CLOUDFLARE_KMS_SHARED_SECRET_FILE="+quoteEnvValue(cloudflareSharedSecret))
	}
	return strings.Join(lines, "\n") + "\n"
}

func renderGoIDEnvironment(domain string) string {
	return renderGoIDEnvironmentWithDB(SetupRequest{}, domain)
}

func renderGoIDEnvironmentWithDB(req SetupRequest, domain string) string {
	d := strings.TrimSpace(domain)
	issuer := "https://id." + d
	_, idDB, _ := req.effectiveDBNames()
	dsn := "host=/var/run/postgresql port=5432 dbname=" + idDB + " user=" + defaultIdentityDBUser
	if req.effectiveDBMode() == "external" {
		dsn = buildPostgresDSN(req, idDB)
	}
	lines := []string{
		"NOVUS_ID_HTTP_ADDR=" + quoteEnvValue(idHTTPAddr),
		"NOVUS_ID_ISSUER=" + quoteEnvValue(issuer),
		"NOVUS_ID_POSTGRES_DSN=" + quoteEnvValue(dsn),
		"NOVUS_ID_SIGNER_FILE=" + quoteEnvValue(idSignerKeyPath),
		"NOVUS_ID_PORTAL_URL=" + quoteEnvValue("https://"+d+"/ru/account"),
		"NOVUS_ID_PUBLIC_SITE_URL=" + quoteEnvValue("https://"+d),
	}
	return strings.Join(lines, "\n") + "\n"
}

func renderGoAgentEnvironment(panelURL string) string {
	stateKey := make([]byte, 32)
	_, _ = rand.Read(stateKey)
	sharedSecret := ""
	if raw, err := os.ReadFile(panelSecretsEnvPath); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "NOVUS_AGENT_SHARED_SECRET=") {
				sharedSecret = strings.Trim(strings.TrimPrefix(line, "NOVUS_AGENT_SHARED_SECRET="), "\"'")
				break
			}
		}
	}
	return strings.Join([]string{
		"NOVUS_AGENT_GRPC_LISTEN=127.0.0.1:9443",
		"NOVUS_AGENT_TLS_CERT=/etc/novus/tls/agent.crt",
		"NOVUS_AGENT_TLS_KEY=/etc/novus/tls/agent.key",
		"NOVUS_AGENT_TLS_AUTOGEN_DIR=/etc/novus/tls",
		"NOVUS_AGENT_GRPC_CLIENT_CA=/etc/novus/tls/ca.crt",
		"NOVUS_AGENT_DOCKER_SOCKET=/var/run/docker.sock",
		"NOVUS_AGENT_STATE_FILE=/etc/novus/agent.yaml",
		"NOVUS_AGENT_STATE_ENCRYPTION_KEY=" + hex.EncodeToString(stateKey),
		"NOVUS_AGENT_PANEL_URL=" + quoteEnvValue(panelURL),
		"NOVUS_AGENT_SHARED_SECRET=" + quoteEnvValue(sharedSecret),
		"NOVUS_AGENT_RESOURCE_PROFILE=\"standard\"",
		"NOVUS_AGENT_VFS_POLICY_MODE=\"scoped_runtime\"",
	}, "\n") + "\n"
}

func renderGoPanelSystemdUnit() string {
	return `[Unit]
Description=NOVUS Panel
After=network-online.target postgresql.service
Wants=network-online.target postgresql.service

[Service]
Type=simple
User=novus
Group=novus
StateDirectory=novus-panel
StateDirectoryMode=0700
WorkingDirectory=/var/lib/novus-panel
EnvironmentFile=/etc/novus/secrets/novus-panel.env
Environment=NOVUS_PANEL_ENV_FILE=/dev/null
LoadCredential=master.sealed:/etc/novus/secrets/master.sealed
ExecStart=/usr/local/bin/novus-panel --production
Restart=on-failure
RestartSec=5s
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
PrivateDevices=true
ProtectSystem=strict
ProtectHome=true
ProtectControlGroups=true
ProtectKernelModules=true
ProtectKernelTunables=true
ProtectKernelLogs=true
ProtectClock=true
ProtectHostname=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictRealtime=true
RestrictNamespaces=true
SystemCallArchitectures=native
SystemCallFilter=~@mount @raw-io @reboot @swap @privileged
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6

[Install]
WantedBy=multi-user.target
`
}

func renderGoIDSystemdUnit() string {
	return `[Unit]
Description=NOVUS-ID OpenID Connect Provider
After=network.target postgresql.service
Wants=postgresql.service

[Service]
Type=simple
User=novus_id
Group=novus_id
EnvironmentFile=/etc/novus/secrets/novus-id.env
ExecStartPre=/usr/local/bin/novus-id --check
ExecStart=/usr/local/bin/novus-id
Restart=on-failure
RestartSec=2s
UMask=0077
NoNewPrivileges=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectSystem=strict
ProtectHome=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
ProtectKernelLogs=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
CapabilityBoundingSet=
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6

[Install]
WantedBy=multi-user.target
`
}

func renderGoAgentSystemdUnit() string {
	return `[Unit]
Description=NOVUS Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=-/etc/novus/novus-agent.env
ExecStart=/usr/local/bin/novus-agent
Restart=always
RestartSec=3
LimitNOFILE=1048576

[Install]
WantedBy=multi-user.target
`
}

func resolveInstallerModuleRegistryURL() string {
	if value := strings.TrimSpace(os.Getenv(installerModuleRegistryURLEnv)); value != "" {
		return value
	}
	if value := strings.TrimSpace(os.Getenv("MODULE_REGISTRY_URL")); value != "" {
		return value
	}
	return defaultModuleRegistryURL
}

func resolveInstallerModuleBootstrapPool() string {
	raw := strings.TrimSpace(os.Getenv(installerModuleBootstrapPoolEnv))
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("MODULE_REGISTRY_ALLOWED_MODULES"))
	}
	if raw == "" {
		raw = defaultModuleBootstrapPool
	}

	normalized := strings.ToLower(strings.TrimSpace(raw))
	if normalized == "all" || normalized == "*" || normalized == "none" {
		return ""
	}

	items := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		slug := strings.ToLower(strings.TrimSpace(item))
		if slug == "" {
			continue
		}
		if _, ok := seen[slug]; ok {
			continue
		}
		seen[slug] = struct{}{}
		out = append(out, slug)
	}

	return strings.Join(out, ",")
}

func renderModuleRegistryPublicKeysFile() ([]byte, error) {
	publicKey := strings.TrimSpace(moduleRegistryPublicKeyPEM)
	if publicKey == "" {
		return nil, fmt.Errorf("module_registry_public_key_missing")
	}

	payload := map[string]string{
		moduleRegistrySignatureKeyID: publicKey,
	}

	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("module_registry_public_keys_json_encode_failed:%w", err)
	}

	return append(raw, '\n'), nil
}

func renderLocalAgentBootstrapScript(panelURL string) string {
	escapedPanelURL := strings.ReplaceAll(panelURL, `\`, `\\`)
	escapedPanelURL = strings.ReplaceAll(escapedPanelURL, `"`, `\"`)

	return `<?php
declare(strict_types=1);
require '/www/panel/bootstrap/app.php';
$conn = app(\App\Services\Database\ConnectionManager::class)->connection('os');
$agentId = 'local-' . bin2hex(random_bytes(4));
$secret = bin2hex(random_bytes(32));
$stmt = $conn->prepare("INSERT INTO panel_nodes (node_uuid, node_agent_id, name, location, is_public, status, host, port, secret_key, connection_type, created_at, updated_at) VALUES (UUID(), ?, 'Local Node', 'Local', 0, 'active', '127.0.0.1', 9443, ?, 'direct', NOW(), NOW())");
$stmt->execute([$agentId, $secret]);
$domain = "` + escapedPanelURL + `";
$profile = strtolower(trim((string) getenv('NOVUS_AGENT_RESOURCE_PROFILE')));
if (!in_array($profile, ['tiny', 'standard', 'performance'], true)) {
	$profile = 'standard';
}
$env = "NOVUS_AGENT_PANEL_URL=\"{$domain}\"\nNOVUS_AGENT_ID=\"{$agentId}\"\nNOVUS_AGENT_SHARED_SECRET=\"{$secret}\"\nNOVUS_AGENT_RESOURCE_PROFILE=\"{$profile}\"\n";
file_put_contents('/tmp/novus-agent.env', $env);
chmod('/tmp/novus-agent.env', 0600);
`
}

func renderAgentResourceProfileDropIn(profile string) string {
	switch strings.ToLower(strings.TrimSpace(profile)) {
	case "tiny":
		return `[Service]
MemoryMax=128M
CPUQuota=20%
TasksMax=1024
`
	case "performance":
		return `[Service]
MemoryMax=512M
CPUQuota=80%
TasksMax=4096
`
	default:
		return `[Service]
MemoryMax=256M
CPUQuota=40%
TasksMax=2048
`
	}
}

func renderAgentResourceProfileApplyCommand() string {
	return `set -e
PROFILE="$(awk -F= '/^NOVUS_AGENT_RESOURCE_PROFILE=/{gsub(/\"/,"",$2);print tolower($2)}' /etc/novus/novus-agent.env | tail -n1)"
if [ -z "$PROFILE" ]; then PROFILE="standard"; fi
mkdir -p /etc/systemd/system/novus-agent.service.d
case "$PROFILE" in
	tiny)
		cat << 'EOF' > /etc/systemd/system/novus-agent.service.d/20-resource-profile.conf
__DROPIN_TINY__
EOF
		;;
	performance)
		cat << 'EOF' > /etc/systemd/system/novus-agent.service.d/20-resource-profile.conf
__DROPIN_PERFORMANCE__
EOF
		;;
	*)
		cat << 'EOF' > /etc/systemd/system/novus-agent.service.d/20-resource-profile.conf
__DROPIN_STANDARD__
EOF
		;;
esac
`
}

func writeFileCommand(path string, contents string) string {
	return "printf %s " + shellQuote(contents) + " > " + shellQuote(path)
}

func generateLaravelAppKey() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("app_key_generate_failed:%w", err)
	}

	return "base64:" + base64.StdEncoding.EncodeToString(raw), nil
}

func quoteEnvValue(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	return `"` + replacer.Replace(value) + `"`
}

func lookupUserIDs(username string) (int, int, error) {
	entry, err := user.Lookup(username)
	if err != nil {
		return 0, 0, fmt.Errorf("user_lookup_failed:%s: %w", username, err)
	}
	uid, err := strconv.Atoi(entry.Uid)
	if err != nil {
		return 0, 0, fmt.Errorf("user_uid_invalid:%s: %w", username, err)
	}
	gid, err := strconv.Atoi(entry.Gid)
	if err != nil {
		return 0, 0, fmt.Errorf("user_gid_invalid:%s: %w", username, err)
	}

	return uid, gid, nil
}

func isTimeoutError(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) {
		return netErr.Timeout()
	}

	return errors.Is(err, context.DeadlineExceeded)
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

var domainLabelPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

// validateInstallHost enforces that the install target is either a valid DNS
// hostname or an IP address. The domain is interpolated into shell commands,
// nginx config and filesystem paths, so rejecting metacharacters here closes
// the shell/path/config-injection surface at the boundary.
// [Extracted to validators.go]

func escapeSQLLiteral(value string) string {
	// MySQL/MariaDB treat backslash as an escape character inside string
	// literals, so it must be doubled before single quotes are doubled to
	// prevent the closing quote from being neutralised (SQL injection).
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, "'", "''")
	return value
}

func resolveInstallerMasterKey(req SetupRequest) (string, error) {
	if req.effectiveMasterKeyMode() == "manual" {
		value := strings.TrimSpace(req.MasterKey)
		if value == "" {
			return "", fmt.Errorf("master_key_required")
		}
		return value, nil
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("master_key_generate_failed:%w", err)
	}

	return fmt.Sprintf("%x", raw), nil
}

func resolveCloudflareSharedSecret(req SetupRequest) (string, error) {
	if req.effectiveMasterKeyBackend() != "tier2_cloudflare_zero_disk_kms" {
		return "", nil
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("cloudflare_kms_shared_secret_generate_failed:%w", err)
	}

	return fmt.Sprintf("%x", raw), nil
}

func ensureOwnedDirectory(path string, perm os.FileMode, uid int, gid int) error {
	if err := os.MkdirAll(path, perm); err != nil {
		return err
	}
	if err := os.Chown(path, uid, gid); err != nil {
		return err
	}
	return os.Chmod(path, perm)
}

func writeOwnedFile(path string, content []byte, perm os.FileMode, uid int, gid int) error {
	if err := os.WriteFile(path, content, perm); err != nil {
		return err
	}
	if err := os.Chown(path, uid, gid); err != nil {
		return err
	}
	return os.Chmod(path, perm)
}

func resolveRestorePayload(req SetupRequest) (string, error) {
	switch req.effectiveRestoreSourceType() {
	case "inline":
		return decodeInlinePayload(req.Restore.BackupPayload)
	case "file":
		restoreFile, err := os.Open(strings.TrimSpace(req.Restore.BackupFile))
		if err != nil {
			return "", fmt.Errorf("restore_backup_file_read_failed:%w", err)
		}
		defer restoreFile.Close()

		payload, err := io.ReadAll(io.LimitReader(restoreFile, restorePayloadMaxBytes+1))
		if err != nil {
			return "", fmt.Errorf("restore_backup_file_read_failed:%w", err)
		}
		if int64(len(payload)) > restorePayloadMaxBytes {
			return "", fmt.Errorf("restore_backup_file_payload_too_large")
		}
		return strings.TrimSpace(string(payload)), nil
	case "url":
		client := &http.Client{Timeout: 15 * time.Second}
		response, err := client.Get(strings.TrimSpace(req.Restore.BackupURL))
		if err != nil {
			return "", fmt.Errorf("restore_backup_url_read_failed:%w", err)
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return "", fmt.Errorf("restore_backup_url_invalid_status:%d", response.StatusCode)
		}
		payload, err := io.ReadAll(io.LimitReader(response.Body, restorePayloadMaxBytes+1))
		if err != nil {
			return "", fmt.Errorf("restore_backup_url_read_failed:%w", err)
		}
		if int64(len(payload)) > restorePayloadMaxBytes {
			return "", fmt.Errorf("restore_backup_url_payload_too_large")
		}
		return strings.TrimSpace(string(payload)), nil
	default:
		return "", fmt.Errorf("restore_source_required")
	}
}

func restoreSourceLabel(req SetupRequest) string {
	switch req.effectiveRestoreSourceType() {
	case "url":
		return strings.TrimSpace(req.Restore.BackupURL)
	case "file":
		return strings.TrimSpace(req.Restore.BackupFile)
	case "inline":
		return "inline_payload"
	default:
		return ""
	}
}

func decodeInlinePayload(payload string) (string, error) {
	value := strings.TrimSpace(payload)
	if value == "" {
		return "", fmt.Errorf("restore_backup_payload_empty")
	}
	if !strings.HasPrefix(value, "data:") {
		return value, nil
	}
	comma := strings.Index(value, ",")
	if comma < 0 {
		return "", fmt.Errorf("restore_inline_payload_invalid")
	}
	meta := strings.ToLower(value[:comma])
	body := value[comma+1:]
	if strings.Contains(meta, ";base64") {
		decoded, err := base64.StdEncoding.DecodeString(body)
		if err != nil {
			return "", fmt.Errorf("restore_inline_payload_invalid:%w", err)
		}
		return string(decoded), nil
	}
	decoded, err := url.QueryUnescape(body)
	if err != nil {
		return "", fmt.Errorf("restore_inline_payload_invalid:%w", err)
	}
	return decoded, nil
}

func integrationFieldLookup(integrations []IntegrationConfig) map[string]map[string]string {
	lookup := make(map[string]map[string]string, len(integrations))
	for _, integration := range integrations {
		fields := make(map[string]string, len(integration.Fields))
		for key, value := range integration.Fields {
			fields[key] = value
		}
		lookup[integration.Key] = fields
	}
	return lookup
}

func integrationField(lookup map[string]map[string]string, providerKey string, fieldKey string) string {
	provider, ok := lookup[providerKey]
	if !ok {
		return ""
	}
	return strings.TrimSpace(provider[fieldKey])
}

func integrationEnabled(integrations []IntegrationConfig, providerKey string) bool {
	for _, integration := range integrations {
		if integration.Key == providerKey {
			return integration.Enabled
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func normalizeWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func readOptionalFile(path string) string {
	payload, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(payload)
}

func sanitizeField(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "(not provided)"
	}

	return trimmed
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func ignorePTYReadError(err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) || errors.Is(err, syscall.EIO) {
		return true
	}

	return strings.Contains(strings.ToLower(err.Error()), "input/output error")
}

type platformProfile struct {
	ID        string
	VersionID string
}

type bootstrapManifest struct {
	SchemaVersion    string `json:"schema_version"`
	InstallMode      string `json:"install_mode"`
	PanelVersion     string `json:"panel_version"`
	Timestamp        string `json:"timestamp"`
	DBTarget         string `json:"db_target"`
	TargetDomain     string `json:"target_domain"`
	SSLMode          string `json:"ssl_mode"`
	MasterKeyBackend string `json:"master_key_backend"`
	RestoreSource    string `json:"restore_source,omitempty"`
}
