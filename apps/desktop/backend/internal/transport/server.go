package transport

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"flick/backend/internal/clipboard"
	"flick/backend/internal/crypto"
	"flick/backend/internal/logging"
	"flick/backend/internal/protocol"
)

type errorBody struct {
	Error string `json:"error"`
}

type AppState struct {
	DeviceID        string
	DeviceName      string
	CertFingerprint string
	Identity        *crypto.DeviceIdentity
	TrustStore      *crypto.PeerTrustStore
	PairingTokens   *crypto.PairingTokenStore
	LANIP           string
	LANPort         int
	SaveDir         string
	PingInitialWait time.Duration
	PingInterval    time.Duration
	MaxUploadBytes  int64
	Clipboard       clipboard.Engine
	RevealFile      func(path string) error
	Logger          *slog.Logger

	mu          sync.RWMutex
	uploadMu    sync.Mutex
	paused      bool
	pairedPeer  *protocol.PairedPeer
	latencyMs   *int64
	history     []protocol.TransferHistoryItem
	echoGuard   *protocol.EchoGuard
	activeConns atomic.Int64

	subMu       sync.Mutex
	subscribers map[chan string]struct{}

	uiSubMu       sync.Mutex
	uiSubscribers map[chan []byte]struct{}
}

func DefaultSaveDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		home = "."
	}
	return filepath.Join(home, "Downloads", "Flick")
}

func NewAppState(lanIP string, lanPort int, configDir, saveDir string) (*AppState, error) {
	if configDir == "" {
		configDir = crypto.DefaultConfigDir()
	}
	if saveDir == "" {
		saveDir = DefaultSaveDir()
	}
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create save dir: %w", err)
	}

	identity, err := crypto.LoadOrCreateIdentity(configDir, lanIP)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize persistent Ed25519 identity: %w", err)
	}
	trustStore := crypto.LoadPeerTrustStore(configDir)

	return &AppState{
		DeviceID:        identity.DeviceID,
		DeviceName:      identity.DeviceName,
		CertFingerprint: identity.CertFingerprint,
		Identity:        identity,
		TrustStore:      trustStore,
		PairingTokens:   crypto.NewPairingTokenStore(),
		LANIP:           lanIP,
		LANPort:         lanPort,
		SaveDir:         saveDir,
		PingInitialWait: 250 * time.Millisecond,
		PingInterval:    15 * time.Second,
		MaxUploadBytes:  protocol.MaxFileBytes,
		Clipboard:       clipboard.New(),
		RevealFile:      defaultRevealFile,
		Logger:          slog.Default(),
		pairedPeer:      trustStore.PrimaryPeer(),
		history:         make([]protocol.TransferHistoryItem, 0),
		echoGuard:       protocol.NewEchoGuard(protocol.EchoSuppressionTTL),
		subscribers:     make(map[chan string]struct{}),
		uiSubscribers:   make(map[chan []byte]struct{}),
	}, nil
}

func (s *AppState) subscribeOutbound() chan string {
	ch := make(chan string, 32)
	s.subMu.Lock()
	s.subscribers[ch] = struct{}{}
	s.subMu.Unlock()
	return ch
}

func (s *AppState) unsubscribeOutbound(ch chan string) {
	s.subMu.Lock()
	delete(s.subscribers, ch)
	s.subMu.Unlock()
}

func (s *AppState) BroadcastOutbound(rawJSON string) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subscribers {
		select {
		case ch <- rawJSON:
		default:
			// Drop if slow consumer buffer is full.
		}
	}
}

