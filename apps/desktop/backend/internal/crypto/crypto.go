package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"flick/backend/internal/protocol"
)

const (
	identityMetaFile = "identity.json"
	deviceCertFile   = "device_cert.pem"
	deviceKeyFile    = "device_key.pem"
	pairedPeersFile  = "paired_peers.json"
)

var (
	ErrInvalidToken      = errors.New("invalid pairing token")
	ErrTokenExpired      = errors.New("pairing token has expired")
	ErrTokenAlreadyUsed  = errors.New("pairing token has already been used")
	ErrUntrustedPeerCert = errors.New("client certificate is not pinned in peer trust store")
)

type identityMeta struct {
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
}

type DeviceIdentity struct {
	DeviceID        string
	DeviceName      string
	CertPEM         string
	KeyPEM          string
	CertDER         []byte
	CertFingerprint string
}

func DefaultConfigDir() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		dir = "."
	}
	return filepath.Join(dir, "flick")
}

// LoadOrCreateIdentity loads the persistent Ed25519 identity and self-signed X.509
// certificate from configDir, or generates and persists a new one on first startup.
func LoadOrCreateIdentity(configDir, lanIP string) (*DeviceIdentity, error) {
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("failed to create config dir: %w", err)
	}

	metaPath := filepath.Join(configDir, identityMetaFile)
	certPath := filepath.Join(configDir, deviceCertFile)
	keyPath := filepath.Join(configDir, deviceKeyFile)

	if fileExists(metaPath) && fileExists(certPath) && fileExists(keyPath) {
		if loaded, err := tryLoadIdentity(metaPath, certPath, keyPath); err == nil {
			return loaded, nil
		}
	}

	uuidStr := protocol.NewUUID()
	deviceID := "win-" + uuidStr[:8]
	deviceName := strings.TrimSpace(os.Getenv("COMPUTERNAME"))
	if deviceName == "" {
		if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
			deviceName = strings.TrimSpace(host)
		} else {
			deviceName = "Windows-PC"
		}
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("failed to generate ECDSA P-256 keypair: %w", err)
	}
	pub := &priv.PublicKey

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to generate certificate serial: %w", err)
	}

	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   deviceID,
			Organization: []string{"Flick"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{deviceID, "localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	if parsedIP := net.ParseIP(strings.TrimSpace(lanIP)); parsedIP != nil && !parsedIP.IsLoopback() {
		tmpl.IPAddresses = append(tmpl.IPAddresses, parsedIP)
	}

	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return nil, fmt.Errorf("failed to self-sign X.509 certificate: %w", err)
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal ECDSA P-256 private key: %w", err)
	}

	certPEMBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEMBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})

	meta := identityMeta{
		DeviceID:   deviceID,
		DeviceName: deviceName,
	}
	metaJSON, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("failed to serialize identity metadata: %w", err)
	}

	if err := os.WriteFile(metaPath, metaJSON, 0o600); err != nil {
		return nil, fmt.Errorf("failed to write identity.json: %w", err)
	}
	if err := os.WriteFile(certPath, certPEMBytes, 0o644); err != nil {
		return nil, fmt.Errorf("failed to write device_cert.pem: %w", err)
	}
	if err := os.WriteFile(keyPath, keyPEMBytes, 0o600); err != nil {
		return nil, fmt.Errorf("failed to write device_key.pem: %w", err)
	}

	return &DeviceIdentity{
		DeviceID:        deviceID,
		DeviceName:      deviceName,
		CertPEM:         string(certPEMBytes),
		KeyPEM:          string(keyPEMBytes),
		CertDER:         certDER,
		CertFingerprint: ComputeCertFingerprint(certDER),
	}, nil
}

func tryLoadIdentity(metaPath, certPath, keyPath string) (*DeviceIdentity, error) {
	metaRaw, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var meta identityMeta
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		return nil, err
	}
	if strings.TrimSpace(meta.DeviceID) == "" {
		return nil, errors.New("empty deviceId in identity.json")
	}

	certPEMBytes, err := os.ReadFile(certPath)
	if err != nil {
		return nil, err
	}
	keyPEMBytes, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}

	certDER, err := ParseCertPEMDER(string(certPEMBytes))
	if err != nil {
		return nil, err
	}
	parsedCert, err := x509.ParseCertificate(certDER)
	if err != nil || parsedCert.PublicKeyAlgorithm != x509.ECDSA {
		return nil, errors.New("migrating legacy non-ECDSA certificate to ECDSA P-256 for Android BoringSSL compatibility")
	}
	if _, err := tls.X509KeyPair(certPEMBytes, keyPEMBytes); err != nil {
		return nil, err
	}

	return &DeviceIdentity{
		DeviceID:        meta.DeviceID,
		DeviceName:      meta.DeviceName,
		CertPEM:         string(certPEMBytes),
		KeyPEM:          string(keyPEMBytes),
		CertDER:         certDER,
		CertFingerprint: ComputeCertFingerprint(certDER),
	}, nil
}

