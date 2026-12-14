package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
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

	// POST /api/send-text while unpaired -> 409 Conflict, no history item recorded.
	unpairedResp, err := http.Post(ts.URL+"/api/send-text", "application/json", strings.NewReader(`{"text":"hello flick"}`))
	if err != nil {
		t.Fatalf("POST /api/send-text (unpaired) failed: %v", err)
	}
	var unpairedErr errorBody
	_ = json.NewDecoder(unpairedResp.Body).Decode(&unpairedErr)
	unpairedResp.Body.Close()
	if unpairedResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when unpaired, got %d", unpairedResp.StatusCode)
	}
	if unpairedErr.Error != "no paired device — pair a phone first" {
		t.Fatalf("unexpected unpaired error: %q", unpairedErr.Error)
	}
	if len(state.Snapshot().History) != 0 {
		t.Fatalf("expected no history recorded while unpaired, got %d items", len(state.Snapshot().History))
	}

	// POST /api/send-text while paired but offline -> 409 Conflict, no history item recorded.
	state.mu.Lock()
	state.pairedPeer = &protocol.PairedPeer{
		DeviceID:   "and-pixel9",
		DeviceName: "Pixel 9 Pro",
		Platform:   "android",
	}
	state.mu.Unlock()
	offlineResp, err := http.Post(ts.URL+"/api/send-text", "application/json", strings.NewReader(`{"text":"hello flick"}`))
	if err != nil {
		t.Fatalf("POST /api/send-text (offline) failed: %v", err)
	}
	var offlineErr errorBody
	_ = json.NewDecoder(offlineResp.Body).Decode(&offlineErr)
	offlineResp.Body.Close()
	if offlineResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when offline, got %d", offlineResp.StatusCode)
	}
	if offlineErr.Error != "phone is offline — open Flick on your phone to send text" {
		t.Fatalf("unexpected offline error: %q", offlineErr.Error)
	}
	if len(state.Snapshot().History) != 0 {
		t.Fatalf("expected no history recorded while offline, got %d items", len(state.Snapshot().History))
	}

	// POST /api/send-text while paired and online -> 200 OK.
	state.activeConns.Store(1)
	sendResp, err := http.Post(ts.URL+"/api/send-text", "application/json", strings.NewReader(`{"text":"hello flick"}`))
	if err != nil {
		t.Fatalf("POST /api/send-text failed: %v", err)
	}
	defer sendResp.Body.Close()
	if sendResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/send-text when connected, got %d", sendResp.StatusCode)
	}
	var item protocol.TransferHistoryItem
	if err := json.NewDecoder(sendResp.Body).Decode(&item); err != nil {
		t.Fatalf("decode sent item: %v", err)
	}
	if item.PreviewText != "hello flick" || item.Direction != "outgoing" {
		t.Fatalf("unexpected sent item: %+v", item)
	}
}

type mockClipboard struct {
	mu          sync.Mutex
	writes      []string
	imageWrites [][]byte
	fileWrites  [][]string
	writeErr    error
}

func (m *mockClipboard) ReadText() (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.writes) == 0 {
		return "", false, nil
	}
	return m.writes[len(m.writes)-1], false, nil
}

func (m *mockClipboard) ReadImage() ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.imageWrites) == 0 {
		return nil, false, nil
	}
	last := m.imageWrites[len(m.imageWrites)-1]
	cp := make([]byte, len(last))
	copy(cp, last)
	return cp, false, nil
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

