package orchestrator

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const hybridMasterKeySealSignature = "NOVUS_HYBRID_AUTO_UNSEAL_V1"

var (
	sealMachineIDPattern        = regexp.MustCompile(`^[a-f0-9]{32}$`)
	sealMACAddressPattern       = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)
	sealVirtualInterfacePattern = regexp.MustCompile(`^(br-|docker|veth|virbr|vnet|tap|tun|wg|tailscale|zt)`)
)

type hybridSealedMasterKeyPayload struct {
	Signature       string `json:"signature"`
	FingerprintHash string `json:"fingerprint_hash"`
	IV              string `json:"iv"`
	Tag             string `json:"tag"`
	Ciphertext      string `json:"ciphertext"`
}

// encodeHybridSealedMasterKey encrypts a 32-byte master key into the exact
// NOVUS_HYBRID_AUTO_UNSEAL_V1 JSON envelope expected by novus-panel.
func encodeHybridSealedMasterKey(key []byte, fingerprint string) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("master_key_must_be_32_bytes")
	}
	if strings.TrimSpace(fingerprint) == "" {
		return nil, fmt.Errorf("master_key_fingerprint_empty")
	}
	fpHash := sha256.Sum256([]byte(fingerprint))
	fpHashHex := hex.EncodeToString(fpHash[:])

	sealKey := sha256.Sum256([]byte(fingerprint))
	block, err := aes.NewCipher(sealKey[:])
	if err != nil {
		return nil, fmt.Errorf("master_key_cipher_failed:%w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("master_key_gcm_failed:%w", err)
	}
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return nil, fmt.Errorf("master_key_iv_failed:%w", err)
	}
	plaintext := []byte(hex.EncodeToString(key))
	sealed := gcm.Seal(nil, iv, plaintext, []byte(hybridMasterKeySealSignature+"|"+fpHashHex))
	if len(sealed) < 16 {
		return nil, fmt.Errorf("master_key_seal_output_invalid")
	}
	payload := hybridSealedMasterKeyPayload{
		Signature:       hybridMasterKeySealSignature,
		FingerprintHash: fpHashHex,
		IV:              base64.StdEncoding.EncodeToString(iv),
		Tag:             base64.StdEncoding.EncodeToString(sealed[len(sealed)-16:]),
		Ciphertext:      base64.StdEncoding.EncodeToString(sealed[:len(sealed)-16]),
	}
	encoded, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("master_key_encode_failed:%w", err)
	}
	return append(encoded, '\n'), nil
}

// resolveMasterKeyBytes accepts either a 64-char hex string or a base64-encoded
// 32-byte key from SetupRequest.
func resolveMasterKeyBytes(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 64 {
		if b, err := hex.DecodeString(trimmed); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, fmt.Errorf("master_key_invalid_format:expected_32_byte_hex_or_base64")
}

// hybridHardwareFingerprint mirrors panel-core/core-go/internal/platform/crypto.
func hybridHardwareFingerprint() (string, error) {
	machineIDRaw, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return "", fmt.Errorf("read_machine_id:%w", err)
	}
	machineID := strings.ToLower(strings.TrimSpace(string(machineIDRaw)))
	if !sealMachineIDPattern.MatchString(machineID) {
		return "", fmt.Errorf("machine_id_invalid")
	}
	mac, err := primaryMACAddressForSeal("/sys/class/net")
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(machineID + mac))
	return hex.EncodeToString(digest[:]), nil
}

type sealNetworkCandidate struct {
	name  string
	mac   string
	score int
}

func primaryMACAddressForSeal(networkPath string) (string, error) {
	entries, err := os.ReadDir(networkPath)
	if err != nil {
		return "", fmt.Errorf("read_network_path:%w", err)
	}
	candidates := make([]sealNetworkCandidate, 0, len(entries))
	for _, entry := range entries {
		name := strings.TrimSpace(entry.Name())
		if name == "" || name == "lo" {
			continue
		}
		ifacePath := networkPath + "/" + name
		macRaw, err := os.ReadFile(ifacePath + "/address")
		if err != nil {
			continue
		}
		mac := strings.ToLower(strings.TrimSpace(string(macRaw)))
		if !sealMACAddressPattern.MatchString(mac) || mac == "00:00:00:00:00:00" {
			continue
		}
		score := 0
		if info, err := os.Lstat(ifacePath + "/device"); err == nil && (info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
			score += 100
		}
		isBridge := false
		if info, err := os.Stat(ifacePath + "/bridge"); err == nil && info.IsDir() {
			isBridge = true
		}
		if info, err := os.Stat(ifacePath + "/brif"); err == nil && info.IsDir() {
			isBridge = true
		}
		if !sealVirtualInterfacePattern.MatchString(name) && !isBridge {
			score += 50
		}
		if b, err := os.ReadFile(ifacePath + "/carrier"); err == nil && strings.TrimSpace(string(b)) == "1" {
			score += 20
		}
		if b, err := os.ReadFile(ifacePath + "/operstate"); err == nil && strings.ToLower(strings.TrimSpace(string(b))) == "up" {
			score += 10
		}
		candidates = append(candidates, sealNetworkCandidate{name: name, mac: mac, score: score})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].name < candidates[j].name
	})
	if len(candidates) == 0 {
		return "", fmt.Errorf("primary_mac_not_found")
	}
	return candidates[0].mac, nil
}