func (id *DeviceIdentity) TLSCertificate() (tls.Certificate, error) {
	return tls.X509KeyPair([]byte(id.CertPEM), []byte(id.KeyPEM))
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func ComputeCertFingerprint(certDER []byte) string {
	return "sha256:" + protocol.SHA256Hex(certDER)
}

func NormalizeFingerprint(fp string) string {
	return strings.ToLower(strings.TrimSpace(fp))
}

// ParseCertPEMDER decodes and validates a PEM-encoded X.509 certificate, returning its raw DER bytes.
func ParseCertPEMDER(certPEM string) ([]byte, error) {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil || block.Type != "CERTIFICATE" || len(block.Bytes) == 0 {
		return nil, errors.New("PEM input does not contain a valid certificate")
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return nil, fmt.Errorf("invalid X.509 certificate: %w", err)
	}
	return block.Bytes, nil
}

type IssuedPairingToken struct {
	Token       string
	ExpiresAtMs int64
}

type tokenRecord struct {
	expiresAtMs int64
	used        bool
}

// PairingTokenStore manages single-use, time-limited pairing tokens.
type PairingTokenStore struct {
	mu     sync.Mutex
	tokens map[string]*tokenRecord
}

func NewPairingTokenStore() *PairingTokenStore {
	return &PairingTokenStore{
		tokens: make(map[string]*tokenRecord),
	}
}

func (s *PairingTokenStore) IssueToken(nowMs, ttlMs int64) IssuedPairingToken {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.pruneOldLocked(nowMs)

	// 256 bits of CSPRNG entropy (64 lowercase hex chars).
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	token := hex.EncodeToString(raw[:])
	expiresAtMs := nowMs + ttlMs

	s.tokens[token] = &tokenRecord{
		expiresAtMs: expiresAtMs,
		used:        false,
	}

	return IssuedPairingToken{
		Token:       token,
		ExpiresAtMs: expiresAtMs,
	}
}

func (s *PairingTokenStore) ValidateToken(token string, nowMs int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.tokens[token]
	if !ok {
		return ErrInvalidToken
	}
	if rec.used {
		return ErrTokenAlreadyUsed
	}
	if nowMs > rec.expiresAtMs {
		return ErrTokenExpired
	}
	return nil
}

func (s *PairingTokenStore) ConsumeToken(token string, nowMs int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.tokens[token]
	if !ok {
		return ErrInvalidToken
	}
	if rec.used {
		return ErrTokenAlreadyUsed
	}
	if nowMs > rec.expiresAtMs {
		return ErrTokenExpired
	}
	rec.used = true
	return nil
}

func (s *PairingTokenStore) pruneOldLocked(nowMs int64) {
	const pruneGraceMs = int64(3_600_000) // 1 hour
	for tok, rec := range s.tokens {
		if nowMs > rec.expiresAtMs+pruneGraceMs {
			delete(s.tokens, tok)
		}
	}
}

type StoredPeer struct {
	Peer    protocol.PairedPeer `json:"peer"`
	CertPEM string              `json:"certPem"`
}

// PeerTrustStore is a thread-safe persistent trust store backed by <configDir>/paired_peers.json.
type PeerTrustStore struct {
	filePath string
	mu       sync.RWMutex
	peers    []StoredPeer
}

func LoadPeerTrustStore(configDir string) *PeerTrustStore {
	_ = os.MkdirAll(configDir, 0o700)
	filePath := filepath.Join(configDir, pairedPeersFile)

	var initial []StoredPeer
	if raw, err := os.ReadFile(filePath); err == nil {
		_ = json.Unmarshal(raw, &initial)
	}

	return &PeerTrustStore{
		filePath: filePath,
		peers:    initial,
	}
}

func (s *PeerTrustStore) UpsertPeer(peer protocol.PairedPeer, certPEM string) error {
	peer.CertFingerprint = NormalizeFingerprint(peer.CertFingerprint)

	s.mu.Lock()
	defer s.mu.Unlock()

	updated := false
	for i := range s.peers {
		if s.peers[i].Peer.DeviceID == peer.DeviceID {
			s.peers[i].Peer = peer
			s.peers[i].CertPEM = certPEM
			updated = true
			break
		}
	}
	if !updated {
		s.peers = append(s.peers, StoredPeer{
			Peer:    peer,
			CertPEM: certPEM,
		})
	}

	return s.persistLocked()
}

// ClearPeers revokes all paired peers and atomically persists an empty paired_peers.json.
func (s *PeerTrustStore) ClearPeers() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.peers = make([]StoredPeer, 0)
	return s.persistLocked()
}