func (s *AppState) Snapshot() protocol.DesktopSnapshot {
	s.mu.RLock()
	paused := s.paused
	var peerCopy *protocol.PairedPeer
	if s.pairedPeer != nil {
		p := *s.pairedPeer
		peerCopy = &p
	}
	var latencyCopy *int64
	if s.latencyMs != nil {
		v := *s.latencyMs
		latencyCopy = &v
	}
	historyCopy := make([]protocol.TransferHistoryItem, len(s.history))
	copy(historyCopy, s.history)
	s.mu.RUnlock()

	connected := s.activeConns.Load() > 0
	status := "unpaired"
	switch {
	case paused:
		status = "paused"
	case peerCopy != nil && connected:
		status = "connected"
	case peerCopy != nil:
		status = "searching"
	}

	return protocol.DesktopSnapshot{
		Connection: protocol.PeerConnectionState{
			Status:     status,
			Peer:       peerCopy,
			LatencyMs:  latencyCopy,
			LANAddress: fmt.Sprintf("%s:%d", s.LANIP, s.LANPort),
		},
		Paused:  paused,
		SaveDir: s.SaveDir,
		LANIP:   s.LANIP,
		LANPort: s.LANPort,
		History: historyCopy,
	}
}

func (s *AppState) logger(component string) *slog.Logger {
	base := s.Logger
	if base == nil {
		base = slog.Default()
	}
	return base.With("component", component)
}

func (s *AppState) CreatePairingQR() protocol.QrPairingPayload {
	issued := s.PairingTokens.IssueToken(protocol.NowMs(), protocol.PairingTokenTTLMs)
	s.logger("pairing").Info("pairing QR issued", "expires_in_ms", protocol.PairingTokenTTLMs)
	return protocol.QrPairingPayload{
		V:               protocol.ProtocolVersion,
		IP:              s.LANIP,
		Port:            s.LANPort,
		DeviceID:        s.DeviceID,
		DeviceName:      s.DeviceName,
		Platform:        "windows",
		CertFingerprint: s.CertFingerprint,
		PairingToken:    issued.Token,
		ExpiresAtMs:     issued.ExpiresAtMs,
	}
}

func (s *AppState) subscribeUI() chan []byte {
	ch := make(chan []byte, 8)
	s.uiSubMu.Lock()
	if s.uiSubscribers == nil {
		s.uiSubscribers = make(map[chan []byte]struct{})
	}
	s.uiSubscribers[ch] = struct{}{}
	s.uiSubMu.Unlock()
	return ch
}

func (s *AppState) unsubscribeUI(ch chan []byte) {
	s.uiSubMu.Lock()
	delete(s.uiSubscribers, ch)
	s.uiSubMu.Unlock()
}

// notifyUI pushes the latest DesktopSnapshot to all connected SSE UI clients.
func (s *AppState) notifyUI() {
	s.uiSubMu.Lock()
	count := len(s.uiSubscribers)
	s.uiSubMu.Unlock()
	if count == 0 {
		return
	}

	raw, err := json.Marshal(s.Snapshot())
	if err != nil {
		return
	}

	s.uiSubMu.Lock()
	for ch := range s.uiSubscribers {
		select {
		case ch <- raw:
		default:
			// Drop oldest queued snapshot and push the freshest one.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- raw:
			default:
			}
		}
	}
	s.uiSubMu.Unlock()
}

func (s *AppState) SetPaused(paused bool) {
	s.mu.Lock()
	s.paused = paused
	s.mu.Unlock()
	s.logger("flickd").Info("sync state updated", "paused", paused)
	s.notifyUI()
}

func (s *AppState) IsPaused() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.paused
}

// HandleLocalClipboardChange processes an OS clipboard update event.
// Sensitive items, empty text, paused state, and EchoGuard-suppressed hashes are never synced.
func (s *AppState) HandleLocalClipboardChange(ev clipboard.Event) (protocol.TransferHistoryItem, bool) {
	if ev.IsSensitive {
		s.logger("clipboard").Debug("skipped sensitive clipboard item")
		return protocol.TransferHistoryItem{}, false
	}
	if ev.Text == "" {
		return protocol.TransferHistoryItem{}, false
	}
	if s.IsPaused() {
		s.logger("clipboard").Debug("skipped local clipboard change while paused")
		return protocol.TransferHistoryItem{}, false
	}
	hash := protocol.SHA256Hex([]byte(ev.Text))
	if s.echoGuard.ShouldSuppress(hash) {
		return protocol.TransferHistoryItem{}, false
	}
	item := s.SendText(ev.Text)
	s.logger("clipboard").Info("synced local clipboard text",
		"transfer_id", item.ID,
		"size_bytes", item.SizeBytes,
	)
	return item, true
}

