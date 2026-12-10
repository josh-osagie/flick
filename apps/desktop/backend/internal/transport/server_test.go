package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"flick/backend/internal/clipboard"
	"flick/backend/internal/crypto"
	"flick/backend/internal/protocol"
)

func buildPinnedClientTLSConfig(expectedServerFP string, clientID *crypto.DeviceIdentity) *tls.Config {
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // Pinning is enforced manually via VerifyPeerCertificate.
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("server presented no certificate")
			}
			got := crypto.ComputeCertFingerprint(rawCerts[0])
			if !strings.EqualFold(got, expectedServerFP) {
				return errors.New("server certificate fingerprint mismatch")
			}
			return nil
		},
	}
	if clientID != nil {
		cert, err := clientID.TLSCertificate()
		if err != nil {
			panic(err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg
}

func TestEndToEndMTLSHandshakePairingAndControlLane(t *testing.T) {
	serverConfigDir := t.TempDir()
	saveDir := t.TempDir()
	phoneDir := t.TempDir()
	rogueDir := t.TempDir()

	state, err := NewAppState("127.0.0.1", 0, serverConfigDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}
	state.PingInitialWait = 40 * time.Millisecond
	state.PingInterval = 5 * time.Second

	serverTLSCfg, err := crypto.BuildServerTLSConfig(state.Identity, state.TrustStore)
	if err != nil {
		t.Fatalf("BuildServerTLSConfig failed: %v", err)
	}

	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	tlsLn := tls.NewListener(rawLn, serverTLSCfg)
	srv := &http.Server{Handler: state.LANHandler()}
	go func() {
		_ = srv.Serve(tlsLn)
	}()
	defer srv.Close()

	addr := rawLn.Addr().String()
	baseURL := "https://" + addr

	phoneID, err := crypto.LoadOrCreateIdentity(phoneDir, "127.0.0.1")
	if err != nil {
		t.Fatalf("phone identity failed: %v", err)
	}
	rogueID, err := crypto.LoadOrCreateIdentity(rogueDir, "127.0.0.1")
	if err != nil {
		t.Fatalf("rogue identity failed: %v", err)
	}

	// 1. Unpaired rogue device presenting a client cert MUST be rejected during the TLS 1.3 handshake.
	rogueClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: buildPinnedClientTLSConfig(state.CertFingerprint, rogueID),
		},
		Timeout: 3 * time.Second,
	}
	if resp, err := rogueClient.Get(baseURL + "/ws"); err == nil {
		resp.Body.Close()
		t.Fatalf("expected TLS handshake rejection for unpaired client cert, but got HTTP %d", resp.StatusCode)
	}

	// 2. Client without a client cert can establish server-auth TLS, but /ws returns 403 Forbidden.
	anonClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: buildPinnedClientTLSConfig(state.CertFingerprint, nil),
		},
		Timeout: 3 * time.Second,
	}
	wsNoCertResp, err := anonClient.Get(baseURL + "/ws")
	if err != nil {
		t.Fatalf("server-auth TLS request to /ws failed unexpectedly: %v", err)
	}
	wsNoCertResp.Body.Close()
	if wsNoCertResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for /ws without client cert, got %d", wsNoCertResp.StatusCode)
	}

	// 3. Issue QR pairing payload and test /pair validation + success + single-use replay rejection.
	qr := state.CreatePairingQR()
	if qr.CertFingerprint != state.CertFingerprint {
		t.Fatalf("QR certFingerprint mismatch")
	}

	// Invalid PEM cert -> 400
	badCertBody, _ := json.Marshal(protocol.PairRequest{
		PairingToken: qr.PairingToken,
		DeviceID:     "and-pixel9",
		DeviceName:   "Pixel 9 Pro",
		Platform:     "android",
		CertPEM:      "not-a-valid-pem",
	})
	resp, err := anonClient.Post(baseURL+"/pair", "application/json", bytes.NewReader(badCertBody))
	if err != nil {
		t.Fatalf("POST /pair (bad cert) failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid cert PEM, got %d", resp.StatusCode)
	}

	// Valid /pair -> 200 OK
	validPairBody, _ := json.Marshal(protocol.PairRequest{
		PairingToken: qr.PairingToken,
		DeviceID:     "and-pixel9",
		DeviceName:   "Pixel 9 Pro",
		Platform:     "android",
		CertPEM:      phoneID.CertPEM,
	})
	pairResp, err := anonClient.Post(baseURL+"/pair", "application/json", bytes.NewReader(validPairBody))
	if err != nil {
		t.Fatalf("POST /pair failed: %v", err)
	}
	defer pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(pairResp.Body)
		t.Fatalf("expected 200 OK from /pair, got %d: %s", pairResp.StatusCode, string(body))
	}
	var parsedPair protocol.PairResponse
	if err := json.NewDecoder(pairResp.Body).Decode(&parsedPair); err != nil {
		t.Fatalf("decode PairResponse failed: %v", err)
	}
	if parsedPair.CertFingerprint != state.CertFingerprint || parsedPair.DeviceID != state.DeviceID {
		t.Fatalf("unexpected PairResponse: %+v", parsedPair)
	}

	// Reusing the same pairing token -> 401 Unauthorized
	replayResp, err := anonClient.Post(baseURL+"/pair", "application/json", bytes.NewReader(validPairBody))
	if err != nil {
		t.Fatalf("POST /pair replay failed: %v", err)
	}
	replayResp.Body.Close()
	if replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized on token replay, got %d", replayResp.StatusCode)
	}

	// 4. Now-paired phone connects to wss://<addr>/ws with mTLS client cert and completes ping/pong RTT.
	dialer := websocket.Dialer{
		TLSClientConfig:  buildPinnedClientTLSConfig(state.CertFingerprint, phoneID),
		HandshakeTimeout: 3 * time.Second,
	}
	wsConn, httpResp, err := dialer.Dial("wss://"+addr+"/ws", nil)
	if err != nil {
		t.Fatalf("paired mTLS WebSocket dial failed: %v (resp=%v)", err, httpResp)
	}
	defer wsConn.Close()

	// Send hello frame.
	hello := protocol.ControlFrame{
		Type:            "hello",
		ProtocolVersion: protocol.ProtocolVersion,
		DeviceID:        "and-pixel9",
		DeviceName:      "Pixel 9 Pro",
		Platform:        "android",
	}
	if err := wsConn.WriteJSON(hello); err != nil {
		t.Fatalf("write hello failed: %v", err)
	}

	// Wait for server-initiated ping and reply with pong so server measures RTT.
	_ = wsConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var serverFrame protocol.ControlFrame
	if err := wsConn.ReadJSON(&serverFrame); err != nil {
		t.Fatalf("failed reading server ping frame: %v", err)
	}
	if serverFrame.Type != "ping" {
		t.Fatalf("expected server ping frame, got %+v", serverFrame)
	}
	pong := protocol.ControlFrame{
		Type:         "pong",
		Seq:          serverFrame.Seq,
		SentAtMs:     serverFrame.SentAtMs,
		ReceivedAtMs: protocol.NowMs(),
	}
	if err := wsConn.WriteJSON(pong); err != nil {
		t.Fatalf("write pong failed: %v", err)
	}

	// Also verify client-initiated ping -> server pong.
	clientPing := protocol.ControlFrame{
		Type:     "ping",
		Seq:      99,
		SentAtMs: protocol.NowMs(),
	}
	if err := wsConn.WriteJSON(clientPing); err != nil {
		t.Fatalf("write client ping failed: %v", err)
	}
	var serverPong protocol.ControlFrame
	if err := wsConn.ReadJSON(&serverPong); err != nil {
		t.Fatalf("failed reading server pong frame: %v", err)
	}
	if serverPong.Type != "pong" || serverPong.Seq != 99 {
		t.Fatalf("expected server pong seq=99, got %+v", serverPong)
	}

	// Verify server recorded live latencyMs and connected status.
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := state.LatencyMs(); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected server latencyMs to be populated after pong")
		}
		time.Sleep(15 * time.Millisecond)
	}

	snap := state.Snapshot()
	if snap.Connection.Status != "connected" {
		t.Fatalf("expected snapshot status=connected, got %q", snap.Connection.Status)
	}
	if snap.Connection.LatencyMs == nil {
		t.Fatalf("expected non-nil snapshot latencyMs")
	}

	// 5. Verify paired mTLS Bulk Data Lane upload with SHA-256 verification.
	pairedHTTP := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: buildPinnedClientTLSConfig(state.CertFingerprint, phoneID),
		},
		Timeout: 3 * time.Second,
	}
	payload := []byte("flick-mtls-bulk-lane-payload")
	expectedHash := protocol.SHA256Hex(payload)

	req, err := http.NewRequest(http.MethodPut, baseURL+"/upload/report.txt?sha256="+expectedHash, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("new upload request: %v", err)
	}
	upResp, err := pairedHTTP.Do(req)
	if err != nil {
		t.Fatalf("PUT /upload failed: %v", err)
	}
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /upload, got %d", upResp.StatusCode)
	}

	savedBytes, err := os.ReadFile(filepath.Join(saveDir, "report.txt"))
	if err != nil {
		t.Fatalf("read saved upload failed: %v", err)
	}
	if !bytes.Equal(savedBytes, payload) {
		t.Fatalf("saved upload content mismatch")
	}

	// Bad SHA-256 -> 422 Unprocessable Entity
	badReq, _ := http.NewRequest(http.MethodPut, baseURL+"/upload/corrupt.txt?sha256=deadbeef", bytes.NewReader(payload))
	badUpResp, err := pairedHTTP.Do(badReq)
	if err != nil {
		t.Fatalf("PUT /upload (bad sha256) failed: %v", err)
	}
	badUpResp.Body.Close()
	if badUpResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for sha256 mismatch, got %d", badUpResp.StatusCode)
	}
}