// RemovePeer revokes a single paired peer by deviceID and atomically persists paired_peers.json.
func (s *PeerTrustStore) RemovePeer(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filtered := make([]StoredPeer, 0, len(s.peers))
	for _, entry := range s.peers {
		if entry.Peer.DeviceID != deviceID {
			filtered = append(filtered, entry)
		}
	}
	s.peers = filtered
	return s.persistLocked()
}

func (s *PeerTrustStore) persistLocked() error {
	peersToSave := s.peers
	if peersToSave == nil {
		peersToSave = make([]StoredPeer, 0)
	}
	data, err := json.MarshalIndent(peersToSave, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize paired peers: %w", err)
	}

	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("failed to create trust store dir: %w", err)
	}
	tmpPath := s.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return fmt.Errorf("failed to write paired_peers.json temp file: %w", err)
	}
	if err := os.Rename(tmpPath, s.filePath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to replace paired_peers.json: %w", err)
	}
	return nil
}

func (s *PeerTrustStore) IsFingerprintTrusted(fp string) bool {
	_, ok := s.FindByFingerprint(fp)
	return ok
}

func (s *PeerTrustStore) FindByFingerprint(fp string) (protocol.PairedPeer, bool) {
	target := NormalizeFingerprint(fp)
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, entry := range s.peers {
		if NormalizeFingerprint(entry.Peer.CertFingerprint) == target {
			return entry.Peer, true
		}
	}
	return protocol.PairedPeer{}, false
}

func (s *PeerTrustStore) PrimaryPeer() *protocol.PairedPeer {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.peers) == 0 {
		return nil
	}
	p := s.peers[len(s.peers)-1].Peer
	return &p
}

// ClientCAPool returns an x509.CertPool containing all currently paired peer
// certificates so TLS 1.3 CertificateRequest advertises their exact Subject DNs
// (required for Android Conscrypt KeyManagerFactory to select self-signed client certs).
func (s *PeerTrustStore) ClientCAPool() *x509.CertPool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.peers) == 0 {
		return nil
	}
	pool := x509.NewCertPool()
	added := false
	for _, entry := range s.peers {
		if pool.AppendCertsFromPEM([]byte(entry.CertPEM)) {
			added = true
		}
	}
	if !added {
		return nil
	}
	return pool
}

// BuildServerTLSConfig returns a TLS 1.3 server configuration backed by the desktop's
// ECDSA P-256 self-signed certificate.
//
// It uses GetConfigForClient + tls.RequestClientCert together with VerifyPeerCertificate so that:
//   - Paired Android peers receive their own Subject DN in TLS CertificateRequest (ClientCAs)
//     and automatically present their AndroidKeyStore client certificate on /ws and /upload.
//   - Clients presenting NO certificate can complete server-authenticated TLS 1.3 for
//     one-time POST /pair (gated by a single-use pairing token), while /ws and /upload
//     reject them with HTTP 403.
//   - Clients presenting ANY certificate have its SHA-256 DER fingerprint checked
//     against PeerTrustStore during the TLS 1.3 handshake itself; unknown/unpaired
//     client certificates are rejected immediately before any application frames are read.
func BuildServerTLSConfig(identity *DeviceIdentity, trustStore *PeerTrustStore) (*tls.Config, error) {
	cert, err := identity.TLSCertificate()
	if err != nil {
		return nil, fmt.Errorf("failed to load desktop TLS certificate/key: %w", err)
	}

	makeConfig := func() *tls.Config {
		return &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{cert},
			ClientAuth:   tls.RequestClientCert,
			ClientCAs:    trustStore.ClientCAPool(),
			NextProtos:   []string{"http/1.1"},
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return nil
				}
				fp := ComputeCertFingerprint(rawCerts[0])
				if !trustStore.IsFingerprintTrusted(fp) {
					return ErrUntrustedPeerCert
				}
				return nil
			},
		}
	}

	base := makeConfig()
	base.GetConfigForClient = func(_ *tls.ClientHelloInfo) (*tls.Config, error) {
		return makeConfig(), nil
	}
	return base, nil
}