// StartClipboardWatcher starts the event-driven OS clipboard listener until ctx is canceled.
func (s *AppState) StartClipboardWatcher(ctx context.Context) error {
	if s.Clipboard == nil {
		<-ctx.Done()
		return nil
	}
	return s.Clipboard.Watch(ctx, func(ev clipboard.Event) {
		s.HandleLocalClipboardChange(ev)
	})
}

func (s *AppState) LatencyMs() (int64, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.latencyMs == nil {
		return 0, false
	}
	return *s.latencyMs, true
}

func (s *AppState) prependHistory(item protocol.TransferHistoryItem) {
	s.mu.Lock()
	s.history = append([]protocol.TransferHistoryItem{item}, s.history...)
	s.mu.Unlock()
	s.notifyUI()
}

func (s *AppState) SendText(text string) protocol.TransferHistoryItem {
	id := protocol.NewUUID()
	hash := protocol.SHA256Hex([]byte(text))
	ts := protocol.NowMs()

	frame := protocol.ControlFrame{
		Type:           "clip_text",
		ID:             id,
		OriginDeviceID: s.DeviceID,
		Text:           text,
		SHA256:         hash,
		TimestampMs:    ts,
	}
	if raw, err := json.Marshal(frame); err == nil {
		s.BroadcastOutbound(string(raw))
	}

	s.mu.RLock()
	peerName := "Android"
	if s.pairedPeer != nil && s.pairedPeer.DeviceName != "" {
		peerName = s.pairedPeer.DeviceName
	}
	s.mu.RUnlock()

	item := protocol.TransferHistoryItem{
		ID:                id,
		Direction:         "outgoing",
		Kind:              "text",
		PeerName:          peerName,
		PreviewText:       text,
		SizeBytes:         int64(len(text)),
		ElapsedMs:         4,
		CopiedToClipboard: true,
		TimestampMs:       ts,
	}
	s.prependHistory(item)
	return item
}

// LANHandler returns the HTTP handler for the mTLS LAN server (port 41731).
func (s *AppState) LANHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /pair", s.handlePair)
	mux.HandleFunc("GET /ws", s.handleWS)
	mux.HandleFunc("PUT /upload/{fileName}", s.handleUpload)
	return mux
}

// UIHandler returns the localhost HTTP handler for the desktop UI API (port 41732).
func (s *AppState) UIHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/snapshot", s.handleAPISnapshot)
	mux.HandleFunc("GET /api/events", s.handleAPIEvents)
	mux.HandleFunc("POST /api/pairing-qr", s.handleAPIPairingQR)
	mux.HandleFunc("POST /api/pause", s.handleAPIPause)
	mux.HandleFunc("POST /api/send-text", s.handleAPISendText)
	mux.HandleFunc("POST /api/copy", s.handleAPICopy)
	mux.HandleFunc("POST /api/reveal", s.handleAPIReveal)
	return withLocalCORS(mux)
}

func (s *AppState) StartLANServer(ctx context.Context, addr string) error {
	tlsCfg, err := crypto.BuildServerTLSConfig(s.Identity, s.TrustStore)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to bind LAN mTLS server on %s: %w", addr, err)
	}
	tlsLn := tls.NewListener(ln, tlsCfg)

	srv := &http.Server{
		Handler:           s.LANHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          logging.StdErrorLogger(s.Logger, "lan-http"),
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	err = srv.Serve(tlsLn)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *AppState) StartUIServer(ctx context.Context, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to bind UI API server on %s: %w", addr, err)
	}

	srv := &http.Server{
		Handler:           s.UIHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          logging.StdErrorLogger(s.Logger, "ui-http"),
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *AppState) verifiedPeerFromRequest(r *http.Request) (protocol.PairedPeer, bool) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return protocol.PairedPeer{}, false
	}
	fp := crypto.ComputeCertFingerprint(r.TLS.PeerCertificates[0].Raw)
	return s.TrustStore.FindByFingerprint(fp)
}