func TestLocalUIAPI(t *testing.T) {
	state, err := NewAppState("192.168.1.42", protocol.DefaultLANPort, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}
	ts := httptest.NewServer(state.UIHandler())
	defer ts.Close()

	// GET /api/snapshot
	resp, err := http.Get(ts.URL + "/api/snapshot")
	if err != nil {
		t.Fatalf("GET /api/snapshot failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "http://localhost:1420" {
		t.Fatalf("unexpected CORS header: %q", got)
	}
	var snap protocol.DesktopSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snap.LANIP != "192.168.1.42" || snap.LANPort != protocol.DefaultLANPort {
		t.Fatalf("unexpected snapshot LAN info: %+v", snap)
	}

	// POST /api/pairing-qr
	qrResp, err := http.Post(ts.URL+"/api/pairing-qr", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/pairing-qr failed: %v", err)
	}
	defer qrResp.Body.Close()
	var qr protocol.QrPairingPayload
	if err := json.NewDecoder(qrResp.Body).Decode(&qr); err != nil {
		t.Fatalf("decode qr: %v", err)
	}
	if qr.V != protocol.ProtocolVersion || len(qr.PairingToken) != 64 {
		t.Fatalf("unexpected QR payload: %+v", qr)
	}

	// POST /api/pause
	pauseResp, err := http.Post(ts.URL+"/api/pause", "application/json", strings.NewReader(`{"paused":true}`))
	if err != nil {
		t.Fatalf("POST /api/pause failed: %v", err)
	}
	pauseResp.Body.Close()
	if pauseResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from /api/pause, got %d", pauseResp.StatusCode)
	}
	if !state.Snapshot().Paused {
		t.Fatalf("expected state to be paused")
	}

	// POST /api/send-text
	sendResp, err := http.Post(ts.URL+"/api/send-text", "application/json", strings.NewReader(`{"text":"hello flick"}`))
	if err != nil {
		t.Fatalf("POST /api/send-text failed: %v", err)
	}
	defer sendResp.Body.Close()
	var item protocol.TransferHistoryItem
	if err := json.NewDecoder(sendResp.Body).Decode(&item); err != nil {
		t.Fatalf("decode sent item: %v", err)
	}
	if item.PreviewText != "hello flick" || item.Direction != "outgoing" {
		t.Fatalf("unexpected sent item: %+v", item)
	}
}