func (m *mockClipboard) WriteImage(pngBytes []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writeErr != nil {
		return m.writeErr
	}
	cp := make([]byte, len(pngBytes))
	copy(cp, pngBytes)
	m.imageWrites = append(m.imageWrites, cp)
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

func (m *mockClipboard) ImageWrites() [][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([][]byte, len(m.imageWrites))
	for i, w := range m.imageWrites {
		cp := make([]byte, len(w))
		copy(cp, w)
		out[i] = cp
	}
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

type chunkedSlowReader struct {
	data      []byte
	offset    int
	chunkSize int
	delay     time.Duration
}

func (r *chunkedSlowReader) Read(p []byte) (int, error) {
	if r.offset >= len(r.data) {
		return 0, io.EOF
	}
	if r.offset > 0 && r.delay > 0 {
		time.Sleep(r.delay)
	}
	end := r.offset + r.chunkSize
	if end > len(r.data) {
		end = len(r.data)
	}
	n := copy(p, r.data[r.offset:end])
	r.offset += n
	return n, nil
}

func TestUploadLiveProgressAndClearing(t *testing.T) {
	serverConfigDir := t.TempDir()
	saveDir := t.TempDir()
	phoneDir := t.TempDir()

	state, err := NewAppState("127.0.0.1", 0, serverConfigDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}
	state.ProgressThrottle = 15 * time.Millisecond
	state.Clipboard = &mockClipboard{}

	phoneID, err := crypto.LoadOrCreateIdentity(phoneDir, "127.0.0.1")
	if err != nil {
		t.Fatalf("phone identity failed: %v", err)
	}
	if err := state.TrustStore.UpsertPeer(protocol.PairedPeer{
		DeviceID:        phoneID.DeviceID,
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

	uiSub := state.subscribeUI()
	defer state.unsubscribeUI(uiSub)
	outSub := state.subscribeOutbound()
	defer state.unsubscribeOutbound(outSub)

	payload := bytes.Repeat([]byte("flick-stream-chunk-"), 8192) // ~155 KB
	hash := protocol.SHA256Hex(payload)

	reader := &chunkedSlowReader{
		data:      payload,
		chunkSize: 32 * 1024,
		delay:     20 * time.Millisecond,
	}

	req, err := http.NewRequest(
		http.MethodPut,
		"https://"+rawLn.Addr().String()+"/upload/demo-video.mp4?id=tx-progress-1&sha256="+hash,
		reader,
	)
	if err != nil {
		t.Fatalf("NewRequest failed: %v", err)
	}
	req.ContentLength = int64(len(payload))

	pairedHTTP := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: buildPinnedClientTLSConfig(state.CertFingerprint, phoneID),
		},
		Timeout: 5 * time.Second,
	}

	resp, err := pairedHTTP.Do(req)
	if err != nil {
		t.Fatalf("PUT upload failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	// Verify activeTransfer is cleared after upload finishes.
	if snap := state.Snapshot(); snap.ActiveTransfer != nil {
		t.Fatalf("expected ActiveTransfer to be nil after completion, got %+v", snap.ActiveTransfer)
	}

	// Verify at least one snapshot update carried a non-zero ActiveTransfer with speed > 0.
	sawActiveUI := false
drainUI:
	for {
		select {
		case raw := <-uiSub:
			var snap protocol.DesktopSnapshot
			if err := json.Unmarshal(raw, &snap); err == nil && snap.ActiveTransfer != nil {
				if snap.ActiveTransfer.ID == "tx-progress-1" &&
					snap.ActiveTransfer.BytesTransferred > 0 &&
					snap.ActiveTransfer.SpeedBytesPerSec > 0 {
					sawActiveUI = true
				}
			}
		default:
			break drainUI
		}
	}
	if !sawActiveUI {
		t.Fatalf("expected at least one UI snapshot with live ActiveTransfer progress and speed")
	}

	// Verify at least one transfer_progress ControlFrame was broadcast.
	sawProgressFrame := false
drainOut:
	for {
		select {
		case raw := <-outSub:
			var frame protocol.ControlFrame
			if err := json.Unmarshal([]byte(raw), &frame); err == nil && frame.Type == "transfer_progress" {
				if frame.ID == "tx-progress-1" && frame.BytesTransferred > 0 && frame.SpeedBytesPerSec > 0 {
					sawProgressFrame = true
				}
			}
		default:
			break drainOut
		}
	}
	if !sawProgressFrame {
		t.Fatalf("expected at least one transfer_progress broadcast frame")
	}
}

func makeTestPNG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode failed: %v", err)
	}
	return buf.Bytes()
}

func TestInlineImageClipboardSyncAndEchoSuppression(t *testing.T) {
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

	// 1. Incoming clip_image from Android auto-saves to Downloads/Flick/, writes image to clipboard, and records history.
	incomingPNG := makeTestPNG(t, 124, 58, 237)
	incomingHash := protocol.SHA256Hex(incomingPNG)
	inFrame := protocol.ControlFrame{
		Type:           "clip_image",
		ID:             "img-in-1",
		OriginDeviceID: "and-pixel9",
		MimeType:       "image/png",
		FileName:       "pixel-shot.png",
		DataBase64:     base64.StdEncoding.EncodeToString(incomingPNG),
		SizeBytes:      int64(len(incomingPNG)),
		SHA256:         incomingHash,
		TimestampMs:    protocol.NowMs(),
	}
	if err := wsConn.WriteJSON(inFrame); err != nil {
		t.Fatalf("write incoming clip_image failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if len(mockClip.ImageWrites()) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected incoming clip_image to call Clipboard.WriteImage")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if got := mockClip.ImageWrites()[0]; !bytes.Equal(got, incomingPNG) {
		t.Fatalf("Clipboard.WriteImage payload mismatch")
	}

	// Verify auto-saved file on disk and history item.
	time.Sleep(25 * time.Millisecond)
	snap := state.Snapshot()
	if len(snap.History) != 1 {
		t.Fatalf("expected 1 history item, got %d", len(snap.History))
	}
	item := snap.History[0]
	if item.ID != "img-in-1" || item.Kind != "image" || item.Direction != "incoming" || !item.CopiedToClipboard {
		t.Fatalf("unexpected incoming image history item: %+v", item)
	}
	if item.FileName != "pixel-shot.png" || item.SavedPath == "" {
		t.Fatalf("expected saved file metadata, got %+v", item)
	}
	savedBytes, err := os.ReadFile(item.SavedPath)
	if err != nil || !bytes.Equal(savedBytes, incomingPNG) {
		t.Fatalf("saved image content mismatch: err=%v", err)
	}

	// 2. EchoGuard MUST suppress local WM_CLIPBOARDUPDATE fired by our own incoming image write.
	if _, synced := state.HandleLocalClipboardChange(clipboard.Event{ImagePNG: incomingPNG}); synced {
		t.Fatalf("expected EchoGuard to suppress echo of recently received image")
	}

	// 3. Corrupted SHA-256 incoming clip_image MUST be rejected.
	badHashFrame := inFrame
	badHashFrame.ID = "img-bad-hash"
	badHashFrame.SHA256 = "deadbeef"
	if err := wsConn.WriteJSON(badHashFrame); err != nil {
		t.Fatalf("write bad-hash clip_image failed: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if len(mockClip.ImageWrites()) != 1 {
		t.Fatalf("expected corrupted sha256 clip_image to be rejected")
	}

	// 4. Outgoing local screenshot <= 2 MB broadcasts clip_image over Control Lane and records history.
	outgoingPNG := makeTestPNG(t, 16, 185, 129)
	outgoingHash := protocol.SHA256Hex(outgoingPNG)
	outItem, synced := state.HandleLocalClipboardChange(clipboard.Event{ImagePNG: outgoingPNG})
	if !synced || outItem.Kind != "image" || outItem.Direction != "outgoing" {
		t.Fatalf("expected outgoing image sync, got synced=%v item=%+v", synced, outItem)
	}

	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var pushed protocol.ControlFrame
	if err := wsConn.ReadJSON(&pushed); err != nil {
		t.Fatalf("expected clip_image frame on Control Lane, read failed: %v", err)
	}
	if pushed.Type != "clip_image" || pushed.SHA256 != outgoingHash || pushed.SizeBytes != int64(len(outgoingPNG)) {
		t.Fatalf("unexpected outgoing clip_image ControlFrame: %+v", pushed)
	}
	decodedPushed, err := base64.StdEncoding.DecodeString(pushed.DataBase64)
	if err != nil || !bytes.Equal(decodedPushed, outgoingPNG) {
		t.Fatalf("outgoing clip_image base64 payload mismatch: err=%v", err)
	}

	// 5. Outgoing local image > 2 MB MUST NOT be sent over Control Lane.
	oversized := make([]byte, protocol.MaxInlineImageBytes+1)
	if _, synced := state.HandleLocalClipboardChange(clipboard.Event{ImagePNG: oversized}); synced {
		t.Fatalf("expected > 2 MB image to be excluded from inline Control Lane")
	}

	// 6. POST /api/copy on an image history item writes image via WriteImage and suppresses echo.
	uiSrv := httptest.NewServer(state.UIHandler())
	defer uiSrv.Close()

	copyResp, err := http.Post(uiSrv.URL+"/api/copy", "application/json", strings.NewReader(`{"id":"img-in-1"}`))
	if err != nil {
		t.Fatalf("POST /api/copy failed: %v", err)
	}
	copyResp.Body.Close()
	if copyResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from /api/copy on image, got %d", copyResp.StatusCode)
	}
	if writes := mockClip.ImageWrites(); len(writes) != 2 || !bytes.Equal(writes[1], incomingPNG) {
		t.Fatalf("expected /api/copy to call WriteImage with saved PNG, got %d writes", len(writes))
	}
	if _, synced := state.HandleLocalClipboardChange(clipboard.Event{ImagePNG: incomingPNG}); synced {
		t.Fatalf("expected /api/copy on image to suppress echo back to peer")
	}
}

func TestOutgoingFileStreamingDownloadAndCompletion(t *testing.T) {
	serverConfigDir := t.TempDir()
	saveDir := t.TempDir()
	phoneDir := t.TempDir()

	state, err := NewAppState("127.0.0.1", 0, serverConfigDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}
	state.PingInitialWait = 10 * time.Second
	state.PingInterval = 10 * time.Second
	state.ProgressThrottle = 1 * time.Millisecond

	serverTLSCfg, err := crypto.BuildServerTLSConfig(state.Identity, state.TrustStore)
	if err != nil {
		t.Fatalf("BuildServerTLSConfig failed: %v", err)
	}
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	tlsLn := tls.NewListener(rawLn, serverTLSCfg)
	lanSrv := &http.Server{Handler: state.LANHandler()}
	go func() {
		_ = lanSrv.Serve(tlsLn)
	}()
	defer lanSrv.Close()

	uiSrv := httptest.NewServer(state.UIHandler())
	defer uiSrv.Close()

	addr := rawLn.Addr().String()
	baseURL := "https://" + addr

	phoneID, err := crypto.LoadOrCreateIdentity(phoneDir, "127.0.0.1")
	if err != nil {
		t.Fatalf("phone identity failed: %v", err)
	}

	// Pair phone first.
	qr := state.CreatePairingQR()
	pairReq := protocol.PairRequest{
		PairingToken: qr.PairingToken,
		DeviceID:     phoneID.DeviceID,
		DeviceName:   "Pixel 9 Pro",
		Platform:     "android",
		CertPEM:      string(phoneID.CertPEM),
	}
	pairBody, _ := json.Marshal(pairReq)
	anonClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: buildPinnedClientTLSConfig(state.CertFingerprint, nil),
		},
		Timeout: 5 * time.Second,
	}
	pairResp, err := anonClient.Post(baseURL+"/pair", "application/json", bytes.NewReader(pairBody))
	if err != nil {
		t.Fatalf("POST /pair failed: %v", err)
	}
	pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /pair, got %d", pairResp.StatusCode)
	}

	// Connect mTLS WebSocket Control Lane.
	mtlsTLS := buildPinnedClientTLSConfig(state.CertFingerprint, phoneID)
	dialer := websocket.Dialer{
		TLSClientConfig:  mtlsTLS,
		HandshakeTimeout: 3 * time.Second,
	}
	wsConn, _, err := dialer.Dial("wss://"+addr+"/ws", nil)
	if err != nil {
		t.Fatalf("mTLS WebSocket dial failed: %v", err)
	}
	defer wsConn.Close()

	hello := protocol.ControlFrame{
		Type:            "hello",
		ProtocolVersion: protocol.ProtocolVersion,
		DeviceID:        phoneID.DeviceID,
		DeviceName:      "Pixel 9 Pro",
		Platform:        "android",
	}
	if err := wsConn.WriteJSON(hello); err != nil {
		t.Fatalf("send hello failed: %v", err)
	}

	// Wait briefly so the server registers the WS subscriber.
	time.Sleep(30 * time.Millisecond)

	// 1. Desktop UI streams a 512 KB file to POST /api/send-file.
	payload := bytes.Repeat([]byte("FLICK-STREAM-CHUNK-0123456789ABCDEF"), 15000) // ~525 KB
	expectedHash := protocol.SHA256Hex(payload)

	sendReq, err := http.NewRequest(
		http.MethodPost,
		uiSrv.URL+"/api/send-file?fileName=demo%20report.pdf&mimeType=application%2Fpdf",
		bytes.NewReader(payload),
	)
	if err != nil {
		t.Fatalf("build send-file request failed: %v", err)
	}
	sendReq.Header.Set("Content-Type", "application/octet-stream")
	sendResp, err := http.DefaultClient.Do(sendReq)
	if err != nil {
		t.Fatalf("POST /api/send-file failed: %v", err)
	}
	defer sendResp.Body.Close()
	if sendResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted from /api/send-file, got %d", sendResp.StatusCode)
	}

	var staged stagedFileResponse
	if err := json.NewDecoder(sendResp.Body).Decode(&staged); err != nil {
		t.Fatalf("decode send-file response failed: %v", err)
	}
	if staged.ID == "" || staged.FileName != "demo report.pdf" || staged.SizeBytes != int64(len(payload)) || staged.SHA256 != expectedHash {
		t.Fatalf("unexpected stagedFileResponse: %+v", staged)
	}

	// Capture temp file path to verify cleanup later.
	state.stagingMu.Lock()
	stagedEntry := state.stagedTransfers[staged.ID]
	state.stagingMu.Unlock()
	if stagedEntry == nil {
		t.Fatalf("expected staged transfer %s to be registered", staged.ID)
	}
	tempPath := stagedEntry.TempPath
	if _, err := os.Stat(tempPath); err != nil {
		t.Fatalf("expected staging temp file to exist at %s: %v", tempPath, err)
	}

	// 2. Android receives file_offer ControlFrame over /ws.
	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var offer protocol.ControlFrame
	if err := wsConn.ReadJSON(&offer); err != nil {
		t.Fatalf("expected file_offer on /ws, read failed: %v", err)
	}
	if offer.Type != "file_offer" || offer.ID != staged.ID || offer.FileName != "demo report.pdf" ||
		offer.MimeType != "application/pdf" || offer.SizeBytes != int64(len(payload)) || offer.SHA256 != expectedHash {
		t.Fatalf("unexpected file_offer frame: %+v", offer)
	}

	// 3. Unauthorized client without mTLS cert MUST be rejected on GET /download/{id}.
	unauthResp, err := anonClient.Get(baseURL + "/download/" + staged.ID)
	if err != nil {
		t.Fatalf("anonymous GET /download failed unexpectedly: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for unauthenticated /download, got %d", unauthResp.StatusCode)
	}

	// 4. Paired Android streams GET /download/{id} over mTLS.
	mtlsClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: mtlsTLS,
		},
		Timeout: 5 * time.Second,
	}
	dlResp, err := mtlsClient.Get(baseURL + "/download/" + staged.ID)
	if err != nil {
		t.Fatalf("mTLS GET /download failed: %v", err)
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /download, got %d", dlResp.StatusCode)
	}
	if gotHash := dlResp.Header.Get("X-Flick-SHA256"); gotHash != expectedHash {
		t.Fatalf("expected X-Flick-SHA256=%s, got %s", expectedHash, gotHash)
	}
	if gotName := dlResp.Header.Get("X-Flick-FileName"); gotName != "demo report.pdf" {
		t.Fatalf("expected X-Flick-FileName=%q, got %q", "demo report.pdf", gotName)
	}
	if gotCT := dlResp.Header.Get("Content-Type"); gotCT != "application/pdf" {
		t.Fatalf("expected Content-Type=application/pdf, got %q", gotCT)
	}

	downloaded, err := io.ReadAll(dlResp.Body)
	if err != nil {
		t.Fatalf("failed reading download body: %v", err)
	}
	if !bytes.Equal(downloaded, payload) {
		t.Fatalf("downloaded bytes mismatch: got %d bytes, want %d", len(downloaded), len(payload))
	}

	// Snapshot should reflect outgoing activeTransfer progress before transfer_complete.
	snapDuring := state.Snapshot()
	if snapDuring.ActiveTransfer == nil || snapDuring.ActiveTransfer.ID != staged.ID || snapDuring.ActiveTransfer.Direction != "outgoing" {
		t.Fatalf("expected outgoing ActiveTransfer during download, got %+v", snapDuring.ActiveTransfer)
	}
	if snapDuring.ActiveTransfer.BytesTransferred != int64(len(payload)) {
		t.Fatalf("expected BytesTransferred=%d, got %d", len(payload), snapDuring.ActiveTransfer.BytesTransferred)
	}

	// 5. Android sends transfer_complete over /ws -> history recorded, activeTransfer cleared, temp file removed.
	complete := protocol.ControlFrame{
		Type:              "transfer_complete",
		ID:                staged.ID,
		SavedPath:         "Download/Flick/demo report.pdf",
		CopiedToClipboard: false,
		ElapsedMs:         42,
		SHA256Verified:    true,
	}
	if err := wsConn.WriteJSON(complete); err != nil {
		t.Fatalf("send transfer_complete failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap := state.Snapshot()
		if snap.ActiveTransfer == nil && len(snap.History) > 0 && snap.History[0].ID == staged.ID {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	snapAfter := state.Snapshot()
	if snapAfter.ActiveTransfer != nil {
		t.Fatalf("expected ActiveTransfer to be cleared after transfer_complete, got %+v", snapAfter.ActiveTransfer)
	}
	if len(snapAfter.History) == 0 || snapAfter.History[0].ID != staged.ID {
		t.Fatalf("expected outgoing history item for %s, got %+v", staged.ID, snapAfter.History)
	}
	hist := snapAfter.History[0]
	if hist.Direction != "outgoing" || hist.Kind != "file" || hist.FileName != "demo report.pdf" ||
		hist.SizeBytes != int64(len(payload)) || hist.ElapsedMs != 42 || hist.SpeedBytesPerSec == nil || *hist.SpeedBytesPerSec == 0 {
		t.Fatalf("unexpected outgoing history item: %+v", hist)
	}
	if _, err := os.Stat(tempPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected staging temp file %s to be deleted after transfer_complete, stat err=%v", tempPath, err)
	}

	// Subsequent download of completed transfer returns 404.
	goneResp, err := mtlsClient.Get(baseURL + "/download/" + staged.ID)
	if err != nil {
		t.Fatalf("GET /download after completion failed: %v", err)
	}
	goneResp.Body.Close()
	if goneResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after transfer_complete cleanup, got %d", goneResp.StatusCode)
	}

	// 6. transfer_failed cleans up staging file and clears activeTransfer without adding history.
	failReq, _ := http.NewRequest(http.MethodPost, uiSrv.URL+"/api/send-file?fileName=broken.bin", bytes.NewReader([]byte("partial")))
	failReq.Header.Set("Content-Type", "application/octet-stream")
	failResp, err := http.DefaultClient.Do(failReq)
	if err != nil {
		t.Fatalf("POST /api/send-file (fail case) failed: %v", err)
	}
	var failStaged stagedFileResponse
	_ = json.NewDecoder(failResp.Body).Decode(&failStaged)
	failResp.Body.Close()

	state.stagingMu.Lock()
	failTempPath := state.stagedTransfers[failStaged.ID].TempPath
	state.stagingMu.Unlock()

	// Drain the file_offer frame.
	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var drainOffer protocol.ControlFrame
	_ = wsConn.ReadJSON(&drainOffer)

	if err := wsConn.WriteJSON(protocol.ControlFrame{
		Type:   "transfer_failed",
		ID:     failStaged.ID,
		Reason: "sha256 mismatch",
	}); err != nil {
		t.Fatalf("send transfer_failed failed: %v", err)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(failTempPath); errors.Is(err, os.ErrNotExist) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(failTempPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected failed staging temp file to be deleted, err=%v", err)
	}
	if snap := state.Snapshot(); snap.ActiveTransfer != nil {
		t.Fatalf("expected ActiveTransfer cleared on transfer_failed, got %+v", snap.ActiveTransfer)
	}

	// 7. Oversized POST /api/send-file returns 413 Request Entity Too Large.
	state.MaxUploadBytes = 64
	tooBigReq, _ := http.NewRequest(http.MethodPost, uiSrv.URL+"/api/send-file?fileName=huge.bin", bytes.NewReader(bytes.Repeat([]byte("A"), 128)))
	tooBigReq.Header.Set("Content-Type", "application/octet-stream")
	tooBigResp, err := http.DefaultClient.Do(tooBigReq)
	if err != nil {
		t.Fatalf("POST /api/send-file (oversized) failed: %v", err)
	}
	tooBigResp.Body.Close()
	if tooBigResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 Request Entity Too Large, got %d", tooBigResp.StatusCode)
	}
}

func TestUnpairRevokesTrustAndClosesControlSocket(t *testing.T) {
	serverConfigDir := t.TempDir()
	saveDir := t.TempDir()
	phoneDir := t.TempDir()

	state, err := NewAppState("127.0.0.1", 0, serverConfigDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}
	state.PingInitialWait = 10 * time.Second
	state.PingInterval = 10 * time.Second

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

	uiSrv := httptest.NewServer(state.UIHandler())
	defer uiSrv.Close()

	addr := rawLn.Addr().String()
	baseURL := "https://" + addr

	phoneID, err := crypto.LoadOrCreateIdentity(phoneDir, "127.0.0.1")
	if err != nil {
		t.Fatalf("phone identity failed: %v", err)
	}

	// 1. Pair the phone via POST /pair so paired_peers.json and pairedPeer are populated.
	qr := state.CreatePairingQR()
	anonClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: buildPinnedClientTLSConfig(state.CertFingerprint, nil),
		},
		Timeout: 3 * time.Second,
	}
	pairBody, _ := json.Marshal(protocol.PairRequest{
		PairingToken: qr.PairingToken,
		DeviceID:     "and-pixel9",
		DeviceName:   "Pixel 9 Pro",
		Platform:     "android",
		CertPEM:      phoneID.CertPEM,
	})
	pairResp, err := anonClient.Post(baseURL+"/pair", "application/json", bytes.NewReader(pairBody))
	if err != nil {
		t.Fatalf("POST /pair failed: %v", err)
	}
	pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /pair, got %d", pairResp.StatusCode)
	}

	// 2. Connect on /ws and verify snapshot reports status="connected".
	dialer := websocket.Dialer{
		TLSClientConfig:  buildPinnedClientTLSConfig(state.CertFingerprint, phoneID),
		HandshakeTimeout: 3 * time.Second,
	}
	wsConn, _, err := dialer.Dial("wss://"+addr+"/ws", nil)
	if err != nil {
		t.Fatalf("paired mTLS WebSocket dial failed: %v", err)
	}
	defer wsConn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for {
		snap := state.Snapshot()
		if snap.Connection.Status == "connected" && snap.Connection.Peer != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected snapshot status=connected with non-nil peer, got %+v", snap.Connection)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 3. POST /api/unpair returns 204, closes live /ws, clears paired_peers.json, resets snapshot.
	unpairResp, err := http.Post(uiSrv.URL+"/api/unpair", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/unpair failed: %v", err)
	}
	unpairResp.Body.Close()
	if unpairResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from /api/unpair, got %d", unpairResp.StatusCode)
	}

	// Live /ws must be closed promptly by the server.
	_ = wsConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := wsConn.ReadMessage(); err == nil {
		t.Fatalf("expected live /ws to close after unpair, but ReadMessage succeeded")
	}

	// paired_peers.json must be empty.
	rawPeers, err := os.ReadFile(filepath.Join(serverConfigDir, "paired_peers.json"))
	if err != nil {
		t.Fatalf("failed to read paired_peers.json: %v", err)
	}
	var storedPeers []crypto.StoredPeer
	if err := json.Unmarshal(rawPeers, &storedPeers); err != nil {
		t.Fatalf("failed to decode paired_peers.json: %v", err)
	}
	if len(storedPeers) != 0 {
		t.Fatalf("expected paired_peers.json to be empty after unpair, got %d entries", len(storedPeers))
	}

	// Snapshot must report status="unpaired" with Peer == nil.
	snapAfter := state.Snapshot()
	if snapAfter.Connection.Status != "unpaired" {
		t.Fatalf("expected snapshot status=unpaired after unpair, got %q", snapAfter.Connection.Status)
	}
	if snapAfter.Connection.Peer != nil {
		t.Fatalf("expected snapshot peer=nil after unpair, got %+v", snapAfter.Connection.Peer)
	}
	if snapAfter.Paused {
		t.Fatalf("expected snapshot paused=false after unpair")
	}

	// 4. Subsequent /ws dial with the old client cert must fail the TLS handshake.
	redialConn, redialResp, redialErr := dialer.Dial("wss://"+addr+"/ws", nil)
	if redialErr == nil {
		redialConn.Close()
		t.Fatalf("expected TLS handshake failure when redialing with revoked client cert")
	}
	if redialResp != nil {
		redialResp.Body.Close()
		t.Fatalf("expected TLS handshake error (nil HTTP response), got HTTP %d", redialResp.StatusCode)
	}
}