func (s *AppState) handlePair(w http.ResponseWriter, r *http.Request) {
	pairLog := s.logger("pairing")
	remoteIP := remoteHostIP(r.RemoteAddr)

	var req protocol.PairRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		pairLog.Warn("pairing rejected", "remote", remoteIP, "reason", "invalid_json")
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid JSON body"})
		return
	}

	if strings.TrimSpace(req.DeviceID) == "" ||
		strings.TrimSpace(req.DeviceName) == "" ||
		strings.TrimSpace(req.Platform) == "" {
		pairLog.Warn("pairing rejected", "remote", remoteIP, "reason", "missing_required_fields")
		writeJSON(w, http.StatusBadRequest, errorBody{
			Error: "deviceId, deviceName, and platform are required",
		})
		return
	}

	certDER, err := crypto.ParseCertPEMDER(req.CertPEM)
	if err != nil {
		pairLog.Warn("pairing rejected", "remote", remoteIP, "reason", "invalid_cert", "err", err)
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		return
	}

	now := protocol.NowMs()
	if err := s.PairingTokens.ConsumeToken(req.PairingToken, now); err != nil {
		pairLog.Warn("pairing rejected", "remote", remoteIP, "reason", err.Error())
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: err.Error()})
		return
	}

	peerFP := crypto.ComputeCertFingerprint(certDER)
	peer := protocol.PairedPeer{
		DeviceID:        strings.TrimSpace(req.DeviceID),
		DeviceName:      strings.TrimSpace(req.DeviceName),
		Platform:        strings.TrimSpace(req.Platform),
		CertFingerprint: peerFP,
		LastKnownIP:     remoteIP,
		PairedAtMs:      now,
	}

	if err := s.TrustStore.UpsertPeer(peer, req.CertPEM); err != nil {
		pairLog.Error("failed to persist paired peer", "remote", remoteIP, "err", err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: err.Error()})
		return
	}

	s.mu.Lock()
	peerCopy := peer
	s.pairedPeer = &peerCopy
	s.mu.Unlock()
	s.notifyUI()

	pairLog.Info("peer paired",
		"peer", peer.DeviceName,
		"device_id", peer.DeviceID,
		"platform", peer.Platform,
		"remote", remoteIP,
		"fingerprint", logging.ShortFingerprint(peerFP),
	)

	resp := protocol.PairResponse{
		DeviceID:        s.DeviceID,
		DeviceName:      s.DeviceName,
		Platform:        "windows",
		CertFingerprint: s.CertFingerprint,
		PairedAtMs:      now,
	}
	writeJSON(w, http.StatusOK, resp)
}

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(_ *http.Request) bool { return true },
}

func (s *AppState) handleWS(w http.ResponseWriter, r *http.Request) {
	wsLog := s.logger("ws")
	peer, ok := s.verifiedPeerFromRequest(r)
	if !ok {
		certCount := 0
		if r.TLS != nil {
			certCount = len(r.TLS.PeerCertificates)
		}
		wsLog.Warn("control lane rejected", "remote", r.RemoteAddr, "peer_certs", certCount)
		writeJSON(w, http.StatusForbidden, errorBody{
			Error: "mTLS client certificate required for Control Lane",
		})
		return
	}

	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		wsLog.Warn("websocket upgrade failed", "peer", peer.DeviceName, "remote", r.RemoteAddr, "err", err)
		return
	}
	wsLog.Info("peer connected", "peer", peer.DeviceName, "remote", r.RemoteAddr)
	s.serveControlSocket(conn, peer)
}