type mockClipboard struct {
	mu         sync.Mutex
	writes     []string
	fileWrites [][]string
	writeErr   error
}

func (m *mockClipboard) ReadText() (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.writes) == 0 {
		return "", false, nil
	}
	return m.writes[len(m.writes)-1], false, nil
}

func (m *mockClipboard) WriteText(text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writeErr != nil {
		return m.writeErr
	}
	m.writes = append(m.writes, text)
	return nil
}

func (m *mockClipboard) WriteFiles(paths []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writeErr != nil {
		return m.writeErr
	}
	cp := make([]string, len(paths))
	copy(cp, paths)
	m.fileWrites = append(m.fileWrites, cp)
	return nil
}

func (m *mockClipboard) Watch(ctx context.Context, _ func(clipboard.Event)) error {
	<-ctx.Done()
	return nil
}

func (m *mockClipboard) Writes() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.writes))
	copy(out, m.writes)
	return out
}

func (m *mockClipboard) FileWrites() [][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([][]string, len(m.fileWrites))
	for i, w := range m.fileWrites {
		cp := make([]string, len(w))
		copy(cp, w)
		out[i] = cp
	}
	return out
}

func TestClipboardSyncEchoSuppressionPauseAndAPICopy(t *testing.T) {
	serverConfigDir := t.TempDir()
	saveDir := t.TempDir()
	phoneDir := t.TempDir()

	state, err := NewAppState("127.0.0.1", 0, serverConfigDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}
	mockClip := &mockClipboard{}
	state.Clipboard = mockClip
	state.PingInitialWait = 10 * time.Second
	state.PingInterval = 10 * time.Second

	phoneID, err := crypto.LoadOrCreateIdentity(phoneDir, "127.0.0.1")
	if err != nil {
		t.Fatalf("phone identity failed: %v", err)
	}
	if err := state.TrustStore.UpsertPeer(protocol.PairedPeer{
		DeviceID:        "and-pixel9",
		DeviceName:      "Pixel 9 Pro",
		Platform:        "android",
		CertFingerprint: phoneID.CertFingerprint,
		PairedAtMs:      protocol.NowMs(),
	}, phoneID.CertPEM); err != nil {
		t.Fatalf("UpsertPeer failed: %v", err)
	}

	serverTLSCfg, err := crypto.BuildServerTLSConfig(state.Identity, state.TrustStore)
	if err != nil {
		t.Fatalf("BuildServerTLSConfig failed: %v", err)
	}
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	tlsLn := tls.NewListener(rawLn, serverTLSCfg)
	srv := &http.Server{Handler: state.LANHandler()}
	go func() { _ = srv.Serve(tlsLn) }()
	defer srv.Close()

	dialer := websocket.Dialer{
		TLSClientConfig:  buildPinnedClientTLSConfig(state.CertFingerprint, phoneID),
		HandshakeTimeout: 3 * time.Second,
	}
	wsConn, _, err := dialer.Dial("wss://"+rawLn.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatalf("mTLS WebSocket dial failed: %v", err)
	}
	defer wsConn.Close()

	// 1. Incoming clip_text from Android writes to Windows clipboard and records history.
	incomingText := "https://flick.lan/incoming-from-android"
	inFrame := protocol.ControlFrame{
		Type:           "clip_text",
		ID:             "in-1",
		OriginDeviceID: "and-pixel9",
		Text:           incomingText,
		SHA256:         protocol.SHA256Hex([]byte(incomingText)),
		TimestampMs:    protocol.NowMs(),
	}
	if err := wsConn.WriteJSON(inFrame); err != nil {
		t.Fatalf("write incoming clip_text failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if len(mockClip.Writes()) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected incoming clip_text to call Clipboard.WriteText")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := mockClip.Writes()[0]; got != incomingText {
		t.Fatalf("clipboard write mismatch: got %q, want %q", got, incomingText)
	}

	// Wait briefly for history prepend.
	time.Sleep(20 * time.Millisecond)
	snap := state.Snapshot()
	if len(snap.History) != 1 || snap.History[0].ID != "in-1" || !snap.History[0].CopiedToClipboard {
		t.Fatalf("unexpected history after incoming clip_text: %+v", snap.History)
	}

	// 2. EchoGuard MUST suppress local WM_CLIPBOARDUPDATE fired by our own incoming write.
	if _, synced := state.HandleLocalClipboardChange(clipboard.Event{Text: incomingText}); synced {
		t.Fatalf("expected EchoGuard to suppress echo of recently received text")
	}

	// 3. Sensitive clipboard items MUST never be synced.
	if _, synced := state.HandleLocalClipboardChange(clipboard.Event{
		Text:        "super-secret-password",
		IsSensitive: true,
	}); synced {
		t.Fatalf("expected sensitive clipboard item to be ignored")
	}

	// 4. Pause Sync halts both outgoing and incoming clipboard sync.
	state.SetPaused(true)
	if _, synced := state.HandleLocalClipboardChange(clipboard.Event{Text: "while-paused-outgoing"}); synced {
		t.Fatalf("expected outgoing clipboard change to be ignored while paused")
	}
	pausedIn := protocol.ControlFrame{
		Type:           "clip_text",
		ID:             "in-paused",
		OriginDeviceID: "and-pixel9",
		Text:           "while-paused-incoming",
		SHA256:         protocol.SHA256Hex([]byte("while-paused-incoming")),
		TimestampMs:    protocol.NowMs(),
	}
	if err := wsConn.WriteJSON(pausedIn); err != nil {
		t.Fatalf("write paused incoming clip_text failed: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if len(mockClip.Writes()) != 1 {
		t.Fatalf("expected no clipboard write while paused, got %v", mockClip.Writes())
	}

	// 5. Resuming Pause Sync restores outgoing broadcast over Control Lane.
	state.SetPaused(false)
	outText := "copied-on-windows-ctrl-c"
	item, synced := state.HandleLocalClipboardChange(clipboard.Event{Text: outText})
	if !synced || item.PreviewText != outText || item.Direction != "outgoing" {
		t.Fatalf("expected outgoing clipboard sync after resume, got synced=%v item=%+v", synced, item)
	}

	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var pushed protocol.ControlFrame
	if err := wsConn.ReadJSON(&pushed); err != nil {
		t.Fatalf("expected clip_text frame on Control Lane, read failed: %v", err)
	}
	if pushed.Type != "clip_text" || pushed.Text != outText || pushed.SHA256 != protocol.SHA256Hex([]byte(outText)) {
		t.Fatalf("unexpected outgoing ControlFrame: %+v", pushed)
	}

	// 6. POST /api/copy writes history item text to Windows clipboard and suppresses echo.
	uiSrv := httptest.NewServer(state.UIHandler())
	defer uiSrv.Close()

	copyResp, err := http.Post(uiSrv.URL+"/api/copy", "application/json", strings.NewReader(`{"id":"in-1"}`))
	if err != nil {
		t.Fatalf("POST /api/copy failed: %v", err)
	}
	copyResp.Body.Close()
	if copyResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from /api/copy, got %d", copyResp.StatusCode)
	}
	if writes := mockClip.Writes(); len(writes) != 2 || writes[1] != incomingText {
		t.Fatalf("expected /api/copy to write %q to clipboard, got %v", incomingText, writes)
	}
	if _, synced := state.HandleLocalClipboardChange(clipboard.Event{Text: incomingText}); synced {
		t.Fatalf("expected /api/copy to suppress echo back to peer")
	}

	// Unknown ID -> 404 Not Found.
	notFoundResp, err := http.Post(uiSrv.URL+"/api/copy", "application/json", strings.NewReader(`{"id":"does-not-exist"}`))
	if err != nil {
		t.Fatalf("POST /api/copy (unknown) failed: %v", err)
	}
	notFoundResp.Body.Close()
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown history id, got %d", notFoundResp.StatusCode)
	}
}