func TestPersistentHistoryRebeamAndClear(t *testing.T) {
	configDir := t.TempDir()
	saveDir := t.TempDir()

	state, err := NewAppState("127.0.0.1", 0, configDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}

	// 1. Add 25 items and verify max 20 cap + persistence across NewAppState restart.
	for i := 1; i <= 25; i++ {
		state.SendText("snippet-" + string(rune('A'+(i%26))) + "-" + time.Now().Format("150405"))
	}
	if got := len(state.Snapshot().History); got != protocol.MaxHistoryItems {
		t.Fatalf("expected %d history items in memory, got %d", protocol.MaxHistoryItems, got)
	}
	topBeforeRestart := state.Snapshot().History[0]

	// Also add a file history item pointing to a real file on disk.
	filePath := filepath.Join(saveDir, "report.txt")
	if err := os.WriteFile(filePath, []byte("quarterly-report-body"), 0o644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}
	fileItem := protocol.TransferHistoryItem{
		ID:                "file-item-1",
		Direction:         "incoming",
		Kind:              "file",
		PeerName:          "Pixel 9 Pro",
		FileName:          "report.txt",
		SizeBytes:         21,
		SavedPath:         filePath,
		ElapsedMs:         5,
		CopiedToClipboard: true,
		TimestampMs:       protocol.NowMs(),
	}
	state.prependHistory(fileItem)

	// Reload AppState from the same configDir to verify persistence.
	reloaded, err := NewAppState("127.0.0.1", 0, configDir, saveDir)
	if err != nil {
		t.Fatalf("reloaded NewAppState failed: %v", err)
	}
	reloadedHist := reloaded.Snapshot().History
	if len(reloadedHist) != protocol.MaxHistoryItems {
		t.Fatalf("expected %d persisted history items after restart, got %d", protocol.MaxHistoryItems, len(reloadedHist))
	}
	if reloadedHist[0].ID != fileItem.ID || reloadedHist[0].SavedPath != filePath {
		t.Fatalf("expected top persisted item to be %q, got %+v", fileItem.ID, reloadedHist[0])
	}
	if reloadedHist[1].ID != topBeforeRestart.ID || reloadedHist[1].PreviewText != topBeforeRestart.PreviewText {
		t.Fatalf("expected second persisted item to match %q, got %+v", topBeforeRestart.ID, reloadedHist[1])
	}

	uiSrv := httptest.NewServer(reloaded.UIHandler())
	defer uiSrv.Close()

	// Subscribe to outbound Control Lane frames to verify re-beam broadcasts.
	outbound := reloaded.subscribeOutbound()
	defer reloaded.unsubscribeOutbound(outbound)

	// 1b. POST /api/rebeam while unpaired -> 409 Conflict and no outbound frame.
	rebeamTextBody, _ := json.Marshal(map[string]string{"id": topBeforeRestart.ID})
	unpairedRebeamResp, err := http.Post(uiSrv.URL+"/api/rebeam", "application/json", bytes.NewReader(rebeamTextBody))
	if err != nil {
		t.Fatalf("POST /api/rebeam (unpaired) failed: %v", err)
	}
	var unpairedRebeamErr errorBody
	_ = json.NewDecoder(unpairedRebeamResp.Body).Decode(&unpairedRebeamErr)
	unpairedRebeamResp.Body.Close()
	if unpairedRebeamResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for unpaired re-beam, got %d", unpairedRebeamResp.StatusCode)
	}
	if unpairedRebeamErr.Error != "no paired device — pair a phone first" {
		t.Fatalf("unexpected unpaired re-beam error: %q", unpairedRebeamErr.Error)
	}

	// 1c. POST /api/rebeam while paired but offline -> 409 Conflict and no outbound frame.
	reloaded.mu.Lock()
	reloaded.pairedPeer = &protocol.PairedPeer{
		DeviceID:   "and-pixel9",
		DeviceName: "Pixel 9 Pro",
		Platform:   "android",
	}
	reloaded.mu.Unlock()
	offlineRebeamResp, err := http.Post(uiSrv.URL+"/api/rebeam", "application/json", bytes.NewReader(rebeamTextBody))
	if err != nil {
		t.Fatalf("POST /api/rebeam (offline) failed: %v", err)
	}
	var offlineRebeamErr errorBody
	_ = json.NewDecoder(offlineRebeamResp.Body).Decode(&offlineRebeamErr)
	offlineRebeamResp.Body.Close()
	if offlineRebeamResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for offline re-beam, got %d", offlineRebeamResp.StatusCode)
	}
	if offlineRebeamErr.Error != "phone is offline — open Flick on your phone to re-beam" {
		t.Fatalf("unexpected offline re-beam error: %q", offlineRebeamErr.Error)
	}
	select {
	case raw := <-outbound:
		t.Fatalf("expected no outbound frame while offline, got %s", raw)
	default:
	}

	// Mark peer online for successful re-beam assertions below.
	reloaded.activeConns.Store(1)

	// 2. POST /api/rebeam for text -> 200 OK and broadcasts clip_text.
	resp, err := http.Post(uiSrv.URL+"/api/rebeam", "application/json", bytes.NewReader(rebeamTextBody))
	if err != nil {
		t.Fatalf("POST /api/rebeam (text) failed: %v", err)
	}
	var rebeamedText protocol.TransferHistoryItem
	if err := json.NewDecoder(resp.Body).Decode(&rebeamedText); err != nil {
		resp.Body.Close()
		t.Fatalf("failed to decode re-beamed text response: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for text re-beam, got %d", resp.StatusCode)
	}
	if rebeamedText.PreviewText != topBeforeRestart.PreviewText {
		t.Fatalf("expected re-beamed previewText %q, got %q", topBeforeRestart.PreviewText, rebeamedText.PreviewText)
	}
	select {
	case raw := <-outbound:
		var frame protocol.ControlFrame
		if err := json.Unmarshal([]byte(raw), &frame); err != nil || frame.Type != "clip_text" || frame.Text != topBeforeRestart.PreviewText {
			t.Fatalf("unexpected outbound frame for text re-beam: %s", raw)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("timed out waiting for clip_text frame on re-beam")
	}

	// 3. POST /api/rebeam for existing file -> 202 Accepted and broadcasts file_offer.
	rebeamFileBody, _ := json.Marshal(map[string]string{"id": fileItem.ID})
	resp, err = http.Post(uiSrv.URL+"/api/rebeam", "application/json", bytes.NewReader(rebeamFileBody))
	if err != nil {
		t.Fatalf("POST /api/rebeam (file) failed: %v", err)
	}
	var staged stagedFileResponse
	if err := json.NewDecoder(resp.Body).Decode(&staged); err != nil {
		resp.Body.Close()
		t.Fatalf("failed to decode re-beamed file response: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 for file re-beam, got %d", resp.StatusCode)
	}
	if staged.FileName != "report.txt" || staged.SizeBytes != 21 {
		t.Fatalf("unexpected staged file response: %+v", staged)
	}
	select {
	case raw := <-outbound:
		var frame protocol.ControlFrame
		if err := json.Unmarshal([]byte(raw), &frame); err != nil || frame.Type != "file_offer" || frame.FileName != "report.txt" {
			t.Fatalf("unexpected outbound frame for file re-beam: %s", raw)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("timed out waiting for file_offer frame on re-beam")
	}

	// 4. Delete the file from disk -> POST /api/rebeam must return 404 with clear message.
	if err := os.Remove(filePath); err != nil {
		t.Fatalf("failed to remove test file: %v", err)
	}
	resp, err = http.Post(uiSrv.URL+"/api/rebeam", "application/json", bytes.NewReader(rebeamFileBody))
	if err != nil {
		t.Fatalf("POST /api/rebeam (missing file) failed: %v", err)
	}
	var errResp errorBody
	_ = json.NewDecoder(resp.Body).Decode(&errResp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for deleted file re-beam, got %d", resp.StatusCode)
	}
	if errResp.Error != "file no longer exists on disk" {
		t.Fatalf("expected 'file no longer exists on disk', got %q", errResp.Error)
	}

	// 5. DELETE /api/history -> 204 No Content and persists empty history across restart.
	delReq, err := http.NewRequest(http.MethodDelete, uiSrv.URL+"/api/history", nil)
	if err != nil {
		t.Fatalf("NewRequest DELETE failed: %v", err)
	}
	delReq.Header.Set("X-Flick-Client", "1")
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /api/history failed: %v", err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from DELETE /api/history, got %d", delResp.StatusCode)
	}
	if got := len(reloaded.Snapshot().History); got != 0 {
		t.Fatalf("expected empty history after DELETE, got %d", got)
	}

	reloadedAfterClear, err := NewAppState("127.0.0.1", 0, configDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState after clear failed: %v", err)
	}
	if got := len(reloadedAfterClear.Snapshot().History); got != 0 {
		t.Fatalf("expected 0 persisted history items after clear + restart, got %d", got)
	}
}