func (s *AppState) serveControlSocket(conn *websocket.Conn, peer protocol.PairedPeer) {
	connectedAt := time.Now()
	defer conn.Close()

	s.activeConns.Add(1)
	s.notifyUI()
	defer func() {
		if s.activeConns.Add(-1) == 0 {
			s.mu.Lock()
			s.latencyMs = nil
			s.mu.Unlock()
		}
		s.notifyUI()
		s.logger("ws").Info("peer disconnected",
			"peer", peer.DeviceName,
			"duration_ms", time.Since(connectedAt).Milliseconds(),
		)
	}()

	done := make(chan struct{})
	directTx := make(chan string, 32)
	outboundRx := s.subscribeOutbound()
	defer s.unsubscribeOutbound(outboundRx)

	// Single writer goroutine (gorilla/websocket does not allow concurrent writes).
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-done:
				return
			case msg := <-directTx:
				if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
					return
				}
			case msg := <-outboundRx:
				if err := conn.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
					return
				}
			}
		}
	}()

	// Periodic ping heartbeat to measure live LAN RTT latency.
	go func() {
		initialWait := s.PingInitialWait
		if initialWait <= 0 {
			initialWait = 250 * time.Millisecond
		}
		interval := s.PingInterval
		if interval <= 0 {
			interval = 15 * time.Second
		}

		timer := time.NewTimer(initialWait)
		defer timer.Stop()

		var seq uint64 = 1
		for {
			select {
			case <-done:
				return
			case <-timer.C:
				ping := protocol.ControlFrame{
					Type:     "ping",
					Seq:      seq,
					SentAtMs: protocol.NowMs(),
				}
				if raw, err := json.Marshal(ping); err == nil {
					select {
					case directTx <- string(raw):
					case <-done:
						return
					}
				}
				seq++
				timer.Reset(interval)
			}
		}
	}()

	for {
		msgType, payload, err := conn.ReadMessage()
		if err != nil {
			break
		}
		if msgType != websocket.TextMessage {
			continue
		}

		var frame protocol.ControlFrame
		if err := json.Unmarshal(payload, &frame); err != nil {
			continue
		}

		switch frame.Type {
		case "hello":
			if strings.TrimSpace(frame.DeviceName) != "" {
				peer.DeviceName = strings.TrimSpace(frame.DeviceName)
			}
		case "ping":
			pong := protocol.ControlFrame{
				Type:         "pong",
				Seq:          frame.Seq,
				SentAtMs:     frame.SentAtMs,
				ReceivedAtMs: protocol.NowMs(),
			}
			if raw, err := json.Marshal(pong); err == nil {
				select {
				case directTx <- string(raw):
				case <-done:
				}
			}
		case "pong":
			rtt := protocol.NowMs() - frame.SentAtMs
			if rtt < 0 {
				rtt = 0
			}
			s.mu.Lock()
			v := rtt
			s.latencyMs = &v
			s.mu.Unlock()
			s.notifyUI()
			s.logger("ws").Debug("lan rtt updated", "peer", peer.DeviceName, "rtt_ms", rtt)
		case "clip_text":
			if s.IsPaused() {
				s.logger("ws").Debug("ignored incoming clipboard text while paused", "peer", peer.DeviceName, "transfer_id", frame.ID)
				continue
			}

			start := time.Now()
			hash := frame.SHA256
			if hash == "" {
				hash = protocol.SHA256Hex([]byte(frame.Text))
			}
			// Mark before writing to OS clipboard so our own WM_CLIPBOARDUPDATE is suppressed.
			s.echoGuard.MarkReceived(hash)

			copied := false
			if s.Clipboard != nil {
				if err := s.Clipboard.WriteText(frame.Text); err == nil {
					copied = true
				}
			}
			elapsedMs := time.Since(start).Milliseconds()

			item := protocol.TransferHistoryItem{
				ID:                frame.ID,
				Direction:         "incoming",
				Kind:              "text",
				PeerName:          peer.DeviceName,
				PreviewText:       frame.Text,
				SizeBytes:         int64(len(frame.Text)),
				ElapsedMs:         elapsedMs,
				CopiedToClipboard: copied,
				TimestampMs:       frame.TimestampMs,
			}
			s.prependHistory(item)
			s.logger("ws").Info("received clipboard text",
				"peer", peer.DeviceName,
				"transfer_id", frame.ID,
				"size_bytes", item.SizeBytes,
				"copied", copied,
				"elapsed_ms", elapsedMs,
			)
		}
	}

	close(done)
	<-writerDone
}

