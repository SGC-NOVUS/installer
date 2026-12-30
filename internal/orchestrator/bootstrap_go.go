package orchestrator

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// newUUIDv7 generates an RFC 9562 UUIDv7 string required by agentstate.ValidateUUIDv7.
func newUUIDv7() string {
	var b [16]byte
	ms := uint64(time.Now().UTC().UnixMilli())
	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)
	_, _ = rand.Read(b[6:])
	b[6] = (b[6] & 0x0f) | 0x70 // version 7
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type agentStatePayload struct {
	AgentUUID     string    `json:"agent_uuid"`
	PanelUUID     string    `json:"panel_uuid"`
	MasterSecret  string    `json:"master_secret"`
	PairedAt      time.Time `json:"paired_at"`
	PairingTokens []any     `json:"pairing_tokens,omitempty"`
}

func deriveAgentStateKey(secret string) ([]byte, error) {
	trimmed := strings.TrimSpace(secret)
	if trimmed == "" {
		return nil, fmt.Errorf("agent_state_key_empty")
	}
	if decoded, err := hex.DecodeString(trimmed); err == nil && len(decoded) >= 32 {
		return decoded[:32], nil
	}
	if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(decoded) >= 32 {
		return decoded[:32], nil
	}
	if decoded, err := base64.RawStdEncoding.DecodeString(trimmed); err == nil && len(decoded) >= 32 {
		return decoded[:32], nil
	}
	sum := sha256.Sum256([]byte(trimmed))
	return sum[:], nil
}

// encodeAgentStateYAML encrypts a pre-paired agent state into the exact YAML
// AES-256-GCM envelope read by agent-core/internal/agentstate.Store.
func encodeAgentStateYAML(agentUUID, panelUUID, masterSecret, stateKey string) ([]byte, error) {
	plain, err := json.Marshal(agentStatePayload{
		AgentUUID:    strings.TrimSpace(agentUUID),
		PanelUUID:    strings.TrimSpace(panelUUID),
		MasterSecret: strings.TrimSpace(masterSecret),
		PairedAt:     time.Now().UTC(),
	})
	if err != nil {
		return nil, fmt.Errorf("agent_state_marshal_failed:%w", err)
	}
	key, err := deriveAgentStateKey(stateKey)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nil, nonce, plain, nil)
	nonceB64 := base64.StdEncoding.EncodeToString(nonce)
	ctB64 := base64.StdEncoding.EncodeToString(sealed)
	updatedAt := time.Now().UTC().Format(time.RFC3339)

	// Match gopkg.in/yaml.v3 field layout without adding a YAML dependency.
	yamlBody := fmt.Sprintf(
		"version: 1\ncipher: AES-256-GCM\nnonce: %s\nciphertext: %s\nupdated_at: %q\n",
		nonceB64, ctB64, updatedAt,
	)
	return []byte(yamlBody), nil
}

func hashAdminPassword(password string) (string, error) {
	if len(password) > 72 {
		return "", fmt.Errorf("admin_password_too_long_for_bcrypt")
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("admin_password_hash_failed:%w", err)
	}
	return string(hashed), nil
}

func canonicalEmailForBootstrap(raw string) string {
	email := strings.ToLower(strings.TrimSpace(raw))
	local, domain, ok := strings.Cut(email, "@")
	if !ok {
		return email
	}
	if domain == "googlemail.com" {
		domain = "gmail.com"
	}
	if domain == "gmail.com" {
		if plus, _, found := strings.Cut(local, "+"); found {
			local = plus
		}
		local = strings.ReplaceAll(local, ".", "")
	}
	return local + "@" + domain
}

func deriveBootstrapAdminNID() string {
	return "NID-0000000"
}