func TestAutoStartAndOpenFileAPI(t *testing.T) {
	configDir := t.TempDir()
	saveDir := t.TempDir()

	state, err := NewAppState("127.0.0.1", 0, configDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}

	autoStartEnabled := false
	state.GetAutoStart = func() bool { return autoStartEnabled }
	state.SetAutoStart = func(enabled bool) error {
		autoStartEnabled = enabled
		return nil
	}

	var openedPath string
	state.OpenFile = func(path string) error {
		openedPath = path
		return nil
	}

	uiSrv := httptest.NewServer(state.UIHandler())
	defer uiSrv.Close()

	// 1. Default snapshot has autoStart=false.
	if state.Snapshot().AutoStart {
		t.Fatalf("expected initial AutoStart=false")
	}

	// 2. POST /api/autostart {enabled:true} updates state, notifies UI, and returns 204.
	sub := state.subscribeUI()
	defer state.unsubscribeUI(sub)

	resp, err := http.Post(uiSrv.URL+"/api/autostart", "application/json", strings.NewReader(`{"enabled":true}`))
	if err != nil {
		t.Fatalf("POST /api/autostart enable failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from /api/autostart, got %d", resp.StatusCode)
	}
	if !state.Snapshot().AutoStart {
		t.Fatalf("expected Snapshot().AutoStart=true after enable")
	}
	select {
	case raw := <-sub:
		var snap protocol.DesktopSnapshot
		if err := json.Unmarshal(raw, &snap); err != nil || !snap.AutoStart {
			t.Fatalf("expected SSE snapshot with autoStart=true, got %s (err=%v)", string(raw), err)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("timed out waiting for SSE notification after /api/autostart")
	}

	// Disable again and verify snapshot reflects false.
	resp, err = http.Post(uiSrv.URL+"/api/autostart", "application/json", strings.NewReader(`{"enabled":false}`))
	if err != nil {
		t.Fatalf("POST /api/autostart disable failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from /api/autostart disable, got %d", resp.StatusCode)
	}
	if state.Snapshot().AutoStart {
		t.Fatalf("expected Snapshot().AutoStart=false after disable")
	}

	// 3. POST /api/open-file opens an existing file and returns 204.
	filePath := filepath.Join(saveDir, "design-spec.pdf")
	if err := os.WriteFile(filePath, []byte("%PDF-1.4 mock"), 0o644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}
	state.prependHistory(protocol.TransferHistoryItem{
		ID:                "open-file-1",
		Direction:         "incoming",
		Kind:              "file",
		PeerName:          "Pixel 9 Pro",
		FileName:          "design-spec.pdf",
		SizeBytes:         13,
		SavedPath:         filePath,
		ElapsedMs:         4,
		CopiedToClipboard: true,
		TimestampMs:       protocol.NowMs(),
	})

	resp, err = http.Post(uiSrv.URL+"/api/open-file", "application/json", strings.NewReader(`{"id":"open-file-1"}`))
	if err != nil {
		t.Fatalf("POST /api/open-file failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from /api/open-file, got %d", resp.StatusCode)
	}
	if openedPath != filePath {
		t.Fatalf("expected OpenFile to be called with %q, got %q", filePath, openedPath)
	}

	// 4. Delete the file from disk -> POST /api/open-file returns 404.
	if err := os.Remove(filePath); err != nil {
		t.Fatalf("failed to remove test file: %v", err)
	}
	resp, err = http.Post(uiSrv.URL+"/api/open-file", "application/json", strings.NewReader(`{"id":"open-file-1"}`))
	if err != nil {
		t.Fatalf("POST /api/open-file (missing file) failed: %v", err)
	}
	var errResp errorBody
	_ = json.NewDecoder(resp.Body).Decode(&errResp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for missing file on /api/open-file, got %d", resp.StatusCode)
	}
	if errResp.Error != "file no longer exists on disk" {
		t.Fatalf("expected 'file no longer exists on disk', got %q", errResp.Error)
	}
}

func TestLocalUISecurityHardening(t *testing.T) {
	configDir := t.TempDir()
	saveDir := t.TempDir()
	outsideDir := t.TempDir()

	state, err := NewAppState("127.0.0.1", 0, configDir, saveDir)
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}
	state.OpenFile = func(string) error { return nil }
	state.RevealFile = func(string) error { return nil }

	uiSrv := httptest.NewServer(state.UIHandler())
	defer uiSrv.Close()

	// 1. Host header DNS rebinding protection: Host: evil.com -> 403.
	hostReq, _ := http.NewRequest(http.MethodGet, uiSrv.URL+"/api/snapshot", nil)
	hostReq.Host = "evil.com:41732"
	hostResp, err := http.DefaultClient.Do(hostReq)
	if err != nil {
		t.Fatalf("GET /api/snapshot (evil host) failed: %v", err)
	}
	hostResp.Body.Close()
	if hostResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Host: evil.com, got %d", hostResp.StatusCode)
	}

	// 2. Origin header check: Origin: https://evil.com -> 403.
	originReq, _ := http.NewRequest(http.MethodGet, uiSrv.URL+"/api/snapshot", nil)
	originReq.Header.Set("Origin", "https://evil.com")
	originResp, err := http.DefaultClient.Do(originReq)
	if err != nil {
		t.Fatalf("GET /api/snapshot (evil origin) failed: %v", err)
	}
	originResp.Body.Close()
	if originResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Origin: https://evil.com, got %d", originResp.StatusCode)
	}

	// 3. Sec-Fetch-Site: cross-site -> 403.
	sfsReq, _ := http.NewRequest(http.MethodGet, uiSrv.URL+"/api/snapshot", nil)
	sfsReq.Header.Set("Sec-Fetch-Site", "cross-site")
	sfsResp, err := http.DefaultClient.Do(sfsReq)
	if err != nil {
		t.Fatalf("GET /api/snapshot (cross-site) failed: %v", err)
	}
	sfsResp.Body.Close()
	if sfsResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site: cross-site, got %d", sfsResp.StatusCode)
	}

	// 4. CSRF simple-POST with Content-Type: text/plain and no X-Flick-Client -> 403.
	csrfReq, _ := http.NewRequest(http.MethodPost, uiSrv.URL+"/api/unpair", strings.NewReader("ignored"))
	csrfReq.Header.Set("Content-Type", "text/plain")
	csrfResp, err := http.DefaultClient.Do(csrfReq)
	if err != nil {
		t.Fatalf("POST /api/unpair (text/plain) failed: %v", err)
	}
	csrfResp.Body.Close()
	if csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for text/plain POST /api/unpair without X-Flick-Client, got %d", csrfResp.StatusCode)
	}

	// 5. SavedPath outside SaveDir -> 403 on /api/open-file, /api/reveal, /api/rebeam, /api/copy.
	state.mu.Lock()
	state.pairedPeer = &protocol.PairedPeer{
		DeviceID:   "and-pixel9",
		DeviceName: "Pixel 9 Pro",
		Platform:   "android",
	}
	state.mu.Unlock()
	state.activeConns.Store(1)

	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret"), 0o644); err != nil {
		t.Fatalf("failed to write outside file: %v", err)
	}
	state.prependHistory(protocol.TransferHistoryItem{
		ID:          "outside-1",
		Direction:   "incoming",
		Kind:        "file",
		PeerName:    "Pixel 9 Pro",
		FileName:    "secret.txt",
		SizeBytes:   10,
		SavedPath:   outsideFile,
		TimestampMs: protocol.NowMs(),
	})

	for _, ep := range []string{"/api/open-file", "/api/reveal", "/api/rebeam", "/api/copy"} {
		resp, err := http.Post(uiSrv.URL+ep, "application/json", strings.NewReader(`{"id":"outside-1"}`))
		if err != nil {
			t.Fatalf("POST %s failed: %v", ep, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for SavedPath outside SaveDir on %s, got %d", ep, resp.StatusCode)
		}
	}

	// 6. Executable extension (.bat) inside SaveDir -> 403 on /api/open-file.
	batFile := filepath.Join(saveDir, "payload.bat")
	if err := os.WriteFile(batFile, []byte("@echo off\r\n"), 0o644); err != nil {
		t.Fatalf("failed to write bat file: %v", err)
	}
	state.prependHistory(protocol.TransferHistoryItem{
		ID:          "exec-bat-1",
		Direction:   "incoming",
		Kind:        "file",
		PeerName:    "Pixel 9 Pro",
		FileName:    "payload.bat",
		SizeBytes:   11,
		SavedPath:   batFile,
		TimestampMs: protocol.NowMs(),
	})
	execResp, err := http.Post(uiSrv.URL+"/api/open-file", "application/json", strings.NewReader(`{"id":"exec-bat-1"}`))
	if err != nil {
		t.Fatalf("POST /api/open-file (.bat) failed: %v", err)
	}
	execResp.Body.Close()
	if execResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for .bat file on /api/open-file, got %d", execResp.StatusCode)
	}

	// 7. Windows reserved device names sanitized in SanitizeFileName.
	if got := SanitizeFileName("CON.txt"); got != "_CON.txt" {
		t.Fatalf("SanitizeFileName(%q) = %q, want %q", "CON.txt", got, "_CON.txt")
	}
	if got := SanitizeFileName("NUL"); got != "_NUL" {
		t.Fatalf("SanitizeFileName(%q) = %q, want %q", "NUL", got, "_NUL")
	}
}