// SanitizeFileName strips path separators, traversal segments, control characters,
// and Windows-illegal characters from an untrusted upload filename.
func SanitizeFileName(raw string) string {
	// Normalize both POSIX and Windows separators and keep only the final segment.
	normalized := strings.ReplaceAll(raw, "\\", "/")
	parts := strings.Split(normalized, "/")
	base := ""
	for i := len(parts) - 1; i >= 0; i-- {
		seg := strings.TrimSpace(parts[i])
		if seg != "" {
			base = seg
			break
		}
	}

	// Strip ASCII control characters and replace Windows-illegal filename characters.
	var b strings.Builder
	b.Grow(len(base))
	for _, r := range base {
		if r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case '<', '>', ':', '"', '|', '?', '*':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}

	cleaned := b.String()
	// Eliminate any ".." sequences and trim trailing spaces/dots (forbidden on Windows).
	for strings.Contains(cleaned, "..") {
		cleaned = strings.ReplaceAll(cleaned, "..", ".")
	}
	cleaned = strings.Trim(cleaned, " .")

	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return "flick_file.bin"
	}
	return cleaned
}

// ResolveCollisionPath finds a non-colliding filename in dir using Windows-style
// numeric suffixes: "report.pdf" -> "report (1).pdf" -> "report (2).pdf".
func ResolveCollisionPath(dir, safeName string) (string, string, error) {
	candidateName := safeName
	candidatePath := filepath.Join(dir, candidateName)
	if _, err := os.Stat(candidatePath); errors.Is(err, os.ErrNotExist) {
		return candidateName, candidatePath, nil
	} else if err != nil {
		return "", "", err
	}

	ext := filepath.Ext(safeName)
	stem := strings.TrimSuffix(safeName, ext)
	if stem == "" {
		// Dotfile with no separate extension (e.g. ".env").
		stem = safeName
		ext = ""
	}

	for i := 1; i <= 10000; i++ {
		candidateName = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		candidatePath = filepath.Join(dir, candidateName)
		_, err := os.Stat(candidatePath)
		if errors.Is(err, os.ErrNotExist) {
			return candidateName, candidatePath, nil
		}
		if err != nil {
			return "", "", err
		}
	}

	return "", "", errors.New("too many filename collisions")
}

func (s *AppState) maxUploadLimit() int64 {
	if s.MaxUploadBytes > 0 {
		return s.MaxUploadBytes
	}
	return protocol.MaxFileBytes
}