func TestSanitizeFileNameAndCollisionResolution(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"report.pdf", "report.pdf"},
		{"../../etc/passwd", "passwd"},
		{`..\..\Windows\System32\cmd.exe`, "cmd.exe"},
		{"foo/bar/my photo (1).jpg", "my photo (1).jpg"},
		{"a\x00b\x1fc.txt", "abc.txt"},
		{"bad:name*?.txt", "bad_name__.txt"},
		{"..", "flick_file.bin"},
		{".", "flick_file.bin"},
		{"   ", "flick_file.bin"},
		{"foo/bar/..", "flick_file.bin"},
	}

	for _, tc := range cases {
		if got := SanitizeFileName(tc.in); got != tc.want {
			t.Errorf("SanitizeFileName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	dir := t.TempDir()
	name1, path1, err := ResolveCollisionPath(dir, "report.pdf")
	if err != nil || name1 != "report.pdf" {
		t.Fatalf("first collision check failed: name=%q err=%v", name1, err)
	}
	if err := os.WriteFile(path1, []byte("v1"), 0o644); err != nil {
		t.Fatalf("write v1 failed: %v", err)
	}

	name2, path2, err := ResolveCollisionPath(dir, "report.pdf")
	if err != nil || name2 != "report (1).pdf" {
		t.Fatalf("second collision check failed: name=%q err=%v", name2, err)
	}
	if err := os.WriteFile(path2, []byte("v2"), 0o644); err != nil {
		t.Fatalf("write v2 failed: %v", err)
	}

	name3, _, err := ResolveCollisionPath(dir, "report.pdf")
	if err != nil || name3 != "report (2).pdf" {
		t.Fatalf("third collision check failed: name=%q err=%v", name3, err)
	}
}

func TestStreamingUploadCFHDROPIntegrityCollisionsAndLocalAPI(t *testing.T) {
	serverConfigDir := t.TempDir()
	saveDir := t.TempDir()
	phoneDir := t.TempDir()

	state, err := NewAppState("127.0.0.1", 0, serverConfigDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}
	mockClip := &mockClipboard{}
	state.Clipboard = mockClip
	state.PingInitialWait = 10 * time.Second
	state.PingInterval = 10 * time.Second
	state.MaxUploadBytes = 1024 // Small cap to test 413 cleanly.

	var revealedPaths []string
	state.RevealFile = func(path string) error {
		revealedPaths = append(revealedPaths, path)
		return nil
	}

	phoneID, err := crypto.LoadOrCreateIdentity(phoneDir, "127.0.0.1")
	if err != nil {
		t.Fatalf("phone identity failed: %v", err)
	}
	if err := state.TrustStore.UpsertPeer(protocol.PairedPeer{
		DeviceID:        "and-pixel9",
		DeviceName:      "Pixel 9 Pro",
		Platform:        "android",
		CertFingerprint: phoneID.CertFingerprint,
		PairedAtMs:      protocol.NowMs(),
	}, phoneID.CertPEM); err != nil {
		t.Fatalf("UpsertPeer failed: %v", err)
	}

	serverTLSCfg, err := crypto.BuildServerTLSConfig(state.Identity, state.TrustStore)
	if err != nil {
		t.Fatalf("BuildServerTLSConfig failed: %v", err)
	}
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	tlsLn := tls.NewListener(rawLn, serverTLSCfg)
	srv := &http.Server{Handler: state.LANHandler()}
	go func() { _ = srv.Serve(tlsLn) }()
	defer srv.Close()

	baseURL := "https://" + rawLn.Addr().String()
	pairedHTTP := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: buildPinnedClientTLSConfig(state.CertFingerprint, phoneID),
		},
		Timeout: 5 * time.Second,
	}

	// Connect Control Lane to observe transfer_complete broadcast.
	dialer := websocket.Dialer{
		TLSClientConfig:  buildPinnedClientTLSConfig(state.CertFingerprint, phoneID),
		HandshakeTimeout: 3 * time.Second,
	}
	wsConn, _, err := dialer.Dial("wss://"+rawLn.Addr().String()+"/ws", nil)
	if err != nil {
		t.Fatalf("mTLS WebSocket dial failed: %v", err)
	}
	defer wsConn.Close()

	// 1. Corrupted SHA-256 upload MUST reject with 422 and leave ZERO temp/partial files.
	corruptPayload := []byte("corrupted-stream-data")
	badReq, _ := http.NewRequest(http.MethodPut, baseURL+"/upload/corrupt.pdf?sha256=deadbeef", bytes.NewReader(corruptPayload))
	badResp, err := pairedHTTP.Do(badReq)
	if err != nil {
		t.Fatalf("PUT corrupt upload failed: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for corrupted SHA-256, got %d", badResp.StatusCode)
	}
	entries, err := os.ReadDir(saveDir)
	if err != nil {
		t.Fatalf("ReadDir(saveDir) failed: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected zero files in saveDir after 422 mismatch, found %d", len(entries))
	}

	// 2. Oversized upload exceeding MaxUploadBytes MUST reject with 413 and leave ZERO temp files.
	tooBig := bytes.Repeat([]byte("A"), 2048)
	bigReq, _ := http.NewRequest(http.MethodPut, baseURL+"/upload/huge.bin", bytes.NewReader(tooBig))
	bigResp, err := pairedHTTP.Do(bigReq)
	if err != nil {
		t.Fatalf("PUT oversized upload failed: %v", err)
	}
	bigResp.Body.Close()
	if bigResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 Payload Too Large, got %d", bigResp.StatusCode)
	}
	entries, _ = os.ReadDir(saveDir)
	if len(entries) != 0 {
		t.Fatalf("expected zero files in saveDir after 413 rejection, found %d", len(entries))
	}

	// 3. Valid mTLS streaming upload verifies SHA-256, saves cleanly, calls WriteFiles, records speed & history, and broadcasts transfer_complete.
	payload1 := []byte("valid-streaming-pdf-payload-v1")
	hash1 := protocol.SHA256Hex(payload1)
	req1, _ := http.NewRequest(http.MethodPut, baseURL+"/upload/report.pdf?sha256="+hash1+"&id=tx-file-1", bytes.NewReader(payload1))
	resp1, err := pairedHTTP.Do(req1)
	if err != nil {
		t.Fatalf("PUT valid upload failed: %v", err)
	}
	var item1 protocol.TransferHistoryItem
	if err := json.NewDecoder(resp1.Body).Decode(&item1); err != nil {
		resp1.Body.Close()
		t.Fatalf("decode upload response item failed: %v", err)
	}
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK for valid upload, got %d", resp1.StatusCode)
	}
	if item1.ID != "tx-file-1" || item1.FileName != "report.pdf" || !item1.CopiedToClipboard {
		t.Fatalf("unexpected upload history item: %+v", item1)
	}
	if item1.ElapsedMs < 1 || item1.SpeedBytesPerSec == nil || *item1.SpeedBytesPerSec == 0 {
		t.Fatalf("expected positive ElapsedMs and SpeedBytesPerSec, got elapsed=%d speed=%v", item1.ElapsedMs, item1.SpeedBytesPerSec)
	}

	expectedPath1, _ := filepath.Abs(filepath.Join(saveDir, "report.pdf"))
	if item1.SavedPath != expectedPath1 {
		t.Fatalf("SavedPath = %q, want %q", item1.SavedPath, expectedPath1)
	}
	if gotBytes, err := os.ReadFile(expectedPath1); err != nil || !bytes.Equal(gotBytes, payload1) {
		t.Fatalf("saved file content mismatch: err=%v", err)
	}

	fileWrites := mockClip.FileWrites()
	if len(fileWrites) != 1 || len(fileWrites[0]) != 1 || fileWrites[0][0] != expectedPath1 {
		t.Fatalf("expected Clipboard.WriteFiles([%q]), got %#v", expectedPath1, fileWrites)
	}

	// Verify transfer_complete frame broadcast over Control Lane.
	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var completeFrame protocol.ControlFrame
	if err := wsConn.ReadJSON(&completeFrame); err != nil {
		t.Fatalf("failed reading transfer_complete frame: %v", err)
	}
	if completeFrame.Type != "transfer_complete" || completeFrame.ID != "tx-file-1" ||
		completeFrame.SavedPath != expectedPath1 || !completeFrame.CopiedToClipboard || !completeFrame.SHA256Verified {
		t.Fatalf("unexpected transfer_complete frame: %+v", completeFrame)
	}

	// 4. Second upload with same filename resolves collision to "report (1).pdf".
	payload2 := []byte("valid-streaming-pdf-payload-v2")
	hash2 := protocol.SHA256Hex(payload2)
	req2, _ := http.NewRequest(http.MethodPut, baseURL+"/upload/report.pdf?sha256="+hash2+"&id=tx-file-2", bytes.NewReader(payload2))
	resp2, err := pairedHTTP.Do(req2)
	if err != nil {
		t.Fatalf("PUT colliding upload failed: %v", err)
	}
	var item2 protocol.TransferHistoryItem
	if err := json.NewDecoder(resp2.Body).Decode(&item2); err != nil {
		resp2.Body.Close()
		t.Fatalf("decode colliding upload response failed: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || item2.FileName != "report (1).pdf" {
		t.Fatalf("expected collision filename 'report (1).pdf', got status=%d item=%+v", resp2.StatusCode, item2)
	}
	expectedPath2, _ := filepath.Abs(filepath.Join(saveDir, "report (1).pdf"))
	if fileWrites = mockClip.FileWrites(); len(fileWrites) != 2 || fileWrites[1][0] != expectedPath2 {
		t.Fatalf("expected second Clipboard.WriteFiles([%q]), got %#v", expectedPath2, fileWrites)
	}

	// 5. Local UI API: POST /api/copy on file item calls WriteFiles, POST /api/reveal reveals file or 404s if deleted.
	uiSrv := httptest.NewServer(state.UIHandler())
	defer uiSrv.Close()

	copyFileResp, err := http.Post(uiSrv.URL+"/api/copy", "application/json", strings.NewReader(`{"id":"tx-file-1"}`))
	if err != nil {
		t.Fatalf("POST /api/copy (file) failed: %v", err)
	}
	copyFileResp.Body.Close()
	if copyFileResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from POST /api/copy (file), got %d", copyFileResp.StatusCode)
	}
	if fileWrites = mockClip.FileWrites(); len(fileWrites) != 3 || fileWrites[2][0] != expectedPath1 {
		t.Fatalf("expected /api/copy to call WriteFiles([%q]), got %#v", expectedPath1, fileWrites)
	}

	revealResp, err := http.Post(uiSrv.URL+"/api/reveal", "application/json", strings.NewReader(`{"id":"tx-file-1"}`))
	if err != nil {
		t.Fatalf("POST /api/reveal failed: %v", err)
	}
	revealResp.Body.Close()
	if revealResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from POST /api/reveal, got %d", revealResp.StatusCode)
	}
	if len(revealedPaths) != 1 || revealedPaths[0] != expectedPath1 {
		t.Fatalf("expected RevealFile(%q), got %#v", expectedPath1, revealedPaths)
	}

	// Delete file from disk -> POST /api/reveal MUST return 404.
	if err := os.Remove(expectedPath1); err != nil {
		t.Fatalf("remove saved file failed: %v", err)
	}
	missingResp, err := http.Post(uiSrv.URL+"/api/reveal", "application/json", strings.NewReader(`{"id":"tx-file-1"}`))
	if err != nil {
		t.Fatalf("POST /api/reveal (missing) failed: %v", err)
	}
	missingResp.Body.Close()
	if missingResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 from POST /api/reveal when file deleted, got %d", missingResp.StatusCode)
	}
}