func bootstrapAdminSQL(req SetupRequest, adminNID string, passwordHash string) string {
	email := strings.ToLower(strings.TrimSpace(req.AdminEmail))
	canonical := canonicalEmailForBootstrap(email)
	username := strings.TrimSpace(req.AdminUsername)
	if username == "" {
		local, _, _ := strings.Cut(email, "@")
		username = local
	}
	username = strings.ToLower(username)
	return strings.Join([]string{
		"BEGIN;",
		fmt.Sprintf(
			"INSERT INTO users (nid_id, public_id, username, email, canonical_email, password_hash, display_name, status, security_level, language_pref, created_at, updated_at) "+
				"VALUES ('%s', '%s', '%s', '%s', '%s', '%s', '%s', 'active', 'standard', 'ru', NOW(), NOW()) "+
				"ON CONFLICT (email) DO UPDATE SET password_hash = EXCLUDED.password_hash, status = 'active', updated_at = NOW();",
			escapeSQLLiteral(adminNID),
			escapeSQLLiteral(adminNID),
			escapeSQLLiteral(username),
			escapeSQLLiteral(email),
			escapeSQLLiteral(canonical),
			escapeSQLLiteral(passwordHash),
			escapeSQLLiteral(username),
		),
		fmt.Sprintf(
			"INSERT INTO user_roles (user_id, role_id, assigned_at) "+
				"SELECT nid_id, 'global_admin', NOW() FROM users WHERE lower(email) = '%s' "+
				"ON CONFLICT (user_id, role_id) DO NOTHING;",
			escapeSQLLiteral(email),
		),
		"UPDATE nomenclature_counters SET initial_nid_issued = true, current_value = GREATEST(current_value, 1), updated_at = NOW() WHERE counter_key IN ('shared', 'identity.nid');",
		"COMMIT;",
	}, "\n")
}

func bootstrapLocalNodeSQL(agentUUID, hostname, publicIP, sharedSecret string) string {
	safeHost := firstNonEmpty(strings.TrimSpace(hostname), "local-node")
	safeIP := firstNonEmpty(strings.TrimSpace(publicIP), "127.0.0.1")
	return fmt.Sprintf(
		"INSERT INTO panel_nodes (node_uuid, node_agent_id, name, location, is_public, status, host, port, secret_key, connection_type, meta, created_at, updated_at) "+
			"VALUES ('%s'::uuid, '%s', '%s', 'Local', false, 'active', '127.0.0.1', 9443, '%s', 'direct', "+
			"jsonb_build_object('primary_ip','%s','hostname','%s','grpc_endpoint','127.0.0.1:9443','grpc_tls_server_name','localhost','grpc_master_secret','%s','is_local',true), NOW(), NOW()) "+
			"ON CONFLICT (node_agent_id) DO UPDATE SET secret_key = EXCLUDED.secret_key, meta = EXCLUDED.meta, status = 'active', updated_at = NOW();",
		escapeSQLLiteral(agentUUID),
		escapeSQLLiteral(agentUUID),
		escapeSQLLiteral(safeHost),
		escapeSQLLiteral(sharedSecret),
		escapeSQLLiteral(safeIP),
		escapeSQLLiteral(safeHost),
		escapeSQLLiteral(sharedSecret),
	)
}

func readEnvKeyFromFile(path, key string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	prefix := key + "="
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, prefix)), "\"'")
		}
	}
	return ""
}

func detectExternalIPForNode() string {
	client := &http.Client{Timeout: 2 * time.Second}
	for _, endpoint := range []string{"https://api.ipify.org", "https://ifconfig.me/ip"} {
		resp, err := client.Get(endpoint)
		if err != nil {
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64))
		_ = resp.Body.Close()
		if readErr != nil || resp.StatusCode != http.StatusOK {
			continue
		}
		if ip := net.ParseIP(strings.TrimSpace(string(body))); ip != nil && ip.To4() != nil && !ip.IsPrivate() {
			return ip.String()
		}
	}
	return "127.0.0.1"
}

func upsertEnvLine(path, key, value string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	prefix := key + "="
	replaced := false
	for i, line := range lines {
		if strings.HasPrefix(line, prefix) {
			lines[i] = prefix + quoteEnvValue(value)
			replaced = true
			break
		}
	}
	if !replaced {
		lines = append(lines, prefix+quoteEnvValue(value))
	}
	info, err := os.Stat(path)
	perm := os.FileMode(0o640)
	if err == nil {
		perm = info.Mode().Perm()
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), perm)
}