// handleUpload streams the request body directly to a temp file in Downloads/Flick/,
// verifies SHA-256 incrementally, resolves filename collisions before atomic rename,
// injects CF_HDROP into the Windows clipboard, and broadcasts transfer_complete.
func (s *AppState) handleUpload(w http.ResponseWriter, r *http.Request) {
	upLog := s.logger("upload")
	peer, ok := s.verifiedPeerFromRequest(r)
	if !ok {
		upLog.Warn("upload rejected", "remote", r.RemoteAddr, "reason", "missing_mtls_cert")
		writeJSON(w, http.StatusForbidden, errorBody{
			Error: "mTLS client certificate required for Bulk Data Lane",
		})
		return
	}

	start := time.Now()
	safeName := SanitizeFileName(r.PathValue("fileName"))

	if err := os.MkdirAll(s.SaveDir, 0o755); err != nil {
		upLog.Error("failed to prepare save directory", "peer", peer.DeviceName, "err", err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to prepare save directory"})
		return
	}

	transferID := strings.TrimSpace(r.URL.Query().Get("id"))
	if transferID == "" {
		transferID = protocol.NewUUID()
	}

	tmpPath := filepath.Join(s.SaveDir, ".flick-"+protocol.NewUUID()+".tmp")
	file, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		upLog.Error("failed to create temporary upload file", "peer", peer.DeviceName, "transfer_id", transferID, "err", err)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to create temporary upload file"})
		return
	}

	limitedBody := http.MaxBytesReader(w, r.Body, s.maxUploadLimit())
	hasher := sha256.New()
	copyBuf := make([]byte, 256*1024)
	totalBytes, copyErr := io.CopyBuffer(io.MultiWriter(file, hasher), limitedBody, copyBuf)
	closeErr := file.Close()

	if copyErr != nil {
		_ = os.Remove(tmpPath)
		var maxBytesErr *http.MaxBytesError
		if errors.As(copyErr, &maxBytesErr) {
			upLog.Warn("upload rejected", "peer", peer.DeviceName, "transfer_id", transferID, "file", safeName, "reason", "max_size_exceeded")
			writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{
				Error: "file exceeds maximum allowed size",
			})
			return
		}
		upLog.Warn("upload stream read failed", "peer", peer.DeviceName, "transfer_id", transferID, "file", safeName, "err", copyErr)
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "failed to read upload stream"})
		return
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		upLog.Error("failed to flush uploaded file", "peer", peer.DeviceName, "transfer_id", transferID, "file", safeName, "err", closeErr)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to flush destination file"})
		return
	}

	actualHash := hex.EncodeToString(hasher.Sum(nil))
	expected := strings.TrimSpace(r.URL.Query().Get("sha256"))
	sha256Verified := false
	if expected != "" {
		if !strings.EqualFold(expected, actualHash) {
			_ = os.Remove(tmpPath)
			upLog.Warn("upload checksum mismatch", "peer", peer.DeviceName, "transfer_id", transferID, "file", safeName)
			writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: "sha256 checksum mismatch"})
			return
		}
		sha256Verified = true
	}

	// Atomically resolve collisions and move temp file into final destination.
	s.uploadMu.Lock()
	finalName, finalPath, resolveErr := ResolveCollisionPath(s.SaveDir, safeName)
	var renameErr error
	if resolveErr == nil {
		renameErr = os.Rename(tmpPath, finalPath)
	}
	s.uploadMu.Unlock()

	if resolveErr != nil || renameErr != nil {
		_ = os.Remove(tmpPath)
		upLog.Error("failed to finalize uploaded file", "peer", peer.DeviceName, "transfer_id", transferID, "file", safeName)
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to finalize uploaded file"})
		return
	}

	absFinalPath, err := filepath.Abs(finalPath)
	if err != nil {
		absFinalPath = finalPath
	}

	copiedToClipboard := false
	if !s.IsPaused() && s.Clipboard != nil {
		if err := s.Clipboard.WriteFiles([]string{absFinalPath}); err == nil {
			copiedToClipboard = true
		}
	}

	elapsedMs := time.Since(start).Milliseconds()
	if elapsedMs < 1 {
		elapsedMs = 1
	}
	speed := uint64((totalBytes * 1000) / elapsedMs)

	completeFrame := protocol.ControlFrame{
		Type:              "transfer_complete",
		ID:                transferID,
		SavedPath:         absFinalPath,
		CopiedToClipboard: copiedToClipboard,
		ElapsedMs:         elapsedMs,
		SHA256Verified:    sha256Verified,
	}
	if raw, err := json.Marshal(completeFrame); err == nil {
		s.BroadcastOutbound(string(raw))
	}

	item := protocol.TransferHistoryItem{
		ID:                transferID,
		Direction:         "incoming",
		Kind:              "file",
		PeerName:          peer.DeviceName,
		FileName:          finalName,
		SizeBytes:         totalBytes,
		SavedPath:         absFinalPath,
		ElapsedMs:         elapsedMs,
		SpeedBytesPerSec:  &speed,
		CopiedToClipboard: copiedToClipboard,
		TimestampMs:       protocol.NowMs(),
	}
	s.prependHistory(item)
	upLog.Info("file received",
		"peer", peer.DeviceName,
		"transfer_id", transferID,
		"file", finalName,
		"size_bytes", totalBytes,
		"elapsed_ms", elapsedMs,
		"sha256_verified", sha256Verified,
		"copied", copiedToClipboard,
	)
	writeJSON(w, http.StatusOK, item)
}

