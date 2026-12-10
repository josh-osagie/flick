package crypto

import (
	"errors"
	"strings"
	"testing"

	"flick/backend/internal/protocol"
)

func TestEd25519IdentityGeneratesAndReloadsStably(t *testing.T) {
	dir := t.TempDir()

	first, err := LoadOrCreateIdentity(dir, "192.168.1.42")
	if err != nil {
		t.Fatalf("initial identity generation failed: %v", err)
	}

	if !strings.HasPrefix(first.CertFingerprint, "sha256:") {
		t.Fatalf("expected sha256: prefix, got %q", first.CertFingerprint)
	}
	if len(first.CertFingerprint) != len("sha256:")+64 {
		t.Fatalf("expected 71-char fingerprint, got %d (%q)", len(first.CertFingerprint), first.CertFingerprint)
	}
	if !strings.Contains(first.CertPEM, "BEGIN CERTIFICATE") {
		t.Fatalf("expected PEM certificate block")
	}
	if !strings.Contains(first.KeyPEM, "BEGIN PRIVATE KEY") {
		t.Fatalf("expected PEM private key block")
	}

	reloaded, err := LoadOrCreateIdentity(dir, "192.168.1.42")
	if err != nil {
		t.Fatalf("reloading persisted identity failed: %v", err)
	}

	if first.DeviceID != reloaded.DeviceID {
		t.Fatalf("deviceId mismatch: %q vs %q", first.DeviceID, reloaded.DeviceID)
	}
	if first.CertFingerprint != reloaded.CertFingerprint {
		t.Fatalf("fingerprint mismatch: %q vs %q", first.CertFingerprint, reloaded.CertFingerprint)
	}
	if first.CertPEM != reloaded.CertPEM {
		t.Fatalf("cert PEM mismatch after reload")
	}
	if first.KeyPEM != reloaded.KeyPEM {
		t.Fatalf("key PEM mismatch after reload")
	}
}

func TestPairingTokenEnforcesSingleUseAndExpiry(t *testing.T) {
	store := NewPairingTokenStore()
	const t0 int64 = 1_700_000_000_000

	issued := store.IssueToken(t0, protocol.PairingTokenTTLMs)
	if issued.ExpiresAtMs != t0+protocol.PairingTokenTTLMs {
		t.Fatalf("unexpected expiresAtMs: got %d, want %d", issued.ExpiresAtMs, t0+protocol.PairingTokenTTLMs)
	}
	if len(issued.Token) != 64 {
		t.Fatalf("expected 64-char hex token, got len %d", len(issued.Token))
	}

	// First use before expiry succeeds.
	if err := store.ConsumeToken(issued.Token, t0+1_000); err != nil {
		t.Fatalf("first token consume failed: %v", err)
	}

	// Second use is rejected as already used.
	if err := store.ConsumeToken(issued.Token, t0+2_000); !errors.Is(err, ErrTokenAlreadyUsed) {
		t.Fatalf("expected ErrTokenAlreadyUsed, got %v", err)
	}

	// Expired token is rejected.
	expiring := store.IssueToken(t0, protocol.PairingTokenTTLMs)
	if err := store.ConsumeToken(expiring.Token, t0+protocol.PairingTokenTTLMs+1); !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("expected ErrTokenExpired, got %v", err)
	}

	// Unknown token is rejected.
	if err := store.ConsumeToken("nonexistent-token", t0); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func TestPeerTrustStorePersistenceAndPinnedVerifier(t *testing.T) {
	serverDir := t.TempDir()
	pairedDir := t.TempDir()
	rogueDir := t.TempDir()

	serverID, err := LoadOrCreateIdentity(serverDir, "192.168.1.42")
	if err != nil {
		t.Fatalf("server identity: %v", err)
	}
	pairedID, err := LoadOrCreateIdentity(pairedDir, "192.168.1.50")
	if err != nil {
		t.Fatalf("paired identity: %v", err)
	}
	rogueID, err := LoadOrCreateIdentity(rogueDir, "192.168.1.99")
	if err != nil {
		t.Fatalf("rogue identity: %v", err)
	}

	trustStore := LoadPeerTrustStore(serverDir)
	err = trustStore.UpsertPeer(protocol.PairedPeer{
		DeviceID:        "and-pixel8",
		DeviceName:      "Pixel 8",
		Platform:        "android",
		CertFingerprint: pairedID.CertFingerprint,
		LastKnownIP:     "192.168.1.50",
		LastKnownPort:   protocol.DefaultLANPort,
		PairedAtMs:      1_700_000_000_000,
	}, pairedID.CertPEM)
	if err != nil {
		t.Fatalf("upsert peer failed: %v", err)
	}

	// Reload from disk to confirm paired_peers.json persistence.
	reloaded := LoadPeerTrustStore(serverDir)
	if !reloaded.IsFingerprintTrusted(pairedID.CertFingerprint) {
		t.Fatalf("expected paired fingerprint to be trusted after reload")
	}
	if reloaded.IsFingerprintTrusted(rogueID.CertFingerprint) {
		t.Fatalf("expected rogue fingerprint to be untrusted")
	}

	tlsCfg, err := BuildServerTLSConfig(serverID, reloaded)
	if err != nil {
		t.Fatalf("BuildServerTLSConfig failed: %v", err)
	}
	if err := tlsCfg.VerifyPeerCertificate([][]byte{pairedID.CertDER}, nil); err != nil {
		t.Fatalf("expected paired cert to pass VerifyPeerCertificate, got: %v", err)
	}
	if err := tlsCfg.VerifyPeerCertificate([][]byte{rogueID.CertDER}, nil); !errors.Is(err, ErrUntrustedPeerCert) {
		t.Fatalf("expected ErrUntrustedPeerCert for rogue cert, got: %v", err)
	}
}
