package orchestrator

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestNewUUIDv7AndAgentStateEnvelope(t *testing.T) {
	panelUUID := newUUIDv7()
	agentUUID := newUUIDv7()
	for _, u := range []string{panelUUID, agentUUID} {
		parts := strings.Split(u, "-")
		if len(parts) != 5 || !strings.HasPrefix(parts[2], "7") {
			t.Fatalf("expected UUIDv7, got %q", u)
		}
	}

	stateKey := strings.Repeat("a", 64)
	rawYAML, err := encodeAgentStateYAML(agentUUID, panelUUID, "secret123", stateKey)
	if err != nil {
		t.Fatalf("encodeAgentStateYAML failed: %v", err)
	}
	var nonceB64, ctB64 string
	for _, line := range strings.Split(string(rawYAML), "\n") {
		if strings.HasPrefix(line, "nonce: ") {
			nonceB64 = strings.TrimSpace(strings.TrimPrefix(line, "nonce: "))
		}
		if strings.HasPrefix(line, "ciphertext: ") {
			ctB64 = strings.TrimSpace(strings.TrimPrefix(line, "ciphertext: "))
		}
	}
	key, err := deriveAgentStateKey(stateKey)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce, _ := base64.StdEncoding.DecodeString(nonceB64)
	ct, _ := base64.StdEncoding.DecodeString(ctB64)
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		t.Fatalf("decrypt agent state failed: %v", err)
	}
	var decoded agentStatePayload
	if err := json.Unmarshal(plain, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.AgentUUID != agentUUID || decoded.PanelUUID != panelUUID || decoded.MasterSecret != "secret123" {
		t.Fatalf("unexpected decoded state: %+v", decoded)
	}
}

func TestBootstrapAdminAndNodeSQL(t *testing.T) {
	hash, err := hashAdminPassword("StrongPass!2026")
	if err != nil {
		t.Fatalf("hashAdminPassword failed: %v", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte("StrongPass!2026")); err != nil {
		t.Fatalf("bcrypt verify failed: %v", err)
	}
	if got := canonicalEmailForBootstrap("K.Selantiev+test@gmail.com"); got != "kselantiev@gmail.com" {
		t.Fatalf("canonicalEmail = %q, want kselantiev@gmail.com", got)
	}
	if got := deriveBootstrapAdminNID(); got != "NID-0000000" {
		t.Fatalf("deriveBootstrapAdminNID() = %q, want NID-0000000", got)
	}
	adminSQL := bootstrapAdminSQL(SetupRequest{
		AdminEmail:    "Admin@Example.com",
		AdminUsername: "admin",
	}, deriveBootstrapAdminNID(), hash)
	for _, want := range []string{"INSERT INTO users", "global_admin", "admin@example.com", "NID-0000000", "initial_nid_issued = true"} {
		if !strings.Contains(adminSQL, want) {
			t.Errorf("admin SQL missing %q", want)
		}
	}
	nodeSQL := bootstrapLocalNodeSQL("01960000-0000-7000-8000-000000000001", "host1", "20.1.2.3", "sec")
	for _, want := range []string{"INSERT INTO panel_nodes", "20.1.2.3", "grpc_master_secret", "127.0.0.1:9443"} {
		if !strings.Contains(nodeSQL, want) {
			t.Errorf("node SQL missing %q", want)
		}
	}
}