func (s *AppState) handleAPISnapshot(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Snapshot())
}

func (s *AppState) handleAPIEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "streaming unsupported"})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	sub := s.subscribeUI()
	defer s.unsubscribeUI(sub)

	if initial, err := json.Marshal(s.Snapshot()); err == nil {
		_, _ = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", initial)
		flusher.Flush()
	}

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case payload := <-sub:
			_, _ = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", payload)
			flusher.Flush()
		case <-keepalive.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

func (s *AppState) handleAPIPairingQR(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.CreatePairingQR())
}

func (s *AppState) handleAPIPause(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paused bool `json:"paused"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid JSON body"})
		return
	}
	s.SetPaused(body.Paused)
	w.WriteHeader(http.StatusNoContent)
}

func (s *AppState) handleAPISendText(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid JSON body"})
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "text is required"})
		return
	}
	item := s.SendText(body.Text)
	writeJSON(w, http.StatusOK, item)
}

func (s *AppState) handleAPICopy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid JSON body"})
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "id is required"})
		return
	}

	s.mu.RLock()
	var found *protocol.TransferHistoryItem
	for i := range s.history {
		if s.history[i].ID == id {
			itemCopy := s.history[i]
			found = &itemCopy
			break
		}
	}
	s.mu.RUnlock()

	if found == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "history item not found"})
		return
	}

	if (found.Kind == "file" || found.Kind == "image") && found.SavedPath != "" {
		if s.Clipboard != nil {
			if err := s.Clipboard.WriteFiles([]string{found.SavedPath}); err != nil {
				writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to write file to clipboard"})
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	textToCopy := found.PreviewText
	if textToCopy == "" {
		textToCopy = found.SavedPath
	}
	if textToCopy == "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "history item has no copyable text"})
		return
	}

	// Suppress echo so re-copying from desktop history doesn't bounce back to Android.
	s.echoGuard.MarkReceived(protocol.SHA256Hex([]byte(textToCopy)))
	if s.Clipboard != nil {
		if err := s.Clipboard.WriteText(textToCopy); err != nil {
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to write to clipboard"})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *AppState) handleAPIReveal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid JSON body"})
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "id is required"})
		return
	}

	s.mu.RLock()
	var found *protocol.TransferHistoryItem
	for i := range s.history {
		if s.history[i].ID == id {
			itemCopy := s.history[i]
			found = &itemCopy
			break
		}
	}
	s.mu.RUnlock()

	if found == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "history item not found"})
		return
	}
	if strings.TrimSpace(found.SavedPath) == "" {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "history item has no saved file"})
		return
	}
	if _, err := os.Stat(found.SavedPath); err != nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
		return
	}

	reveal := s.RevealFile
	if reveal == nil {
		reveal = defaultRevealFile
	}
	if err := reveal(found.SavedPath); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to reveal file in explorer"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func defaultRevealFile(path string) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = path
	}
	return exec.Command("explorer.exe", "/select,"+absPath).Start()
}

func withLocalCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "http://localhost:1420" || origin == "http://127.0.0.1:1420" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "http://localhost:1420")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func remoteHostIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}