// generateRSASignerKeyPEM generates a PKCS#8 RSA-2048 private key required by novus-id.
func generateRSASignerKeyPEM() ([]byte, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("id_signer_generate_failed:%w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("id_signer_marshal_failed:%w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

type internalMTLSBundle struct {
	CACertPEM     []byte
	CAKeyPEM      []byte
	AgentCertPEM  []byte
	AgentKeyPEM   []byte
	ClientCertPEM []byte
	ClientKeyPEM  []byte
}

func generateInternalMTLSBundle() (internalMTLSBundle, error) {
	now := time.Now().UTC().Add(-5 * time.Minute)
	serial := func() (*big.Int, error) {
		return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	}
	marshalKey := func(k *ecdsa.PrivateKey) ([]byte, error) {
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			return nil, err
		}
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
	}

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return internalMTLSBundle{}, fmt.Errorf("mtls_ca_key_failed:%w", err)
	}
	caSerial, err := serial()
	if err != nil {
		return internalMTLSBundle{}, err
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          caSerial,
		Subject:               pkix.Name{CommonName: "novus-internal-ca"},
		NotBefore:             now,
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return internalMTLSBundle{}, fmt.Errorf("mtls_ca_cert_failed:%w", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return internalMTLSBundle{}, err
	}
	caKeyPEM, err := marshalKey(caKey)
	if err != nil {
		return internalMTLSBundle{}, err
	}

	agentKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return internalMTLSBundle{}, fmt.Errorf("mtls_agent_key_failed:%w", err)
	}
	agentSerial, err := serial()
	if err != nil {
		return internalMTLSBundle{}, err
	}
	agentTmpl := &x509.Certificate{
		SerialNumber: agentSerial,
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    now,
		NotAfter:     now.AddDate(3, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	agentDER, err := x509.CreateCertificate(rand.Reader, agentTmpl, caCert, &agentKey.PublicKey, caKey)
	if err != nil {
		return internalMTLSBundle{}, fmt.Errorf("mtls_agent_cert_failed:%w", err)
	}
	agentKeyPEM, err := marshalKey(agentKey)
	if err != nil {
		return internalMTLSBundle{}, err
	}

	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return internalMTLSBundle{}, fmt.Errorf("mtls_client_key_failed:%w", err)
	}
	clientSerial, err := serial()
	if err != nil {
		return internalMTLSBundle{}, err
	}
	clientTmpl := &x509.Certificate{
		SerialNumber: clientSerial,
		Subject:      pkix.Name{CommonName: "novus-panel"},
		NotBefore:    now,
		NotAfter:     now.AddDate(3, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTmpl, caCert, &clientKey.PublicKey, caKey)
	if err != nil {
		return internalMTLSBundle{}, fmt.Errorf("mtls_client_cert_failed:%w", err)
	}
	clientKeyPEM, err := marshalKey(clientKey)
	if err != nil {
		return internalMTLSBundle{}, err
	}

	return internalMTLSBundle{
		CACertPEM:     pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		CAKeyPEM:      caKeyPEM,
		AgentCertPEM:  pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: agentDER}),
		AgentKeyPEM:   agentKeyPEM,
		ClientCertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER}),
		ClientKeyPEM:  clientKeyPEM,
	}, nil
}

// ensureInternalMTLS writes the internal mTLS CA, agent server cert/key, and
// panel client cert/key to tlsDir when not already present.
func ensureInternalMTLS(tlsDir string, novusGID int) error {
	caPath := filepath.Join(tlsDir, "ca.crt")
	if _, err := os.Stat(caPath); err == nil {
		return nil
	}
	bundle, err := generateInternalMTLSBundle()
	if err != nil {
		return err
	}
	if err := ensureOwnedDirectory(tlsDir, 0o750, 0, novusGID); err != nil {
		return err
	}
	files := []struct {
		name string
		data []byte
		perm os.FileMode
		gid  int
	}{
		{"ca.crt", bundle.CACertPEM, 0o644, novusGID},
		{"ca.key", bundle.CAKeyPEM, 0o600, 0},
		{"agent.crt", bundle.AgentCertPEM, 0o644, 0},
		{"agent.key", bundle.AgentKeyPEM, 0o600, 0},
		{"panel-client.crt", bundle.ClientCertPEM, 0o644, novusGID},
		{"panel-client.key", bundle.ClientKeyPEM, 0o640, novusGID},
	}
	for _, f := range files {
		if err := writeOwnedFile(filepath.Join(tlsDir, f.name), f.data, f.perm, 0, f.gid); err != nil {
			return err
		}
	}
	return nil
}
