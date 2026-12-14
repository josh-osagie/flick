package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"flick/backend/internal/clipboard"
	"flick/backend/internal/crypto"
	"flick/backend/internal/logging"
	"flick/backend/internal/protocol"
	"flick/backend/internal/webui"
)

type errorBody struct {
	Error string `json:"error"`
}

var (
	errFileTooLarge       = errors.New("file exceeds maximum allowed size")
	errPathOutsideSaveDir = errors.New("path is outside save directory")
)

var blockedExecutableExts = map[string]struct{}{
	".exe": {}, ".bat": {}, ".cmd": {}, ".com": {}, ".msi": {},
	".ps1": {}, ".vbs": {}, ".js": {}, ".jse": {}, ".wsf": {},
	".wsh": {}, ".scr": {}, ".lnk": {}, ".pif": {}, ".hta": {},
}

func isBlockedExecutableExt(path string) bool {
	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(path)))
	_, blocked := blockedExecutableExts[ext]
	return blocked
}

func isWindowsReservedName(upper string) bool {
	switch upper {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

func resolveContainedPath(baseDir, candidate string) (string, error) {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(candidate) == "" {
		return "", errPathOutsideSaveDir
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	realBase, err := filepath.EvalSymlinks(absBase)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		realBase = absBase
	}

	absCandidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	realCandidate, err := filepath.EvalSymlinks(absCandidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			checkTarget := absCandidate
			if realParent, pErr := filepath.EvalSymlinks(filepath.Dir(absCandidate)); pErr == nil {
				checkTarget = filepath.Join(realParent, filepath.Base(absCandidate))
			}
			rel, relErr := filepath.Rel(realBase, checkTarget)
			if relErr != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
				return "", errPathOutsideSaveDir
			}
			return "", os.ErrNotExist
		}
		return "", err
	}

	rel, err := filepath.Rel(realBase, realCandidate)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", errPathOutsideSaveDir
	}
	return absCandidate, nil
}

type stagedTransfer struct {
	ID                  string
	FileName            string
	MimeType            string
	SizeBytes           int64
	SHA256              string
	TempPath            string
	Kind                string
	AutoCopyToClipboard bool
	CreatedAt           time.Time
	DownloadStartedAt   time.Time
}

type stagedFileResponse struct {
	ID        string `json:"id"`
	FileName  string `json:"fileName"`
	MimeType  string `json:"mimeType"`
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256"`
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
	PingInitialWait   time.Duration
	PingInterval      time.Duration
	ProgressThrottle  time.Duration
	StagedTransferTTL time.Duration
	MaxUploadBytes    int64
	Clipboard         clipboard.Engine
	RevealFile        func(path string) error
	OpenFile          func(path string) error
	GetAutoStart      func() bool
	SetAutoStart      func(enabled bool) error
	WebUI             fs.FS
	Logger            *slog.Logger

	mu               sync.RWMutex
	uploadMu         sync.Mutex
	stagingMu        sync.Mutex
	cancelMu         sync.Mutex
	activeCancels    map[string]context.CancelFunc
	historyPersistMu sync.Mutex
	historyPath      string
	stagedTransfers  map[string]*stagedTransfer
	paused          bool
	pairedPeer     *protocol.PairedPeer
	latencyMs      *int64
	history        []protocol.TransferHistoryItem
	activeTransfer *protocol.ActiveTransfer
	echoGuard      *protocol.EchoGuard
	activeConns    atomic.Int64

	subMu       sync.Mutex
	subscribers map[chan string]struct{}

	socketMu      sync.Mutex
	activeSockets map[*websocket.Conn]struct{}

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
	persistedHistory := loadTransferHistory(configDir)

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
		PingInitialWait:   250 * time.Millisecond,
		PingInterval:      15 * time.Second,
		StagedTransferTTL: 15 * time.Minute,
		MaxUploadBytes:    protocol.MaxFileBytes,
		Clipboard:         clipboard.New(),
		RevealFile:        defaultRevealFile,
		OpenFile:          defaultOpenFile,
		WebUI:             webui.DistFS(),
		Logger:            slog.Default(),
		historyPath:       filepath.Join(configDir, transferHistoryFile),
		pairedPeer:        trustStore.PrimaryPeer(),
		history:           persistedHistory,
		stagedTransfers:   make(map[string]*stagedTransfer),
		activeCancels:     make(map[string]context.CancelFunc),
		echoGuard:         protocol.NewEchoGuard(protocol.EchoSuppressionTTL),
		subscribers:       make(map[chan string]struct{}),
		activeSockets:     make(map[*websocket.Conn]struct{}),
		uiSubscribers:     make(map[chan []byte]struct{}),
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
	historyLen := len(s.history)
	if historyLen > protocol.MaxHistoryItems {
		historyLen = protocol.MaxHistoryItems
	}
	historyCopy := make([]protocol.TransferHistoryItem, historyLen)
	copy(historyCopy, s.history[:historyLen])
	var activeCopy *protocol.ActiveTransfer
	if s.activeTransfer != nil {
		t := *s.activeTransfer
		activeCopy = &t
	}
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

	autoStart := false
	if s.GetAutoStart != nil {
		autoStart = s.GetAutoStart()
	}

	return protocol.DesktopSnapshot{
		Connection: protocol.PeerConnectionState{
			Status:     status,
			Peer:       peerCopy,
			LatencyMs:  latencyCopy,
			LANAddress: fmt.Sprintf("%s:%d", s.LANIP, s.LANPort),
		},
		Paused:         paused,
		AutoStart:      autoStart,
		SaveDir:        s.SaveDir,
		LANIP:          s.LANIP,
		LANPort:        s.LANPort,
		History:        historyCopy,
		ActiveTransfer: activeCopy,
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

func (s *AppState) registerSocket(conn *websocket.Conn) {
	s.socketMu.Lock()
	if s.activeSockets == nil {
		s.activeSockets = make(map[*websocket.Conn]struct{})
	}
	s.activeSockets[conn] = struct{}{}
	s.socketMu.Unlock()
}

func (s *AppState) unregisterSocket(conn *websocket.Conn) {
	s.socketMu.Lock()
	delete(s.activeSockets, conn)
	s.socketMu.Unlock()
}

// Unpair revokes all trusted peer certificates, closes active Control Lane sockets,
// and resets the pairing/connection state back to unpaired.
func (s *AppState) Unpair() error {
	if s.TrustStore != nil {
		if err := s.TrustStore.ClearPeers(); err != nil {
			return fmt.Errorf("failed to clear peer trust store: %w", err)
		}
	}

	s.socketMu.Lock()
	sockets := make([]*websocket.Conn, 0, len(s.activeSockets))
	for conn := range s.activeSockets {
		sockets = append(sockets, conn)
	}
	s.socketMu.Unlock()

	for _, conn := range sockets {
		_ = conn.WriteControl(
			websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, "peer unpaired"),
			time.Now().Add(500*time.Millisecond),
		)
		_ = conn.Close()
	}

	s.stagingMu.Lock()
	for id, tr := range s.stagedTransfers {
		_ = os.Remove(tr.TempPath)
		delete(s.stagedTransfers, id)
	}
	s.stagingMu.Unlock()

	s.mu.Lock()
	s.pairedPeer = nil
	s.latencyMs = nil
	s.activeTransfer = nil
	s.paused = false
	s.mu.Unlock()

	s.logger("pairing").Info("peer unpaired")
	s.notifyUI()
	return nil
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

func (s *AppState) SetAutoStartEnabled(enabled bool) error {
	if s.SetAutoStart != nil {
		if err := s.SetAutoStart(enabled); err != nil {
			return err
		}
	}
	s.logger("flickd").Info("auto-start setting updated", "enabled", enabled)
	s.notifyUI()
	return nil
}

// HandleLocalClipboardChange processes an OS clipboard update event.
// Sensitive items, empty payloads, paused state, and EchoGuard-suppressed hashes are never synced.
func (s *AppState) HandleLocalClipboardChange(ev clipboard.Event) (protocol.TransferHistoryItem, bool) {
	if ev.IsSensitive {
		s.logger("clipboard").Debug("skipped sensitive clipboard item")
		return protocol.TransferHistoryItem{}, false
	}
	if len(ev.ImagePNG) > 0 {
		if s.IsPaused() {
			s.logger("clipboard").Debug("skipped local clipboard image while paused")
			return protocol.TransferHistoryItem{}, false
		}
		hash := protocol.SHA256Hex(ev.ImagePNG)
		if s.echoGuard.ShouldSuppress(hash) {
			return protocol.TransferHistoryItem{}, false
		}
		if int64(len(ev.ImagePNG)) > protocol.MaxInlineImageBytes {
			fileName := fmt.Sprintf("screenshot-%d.png", protocol.NowMs())
			staged, err := s.stageOutgoingFile(bytes.NewReader(ev.ImagePNG), fileName, "image/png", true)
			if err != nil {
				s.logger("clipboard").Warn("failed to stage oversized clipboard image for bulk data lane",
					"size_bytes", len(ev.ImagePNG),
					"err", err,
				)
				return protocol.TransferHistoryItem{}, false
			}
			s.logger("clipboard").Info("staged oversized clipboard image for bulk data lane",
				"transfer_id", staged.ID,
				"file", staged.FileName,
				"size_bytes", staged.SizeBytes,
			)
			return protocol.TransferHistoryItem{}, false
		}
		item := s.SendImage(ev.ImagePNG, "image/png", "")
		s.logger("clipboard").Info("synced local clipboard image",
			"transfer_id", item.ID,
			"file", item.FileName,
			"size_bytes", item.SizeBytes,
		)
		return item, true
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
	if len(s.history) > protocol.MaxHistoryItems {
		s.history = s.history[:protocol.MaxHistoryItems]
	}
	snapshot := make([]protocol.TransferHistoryItem, len(s.history))
	copy(snapshot, s.history)
	historyPath := s.historyPath
	s.mu.Unlock()

	if historyPath != "" {
		s.historyPersistMu.Lock()
		err := persistTransferHistory(historyPath, snapshot)
		s.historyPersistMu.Unlock()
		if err != nil {
			s.logger("history").Warn("failed to persist transfer history", "err", err)
		}
	}
	s.notifyUI()
}

func (s *AppState) ClearHistory() error {
	s.mu.Lock()
	s.history = make([]protocol.TransferHistoryItem, 0)
	historyPath := s.historyPath
	s.mu.Unlock()

	if historyPath != "" {
		s.historyPersistMu.Lock()
		err := persistTransferHistory(historyPath, []protocol.TransferHistoryItem{})
		s.historyPersistMu.Unlock()
		if err != nil {
			s.logger("history").Warn("failed to clear persisted transfer history", "err", err)
			return err
		}
	}
	s.notifyUI()
	return nil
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

func (s *AppState) SendImage(imgBytes []byte, mimeType, fileName string) protocol.TransferHistoryItem {
	id := protocol.NewUUID()
	hash := protocol.SHA256Hex(imgBytes)
	ts := protocol.NowMs()

	if strings.TrimSpace(mimeType) == "" {
		mimeType = "image/png"
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = fmt.Sprintf("screenshot-%d%s", ts, extensionForImageMime(mimeType))
	}

	frame := protocol.ControlFrame{
		Type:           "clip_image",
		ID:             id,
		OriginDeviceID: s.DeviceID,
		MimeType:       mimeType,
		FileName:       fileName,
		DataBase64:     base64.StdEncoding.EncodeToString(imgBytes),
		SizeBytes:      int64(len(imgBytes)),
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
		Kind:              "image",
		PeerName:          peerName,
		FileName:          fileName,
		SizeBytes:         int64(len(imgBytes)),
		ElapsedMs:         4,
		CopiedToClipboard: true,
		TimestampMs:       ts,
	}
	s.prependHistory(item)
	return item
}

func extensionForImageMime(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ".png"
	}
}

// LANHandler returns the HTTP handler for the mTLS LAN server (port 41731).
func (s *AppState) LANHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /pair", s.handlePair)
	mux.HandleFunc("GET /ws", s.handleWS)
	mux.HandleFunc("PUT /upload/{fileName}", s.handleUpload)
	mux.HandleFunc("GET /download/{id}", s.handleDownload)
	return mux
}

// UIHandler returns the localhost HTTP handler for the desktop UI API (port 41732).
func (s *AppState) UIHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/snapshot", s.handleAPISnapshot)
	mux.HandleFunc("GET /api/events", s.handleAPIEvents)
	mux.HandleFunc("POST /api/pairing-qr", s.handleAPIPairingQR)
	mux.HandleFunc("POST /api/unpair", s.handleAPIUnpair)
	mux.HandleFunc("POST /api/pause", s.handleAPIPause)
	mux.HandleFunc("POST /api/autostart", s.handleAPIAutoStart)
	mux.HandleFunc("POST /api/send-text", s.handleAPISendText)
	mux.HandleFunc("POST /api/send-file", s.handleAPISendFile)
	mux.HandleFunc("POST /api/transfers/cancel", s.handleAPICancelTransfer)
	mux.HandleFunc("POST /api/copy", s.handleAPICopy)
	mux.HandleFunc("POST /api/open-file", s.handleAPIOpenFile)
	mux.HandleFunc("POST /api/reveal", s.handleAPIReveal)
	mux.HandleFunc("POST /api/rebeam", s.handleAPIRebeam)
	mux.HandleFunc("DELETE /api/history", s.handleAPIClearHistory)
	mux.HandleFunc("POST /api/history/clear", s.handleAPIClearHistory)
	if s.WebUI != nil {
		mux.Handle("/", webui.NewSPAHandler(s.WebUI))
	}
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

	now := protocol.NowMs()
	if strings.TrimSpace(req.PairingToken) == "" {
		pairLog.Warn("pairing rejected", "remote", remoteIP, "reason", crypto.ErrInvalidToken.Error())
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: crypto.ErrInvalidToken.Error()})
		return
	}
	if err := s.PairingTokens.ValidateToken(req.PairingToken, now); err != nil {
		pairLog.Warn("pairing rejected", "remote", remoteIP, "reason", err.Error())
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: err.Error()})
		return
	}

	certDER, err := crypto.ParseCertPEMDER(req.CertPEM)
	if err != nil {
		pairLog.Warn("pairing rejected", "remote", remoteIP, "reason", "invalid_cert", "err", err)
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		return
	}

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
	s.registerSocket(conn)
	defer s.unregisterSocket(conn)
	defer conn.Close()
	conn.SetReadLimit(protocol.MaxControlFrameBytes)

	s.activeConns.Add(1)
	s.notifyUI()
	defer func() {
		if s.activeConns.Add(-1) == 0 {
			s.mu.Lock()
			s.latencyMs = nil
			if s.activeTransfer != nil && s.activeTransfer.Direction == "outgoing" {
				s.activeTransfer = nil
			}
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

	// Replay any pending outgoing file offers staged while the phone was disconnected.
	s.replayStagedOffers(directTx, done)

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
		case "clip_image", "clip_image_inline":
			s.handleIncomingClipImage(peer, frame)
		case "transfer_complete":
			s.handleOutgoingTransferComplete(peer, frame)
		case "transfer_failed":
			s.handleOutgoingTransferFailed(peer, frame)
		}
	}

	close(done)
	<-writerDone
}

func (s *AppState) handleIncomingClipImage(peer protocol.PairedPeer, frame protocol.ControlFrame) {
	wsLog := s.logger("ws")
	if s.IsPaused() {
		wsLog.Debug("ignored incoming clipboard image while paused", "peer", peer.DeviceName, "transfer_id", frame.ID)
		return
	}

	rawB64 := frame.DataBase64
	if rawB64 == "" {
		rawB64 = frame.Base64
	}
	if rawB64 == "" {
		wsLog.Warn("ignored incoming clip_image with empty payload", "peer", peer.DeviceName, "transfer_id", frame.ID)
		return
	}

	imgBytes, err := base64.StdEncoding.DecodeString(rawB64)
	if err != nil {
		imgBytes, err = base64.RawStdEncoding.DecodeString(rawB64)
		if err != nil {
			wsLog.Warn("ignored incoming clip_image with invalid base64", "peer", peer.DeviceName, "transfer_id", frame.ID, "err", err)
			return
		}
	}
	if len(imgBytes) == 0 {
		return
	}
	if int64(len(imgBytes)) > protocol.MaxInlineImageBytes {
		wsLog.Warn("rejected oversized incoming clip_image",
			"peer", peer.DeviceName,
			"transfer_id", frame.ID,
			"size_bytes", len(imgBytes),
			"max_inline_bytes", protocol.MaxInlineImageBytes,
		)
		return
	}

	actualHash := protocol.SHA256Hex(imgBytes)
	if expected := strings.TrimSpace(frame.SHA256); expected != "" && !strings.EqualFold(expected, actualHash) {
		wsLog.Warn("rejected incoming clip_image with sha256 mismatch", "peer", peer.DeviceName, "transfer_id", frame.ID)
		return
	}

	start := time.Now()
	ts := frame.TimestampMs
	if ts <= 0 {
		ts = protocol.NowMs()
	}
	id := strings.TrimSpace(frame.ID)
	if id == "" {
		id = protocol.NewUUID()
	}

	// Normalize image to PNG for Windows clipboard (PNG + CF_DIB) and register
	// both original and normalized hashes in EchoGuard BEFORE writing to clipboard.
	pngBytes, pngErr := clipboard.EncodeImageAsPNG(imgBytes)
	s.echoGuard.MarkReceived(actualHash)
	if pngErr == nil && len(pngBytes) > 0 {
		s.echoGuard.MarkReceived(protocol.SHA256Hex(pngBytes))
	}

	// Auto-save image to Downloads/Flick/ with collision resolution.
	rawName := strings.TrimSpace(frame.FileName)
	if rawName == "" {
		rawName = fmt.Sprintf("screenshot-%d%s", ts, extensionForImageMime(frame.MimeType))
	}
	safeName := SanitizeFileName(rawName)
	if filepath.Ext(safeName) == "" {
		safeName += extensionForImageMime(frame.MimeType)
	}

	finalName := safeName
	absFinalPath := ""
	if err := os.MkdirAll(s.SaveDir, 0o755); err == nil {
		tmpPath := filepath.Join(s.SaveDir, ".flick-img-"+protocol.NewUUID()+".tmp")
		if writeErr := os.WriteFile(tmpPath, imgBytes, 0o644); writeErr == nil {
			s.uploadMu.Lock()
			resolvedName, resolvedPath, resErr := ResolveCollisionPath(s.SaveDir, safeName)
			var renameErr error
			if resErr == nil {
				renameErr = os.Rename(tmpPath, resolvedPath)
			}
			s.uploadMu.Unlock()

			if resErr == nil && renameErr == nil {
				finalName = resolvedName
				if abs, absErr := filepath.Abs(resolvedPath); absErr == nil {
					absFinalPath = abs
				} else {
					absFinalPath = resolvedPath
				}
			} else {
				_ = os.Remove(tmpPath)
			}
		}
	}

	copied := false
	if s.Clipboard != nil && pngErr == nil && len(pngBytes) > 0 {
		if err := s.Clipboard.WriteImage(pngBytes); err == nil {
			copied = true
		} else {
			wsLog.Warn("failed to write incoming clip_image to clipboard", "transfer_id", id, "err", err)
		}
	}

	elapsedMs := time.Since(start).Milliseconds()
	if elapsedMs < 1 {
		elapsedMs = 1
	}

	item := protocol.TransferHistoryItem{
		ID:                id,
		Direction:         "incoming",
		Kind:              "image",
		PeerName:          peer.DeviceName,
		FileName:          finalName,
		SizeBytes:         int64(len(imgBytes)),
		SavedPath:         absFinalPath,
		ElapsedMs:         elapsedMs,
		CopiedToClipboard: copied,
		TimestampMs:       ts,
	}
	s.prependHistory(item)
	wsLog.Info("received clipboard image",
		"peer", peer.DeviceName,
		"transfer_id", id,
		"file", finalName,
		"size_bytes", item.SizeBytes,
		"saved_path", absFinalPath,
		"copied", copied,
		"elapsed_ms", elapsedMs,
	)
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
	stem := cleaned
	if dotIdx := strings.IndexByte(stem, '.'); dotIdx >= 0 {
		stem = stem[:dotIdx]
	}
	if isWindowsReservedName(strings.ToUpper(strings.TrimRight(stem, " "))) {
		cleaned = "_" + cleaned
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

func (s *AppState) setActiveTransfer(transfer *protocol.ActiveTransfer) {
	s.mu.Lock()
	if transfer != nil {
		cp := *transfer
		s.activeTransfer = &cp
	} else {
		s.activeTransfer = nil
	}
	s.mu.Unlock()
	s.notifyUI()
}

func (s *AppState) clearActiveTransfer(id string) {
	s.mu.Lock()
	cleared := false
	if s.activeTransfer != nil && s.activeTransfer.ID == id {
		s.activeTransfer = nil
		cleared = true
	}
	s.mu.Unlock()
	if cleared {
		s.notifyUI()
	}
}

func (s *AppState) progressThrottle() time.Duration {
	if s.ProgressThrottle > 0 {
		return s.ProgressThrottle
	}
	return 150 * time.Millisecond
}

type uploadProgressWriter struct {
	state      *AppState
	transferID string
	fileName   string
	totalBytes int64
	start      time.Time
	throttle   time.Duration
	lastEmit   time.Time
	written    int64
}

func (w *uploadProgressWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.written += int64(n)
	now := time.Now()
	if now.Sub(w.lastEmit) >= w.throttle {
		w.emit(now)
	}
	return n, nil
}

func (w *uploadProgressWriter) emit(now time.Time) {
	w.lastEmit = now
	elapsedSec := now.Sub(w.start).Seconds()
	if elapsedSec < 0.001 {
		elapsedSec = 0.001
	}
	speed := float64(w.written) / elapsedSec

	total := w.totalBytes
	progress := 0.0
	if total > 0 {
		progress = float64(w.written) / float64(total)
		if progress > 1.0 {
			progress = 1.0
		}
	} else {
		total = w.written
	}

	w.state.setActiveTransfer(&protocol.ActiveTransfer{
		ID:               w.transferID,
		Direction:        "incoming",
		Label:            fmt.Sprintf("receiving %s…", w.fileName),
		Progress:         progress,
		SpeedBytesPerSec: speed,
		BytesTransferred: w.written,
		TotalBytes:       total,
	})

	progressFrame := protocol.ControlFrame{
		Type:             "transfer_progress",
		ID:               w.transferID,
		BytesTransferred: w.written,
		TotalBytes:       total,
		SpeedBytesPerSec: speed,
	}
	if raw, err := json.Marshal(progressFrame); err == nil {
		w.state.BroadcastOutbound(string(raw))
	}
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

	expectedTotal := r.ContentLength
	if expectedTotal <= 0 {
		if rawSize := strings.TrimSpace(r.URL.Query().Get("size")); rawSize != "" {
			if parsed, parseErr := strconv.ParseInt(rawSize, 10, 64); parseErr == nil && parsed > 0 {
				expectedTotal = parsed
			}
		}
	}
	if expectedTotal < 0 {
		expectedTotal = 0
	}

	s.setActiveTransfer(&protocol.ActiveTransfer{
		ID:               transferID,
		Direction:        "incoming",
		Label:            fmt.Sprintf("receiving %s…", safeName),
		Progress:         0,
		SpeedBytesPerSec: 0,
		BytesTransferred: 0,
		TotalBytes:       expectedTotal,
	})
	defer s.clearActiveTransfer(transferID)

	limitedBody := http.MaxBytesReader(w, r.Body, s.maxUploadLimit())
	hasher := sha256.New()
	progress := &uploadProgressWriter{
		state:      s,
		transferID: transferID,
		fileName:   safeName,
		totalBytes: expectedTotal,
		start:      start,
		throttle:   s.progressThrottle(),
		lastEmit:   start,
	}
	copyBuf := make([]byte, 256*1024)
	totalBytes, copyErr := io.CopyBuffer(io.MultiWriter(file, hasher, progress), limitedBody, copyBuf)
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

func (s *AppState) stagedTTL() time.Duration {
	if s.StagedTransferTTL > 0 {
		return s.StagedTransferTTL
	}
	return 15 * time.Minute
}

func (s *AppState) pruneStagedTransfersLocked(now time.Time) {
	if s.stagedTransfers == nil {
		s.stagedTransfers = make(map[string]*stagedTransfer)
		return
	}
	ttl := s.stagedTTL()
	for id, tr := range s.stagedTransfers {
		if now.Sub(tr.CreatedAt) > ttl {
			_ = os.Remove(tr.TempPath)
			delete(s.stagedTransfers, id)
		}
	}
}

// stageOutgoingFile streams src into a staging temp file in os.TempDir() using a flat
// 256 KB buffer while computing SHA-256 incrementally, registers the transfer, sets
// activeTransfer, and broadcasts a file_offer ControlFrame over /ws.
func (s *AppState) stageOutgoingFile(src io.Reader, rawFileName, rawMimeType string, autoCopy bool) (*stagedTransfer, error) {
	safeName := SanitizeFileName(rawFileName)
	mimeType := strings.TrimSpace(rawMimeType)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	kind := "file"
	if strings.HasPrefix(strings.ToLower(mimeType), "image/") {
		kind = "image"
	}

	tmpFile, err := os.CreateTemp("", "flick-out-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("failed to create staging file: %w", err)
	}
	tmpPath := tmpFile.Name()

	maxLimit := s.maxUploadLimit()
	hasher := sha256.New()
	copyBuf := make([]byte, 256*1024)
	written, copyErr := io.CopyBuffer(io.MultiWriter(tmpFile, hasher), io.LimitReader(src, maxLimit+1), copyBuf)
	closeErr := tmpFile.Close()

	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return nil, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("failed to flush staging file: %w", closeErr)
	}
	if written > maxLimit {
		_ = os.Remove(tmpPath)
		return nil, errFileTooLarge
	}

	now := time.Now()
	transfer := &stagedTransfer{
		ID:                  protocol.NewUUID(),
		FileName:            safeName,
		MimeType:            mimeType,
		SizeBytes:           written,
		SHA256:              hex.EncodeToString(hasher.Sum(nil)),
		TempPath:            tmpPath,
		Kind:                kind,
		AutoCopyToClipboard: autoCopy,
		CreatedAt:           now,
	}

	s.stagingMu.Lock()
	s.pruneStagedTransfersLocked(now)
	s.stagedTransfers[transfer.ID] = transfer
	s.stagingMu.Unlock()

	hasPeer := s.activeConns.Load() > 0
	label := fmt.Sprintf("beaming %s…", transfer.FileName)
	staleTimeout := 12 * time.Second
	if !hasPeer {
		label = fmt.Sprintf("queued %s (open Flick on phone)…", transfer.FileName)
		staleTimeout = 5 * time.Second
	}

	s.setActiveTransfer(&protocol.ActiveTransfer{
		ID:               transfer.ID,
		Direction:        "outgoing",
		Label:            label,
		Progress:         0,
		SpeedBytesPerSec: 0,
		BytesTransferred: 0,
		TotalBytes:       transfer.SizeBytes,
	})

	// Never leave the beaming pill stuck at 0% if no peer starts downloading.
	go func(id string, wait time.Duration) {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		<-timer.C
		s.mu.Lock()
		shouldClear := s.activeTransfer != nil && s.activeTransfer.ID == id && s.activeTransfer.BytesTransferred == 0
		if shouldClear {
			s.activeTransfer = nil
		}
		s.mu.Unlock()
		if shouldClear {
			s.notifyUI()
		}
	}(transfer.ID, staleTimeout)

	offer := s.buildFileOfferFrame(transfer)
	if raw, err := json.Marshal(offer); err == nil {
		s.BroadcastOutbound(string(raw))
	}

	s.logger("download").Info("staged outgoing file",
		"transfer_id", transfer.ID,
		"file", transfer.FileName,
		"mime_type", transfer.MimeType,
		"size_bytes", transfer.SizeBytes,
		"peer_connected", hasPeer,
	)

	return transfer, nil
}

func (s *AppState) buildFileOfferFrame(transfer *stagedTransfer) protocol.ControlFrame {
	return protocol.ControlFrame{
		Type:                "file_offer",
		ID:                  transfer.ID,
		OriginDeviceID:      s.DeviceID,
		FileName:            transfer.FileName,
		MimeType:            transfer.MimeType,
		SizeBytes:           transfer.SizeBytes,
		SHA256:              transfer.SHA256,
		AutoCopyToClipboard: transfer.AutoCopyToClipboard,
		TimestampMs:         protocol.NowMs(),
	}
}

func (s *AppState) replayStagedOffers(directTx chan<- string, done <-chan struct{}) {
	now := time.Now()
	s.stagingMu.Lock()
	s.pruneStagedTransfersLocked(now)
	pending := make([]*stagedTransfer, 0, len(s.stagedTransfers))
	for _, tr := range s.stagedTransfers {
		cp := *tr
		pending = append(pending, &cp)
	}
	s.stagingMu.Unlock()

	for _, tr := range pending {
		raw, err := json.Marshal(s.buildFileOfferFrame(tr))
		if err != nil {
			continue
		}
		select {
		case directTx <- string(raw):
		case <-done:
			return
		default:
		}
	}
}

type downloadProgressWriter struct {
	ctx        context.Context
	dst        io.Writer
	state      *AppState
	transferID string
	fileName   string
	totalBytes int64
	start      time.Time
	throttle   time.Duration
	lastEmit   time.Time
	written    int64
}

func (w *downloadProgressWriter) Write(p []byte) (int, error) {
	if w.ctx != nil {
		if err := w.ctx.Err(); err != nil {
			return 0, err
		}
	}
	n, err := w.dst.Write(p)
	if n > 0 {
		w.written += int64(n)
		now := time.Now()
		if now.Sub(w.lastEmit) >= w.throttle {
			w.emit(now)
		}
	}
	return n, err
}

func (w *downloadProgressWriter) emit(now time.Time) {
	w.lastEmit = now
	elapsedSec := now.Sub(w.start).Seconds()
	if elapsedSec < 0.001 {
		elapsedSec = 0.001
	}
	speed := float64(w.written) / elapsedSec

	total := w.totalBytes
	progress := 1.0
	if total > 0 {
		progress = float64(w.written) / float64(total)
		if progress > 1.0 {
			progress = 1.0
		}
	} else {
		total = w.written
	}

	w.state.setActiveTransfer(&protocol.ActiveTransfer{
		ID:               w.transferID,
		Direction:        "outgoing",
		Label:            fmt.Sprintf("beaming %s…", w.fileName),
		Progress:         progress,
		SpeedBytesPerSec: speed,
		BytesTransferred: w.written,
		TotalBytes:       total,
	})
}

// handleDownload serves a staged outgoing file over the mTLS Bulk Data Lane using
// a flat 256 KB streaming buffer while publishing live MB/s progress to the desktop UI.
func (s *AppState) handleDownload(w http.ResponseWriter, r *http.Request) {
	dlLog := s.logger("download")
	peer, ok := s.verifiedPeerFromRequest(r)
	if !ok {
		dlLog.Warn("download rejected", "remote", r.RemoteAddr, "reason", "missing_mtls_cert")
		writeJSON(w, http.StatusForbidden, errorBody{
			Error: "mTLS client certificate required for Bulk Data Lane",
		})
		return
	}

	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "transfer id is required"})
		return
	}

	now := time.Now()
	s.stagingMu.Lock()
	s.pruneStagedTransfersLocked(now)
	tr, exists := s.stagedTransfers[id]
	var transferCopy stagedTransfer
	if exists {
		tr.DownloadStartedAt = now
		transferCopy = *tr
	}
	s.stagingMu.Unlock()

	if !exists {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "staged transfer not found"})
		return
	}

	file, err := os.Open(transferCopy.TempPath)
	if err != nil {
		dlLog.Warn("staged file missing on disk", "peer", peer.DeviceName, "transfer_id", id, "err", err)
		writeJSON(w, http.StatusNotFound, errorBody{Error: "staged file unavailable"})
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", transferCopy.MimeType)
	w.Header().Set("Content-Length", strconv.FormatInt(transferCopy.SizeBytes, 10))
	w.Header().Set("X-Flick-SHA256", transferCopy.SHA256)
	w.Header().Set("X-Flick-FileName", transferCopy.FileName)
	w.WriteHeader(http.StatusOK)

	dlCtx, cancelDl := context.WithCancel(r.Context())
	s.registerTransferCancel(transferCopy.ID, cancelDl)
	defer func() {
		s.unregisterTransferCancel(transferCopy.ID)
		cancelDl()
	}()

	progress := &downloadProgressWriter{
		ctx:        dlCtx,
		dst:        w,
		state:      s,
		transferID: transferCopy.ID,
		fileName:   transferCopy.FileName,
		totalBytes: transferCopy.SizeBytes,
		start:      now,
		throttle:   s.progressThrottle(),
		lastEmit:   now,
	}
	copyBuf := make([]byte, 256*1024)
	if _, err := io.CopyBuffer(progress, file, copyBuf); err != nil {
		dlLog.Warn("outgoing file stream interrupted",
			"peer", peer.DeviceName,
			"transfer_id", transferCopy.ID,
			"file", transferCopy.FileName,
			"err", err,
		)
		s.clearActiveTransfer(transferCopy.ID)
		if errors.Is(err, context.Canceled) {
			_ = file.Close()
			_ = os.Remove(transferCopy.TempPath)
		}
		return
	}
	progress.emit(time.Now())
}

func (s *AppState) handleOutgoingTransferComplete(peer protocol.PairedPeer, frame protocol.ControlFrame) {
	id := strings.TrimSpace(frame.ID)
	if id == "" {
		return
	}

	s.stagingMu.Lock()
	tr, exists := s.stagedTransfers[id]
	if exists {
		delete(s.stagedTransfers, id)
	}
	s.stagingMu.Unlock()

	if !exists {
		return
	}

	_ = os.Remove(tr.TempPath)
	s.clearActiveTransfer(tr.ID)

	elapsedMs := frame.ElapsedMs
	if elapsedMs <= 0 {
		refTime := tr.DownloadStartedAt
		if refTime.IsZero() {
			refTime = tr.CreatedAt
		}
		elapsedMs = time.Since(refTime).Milliseconds()
	}
	if elapsedMs < 1 {
		elapsedMs = 1
	}
	speed := uint64((tr.SizeBytes * 1000) / elapsedMs)

	item := protocol.TransferHistoryItem{
		ID:                tr.ID,
		Direction:         "outgoing",
		Kind:              tr.Kind,
		PeerName:          peer.DeviceName,
		FileName:          tr.FileName,
		SizeBytes:         tr.SizeBytes,
		SavedPath:         "",
		ElapsedMs:         elapsedMs,
		SpeedBytesPerSec:  &speed,
		CopiedToClipboard: frame.CopiedToClipboard,
		TimestampMs:       protocol.NowMs(),
	}
	s.prependHistory(item)
	s.logger("download").Info("outgoing file transfer complete",
		"peer", peer.DeviceName,
		"transfer_id", tr.ID,
		"file", tr.FileName,
		"size_bytes", tr.SizeBytes,
		"elapsed_ms", elapsedMs,
		"speed_bytes_per_sec", speed,
		"sha256_verified", frame.SHA256Verified,
	)
}

func (s *AppState) handleOutgoingTransferFailed(peer protocol.PairedPeer, frame protocol.ControlFrame) {
	id := strings.TrimSpace(frame.ID)
	if id == "" {
		return
	}

	s.stagingMu.Lock()
	tr, exists := s.stagedTransfers[id]
	if exists {
		delete(s.stagedTransfers, id)
	}
	s.stagingMu.Unlock()

	if !exists {
		return
	}

	_ = os.Remove(tr.TempPath)
	s.clearActiveTransfer(tr.ID)
	s.logger("download").Warn("outgoing file transfer failed",
		"peer", peer.DeviceName,
		"transfer_id", tr.ID,
		"file", tr.FileName,
		"reason", frame.Reason,
	)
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

func (s *AppState) handleAPIUnpair(w http.ResponseWriter, _ *http.Request) {
	if err := s.Unpair(); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to unpair peer"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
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

func (s *AppState) handleAPIAutoStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid JSON body"})
		return
	}
	if err := s.SetAutoStartEnabled(body.Enabled); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to update Start with Windows setting"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *AppState) requireConnectedPeer(action string) (int, string, bool) {
	s.mu.RLock()
	paired := s.pairedPeer != nil
	s.mu.RUnlock()
	if !paired {
		return http.StatusConflict, "no paired device — pair a phone first", false
	}
	if s.activeConns.Load() <= 0 {
		return http.StatusConflict, fmt.Sprintf("phone is offline — open Flick on your phone to %s", action), false
	}
	return 0, "", true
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
	if status, msg, ok := s.requireConnectedPeer("send text"); !ok {
		writeJSON(w, status, errorBody{Error: msg})
		return
	}
	item := s.SendText(body.Text)
	writeJSON(w, http.StatusOK, item)
}

func (s *AppState) handleAPISendFile(w http.ResponseWriter, r *http.Request) {
	rawFileName := strings.TrimSpace(r.URL.Query().Get("fileName"))
	if rawFileName == "" {
		rawFileName = "flick_file.bin"
	}
	mimeType := strings.TrimSpace(r.URL.Query().Get("mimeType"))
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	limitedBody := http.MaxBytesReader(w, r.Body, s.maxUploadLimit())
	staged, err := s.stageOutgoingFile(limitedBody, rawFileName, mimeType, false)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.Is(err, errFileTooLarge) || errors.As(err, &maxBytesErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{
				Error: "file exceeds maximum allowed size",
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, errorBody{
			Error: "failed to stage outgoing file",
		})
		return
	}

	writeJSON(w, http.StatusAccepted, stagedFileResponse{
		ID:        staged.ID,
		FileName:  staged.FileName,
		MimeType:  staged.MimeType,
		SizeBytes: staged.SizeBytes,
		SHA256:    staged.SHA256,
	})
}

func (s *AppState) registerTransferCancel(id string, cancel context.CancelFunc) {
	s.cancelMu.Lock()
	if s.activeCancels == nil {
		s.activeCancels = make(map[string]context.CancelFunc)
	}
	s.activeCancels[id] = cancel
	s.cancelMu.Unlock()
}

func (s *AppState) unregisterTransferCancel(id string) {
	s.cancelMu.Lock()
	delete(s.activeCancels, id)
	s.cancelMu.Unlock()
}

// CancelTransfer aborts a single active or staged outgoing transfer by ID
// (or the currently active transfer when id is empty). Other queued transfers remain intact.
func (s *AppState) CancelTransfer(id string) bool {
	targetID := strings.TrimSpace(id)
	if targetID == "" {
		s.mu.RLock()
		if s.activeTransfer != nil {
			targetID = s.activeTransfer.ID
		}
		s.mu.RUnlock()
	}
	if targetID == "" {
		return false
	}

	var cancelFn context.CancelFunc
	s.cancelMu.Lock()
	if fn, ok := s.activeCancels[targetID]; ok {
		cancelFn = fn
		delete(s.activeCancels, targetID)
	}
	s.cancelMu.Unlock()

	var removedTempPath string
	var hadStaged bool
	s.stagingMu.Lock()
	if tr, ok := s.stagedTransfers[targetID]; ok {
		hadStaged = true
		removedTempPath = tr.TempPath
		delete(s.stagedTransfers, targetID)
	}
	s.stagingMu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	if removedTempPath != "" {
		_ = os.Remove(removedTempPath)
	}

	s.mu.RLock()
	wasActive := s.activeTransfer != nil && s.activeTransfer.ID == targetID
	s.mu.RUnlock()

	if wasActive {
		s.clearActiveTransfer(targetID)
	}

	if cancelFn != nil || hadStaged || wasActive {
		if raw, err := json.Marshal(protocol.ControlFrame{
			Type:   "transfer_failed",
			ID:     targetID,
			Reason: "cancelled by sender",
		}); err == nil {
			s.BroadcastOutbound(string(raw))
		}
		s.logger("download").Info("cancelled active transfer", "transfer_id", targetID)
		return true
	}
	return false
}

func (s *AppState) handleAPICancelTransfer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	}
	s.CancelTransfer(body.ID)
	w.WriteHeader(http.StatusNoContent)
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

	if found.Kind == "image" && found.SavedPath != "" {
		safePath, pathErr := resolveContainedPath(s.SaveDir, found.SavedPath)
		if pathErr != nil {
			if errors.Is(pathErr, os.ErrNotExist) {
				writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
				return
			}
			writeJSON(w, http.StatusForbidden, errorBody{Error: "file path is outside the Flick save directory"})
			return
		}
		info, statErr := os.Stat(safePath)
		if statErr != nil || info.IsDir() {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}
		if s.Clipboard != nil {
			copiedImage := false
			if info.Size() > 0 && info.Size() <= protocol.MaxInlineImageBytes {
				if rawBytes, err := os.ReadFile(safePath); err == nil {
					if pngBytes, err := clipboard.EncodeImageAsPNG(rawBytes); err == nil && len(pngBytes) > 0 {
						s.echoGuard.MarkReceived(protocol.SHA256Hex(rawBytes))
						s.echoGuard.MarkReceived(protocol.SHA256Hex(pngBytes))
						if err := s.Clipboard.WriteImage(pngBytes); err == nil {
							copiedImage = true
						}
					}
				}
			}
			if !copiedImage {
				if err := s.Clipboard.WriteFiles([]string{safePath}); err != nil {
					writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to write image to clipboard"})
					return
				}
			}
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if found.Kind == "file" && found.SavedPath != "" {
		safePath, pathErr := resolveContainedPath(s.SaveDir, found.SavedPath)
		if pathErr != nil {
			if errors.Is(pathErr, os.ErrNotExist) {
				writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
				return
			}
			writeJSON(w, http.StatusForbidden, errorBody{Error: "file path is outside the Flick save directory"})
			return
		}
		if info, statErr := os.Stat(safePath); statErr != nil || info.IsDir() {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}
		if s.Clipboard != nil {
			if err := s.Clipboard.WriteFiles([]string{safePath}); err != nil {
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

func (s *AppState) handleAPIOpenFile(w http.ResponseWriter, r *http.Request) {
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
	safePath, pathErr := resolveContainedPath(s.SaveDir, found.SavedPath)
	if pathErr != nil {
		if errors.Is(pathErr, os.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}
		writeJSON(w, http.StatusForbidden, errorBody{Error: "file path is outside the Flick save directory"})
		return
	}
	if isBlockedExecutableExt(safePath) {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "opening executable files is blocked for safety"})
		return
	}
	if info, err := os.Stat(safePath); err != nil || info.IsDir() {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
		return
	}

	openFile := s.OpenFile
	if openFile == nil {
		openFile = defaultOpenFile
	}
	if err := openFile(safePath); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to open file"})
		return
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
	safePath, pathErr := resolveContainedPath(s.SaveDir, found.SavedPath)
	if pathErr != nil {
		if errors.Is(pathErr, os.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}
		writeJSON(w, http.StatusForbidden, errorBody{Error: "file path is outside the Flick save directory"})
		return
	}
	if _, err := os.Stat(safePath); err != nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
		return
	}

	reveal := s.RevealFile
	if reveal == nil {
		reveal = defaultRevealFile
	}
	if err := reveal(safePath); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to reveal file in explorer"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *AppState) handleAPIRebeam(w http.ResponseWriter, r *http.Request) {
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
	if status, msg, ok := s.requireConnectedPeer("re-beam"); !ok {
		writeJSON(w, status, errorBody{Error: msg})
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

	switch found.Kind {
	case "text":
		if found.PreviewText == "" {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "history item has no text to re-beam"})
			return
		}
		newItem := s.SendText(found.PreviewText)
		writeJSON(w, http.StatusOK, newItem)
		return

	case "image":
		savedPath := strings.TrimSpace(found.SavedPath)
		if savedPath == "" {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}
		safePath, pathErr := resolveContainedPath(s.SaveDir, savedPath)
		if pathErr != nil {
			if errors.Is(pathErr, os.ErrNotExist) {
				writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
				return
			}
			writeJSON(w, http.StatusForbidden, errorBody{Error: "file path is outside the Flick save directory"})
			return
		}
		info, err := os.Stat(safePath)
		if err != nil || info.IsDir() {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}

		fileName := strings.TrimSpace(found.FileName)
		if fileName == "" {
			fileName = filepath.Base(safePath)
		}
		mimeType := mime.TypeByExtension(filepath.Ext(fileName))
		if mimeType == "" {
			mimeType = "image/png"
		}

		if info.Size() <= protocol.MaxInlineImageBytes {
			rawBytes, readErr := os.ReadFile(safePath)
			if readErr != nil {
				writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
				return
			}
			sendBytes := rawBytes
			sendMime := mimeType
			if pngBytes, pngErr := clipboard.EncodeImageAsPNG(rawBytes); pngErr == nil && len(pngBytes) > 0 {
				sendBytes = pngBytes
				sendMime = "image/png"
			}
			newItem := s.SendImage(sendBytes, sendMime, fileName)
			writeJSON(w, http.StatusOK, newItem)
			return
		}

		f, openErr := os.Open(safePath)
		if openErr != nil {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}
		defer f.Close()

		staged, stageErr := s.stageOutgoingFile(f, fileName, mimeType, true)
		if stageErr != nil {
			if errors.Is(stageErr, errFileTooLarge) {
				writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{Error: "file exceeds maximum allowed size"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to stage outgoing image"})
			return
		}
		writeJSON(w, http.StatusAccepted, stagedFileResponse{
			ID:        staged.ID,
			FileName:  staged.FileName,
			MimeType:  staged.MimeType,
			SizeBytes: staged.SizeBytes,
			SHA256:    staged.SHA256,
		})
		return

	case "file":
		savedPath := strings.TrimSpace(found.SavedPath)
		if savedPath == "" {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}
		safePath, pathErr := resolveContainedPath(s.SaveDir, savedPath)
		if pathErr != nil {
			if errors.Is(pathErr, os.ErrNotExist) {
				writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
				return
			}
			writeJSON(w, http.StatusForbidden, errorBody{Error: "file path is outside the Flick save directory"})
			return
		}
		info, err := os.Stat(safePath)
		if err != nil || info.IsDir() {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}

		f, openErr := os.Open(safePath)
		if openErr != nil {
			writeJSON(w, http.StatusNotFound, errorBody{Error: "file no longer exists on disk"})
			return
		}
		defer f.Close()

		fileName := strings.TrimSpace(found.FileName)
		if fileName == "" {
			fileName = filepath.Base(safePath)
		}
		mimeType := mime.TypeByExtension(filepath.Ext(fileName))
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}

		staged, stageErr := s.stageOutgoingFile(f, fileName, mimeType, false)
		if stageErr != nil {
			if errors.Is(stageErr, errFileTooLarge) {
				writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{Error: "file exceeds maximum allowed size"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to stage outgoing file"})
			return
		}
		writeJSON(w, http.StatusAccepted, stagedFileResponse{
			ID:        staged.ID,
			FileName:  staged.FileName,
			MimeType:  staged.MimeType,
			SizeBytes: staged.SizeBytes,
			SHA256:    staged.SHA256,
		})
		return

	default:
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "unsupported history item kind"})
	}
}

func (s *AppState) handleAPIClearHistory(w http.ResponseWriter, _ *http.Request) {
	if err := s.ClearHistory(); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "failed to clear transfer history"})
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
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		switch strings.ToLower(host) {
		case "127.0.0.1", "localhost", "::1":
		default:
			writeJSON(w, http.StatusForbidden, errorBody{Error: "forbidden host"})
			return
		}

		origin := r.Header.Get("Origin")
		allowedOrigin := origin != "" && isAllowedLocalOrigin(origin, r.Host)

		if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") && !allowedOrigin {
			writeJSON(w, http.StatusForbidden, errorBody{Error: "cross-site request blocked"})
			return
		}

		if origin != "" {
			if !allowedOrigin {
				writeJSON(w, http.StatusForbidden, errorBody{Error: "forbidden origin"})
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		} else {
			w.Header().Set("Access-Control-Allow-Origin", "http://localhost:1420")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Flick-Client")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodDelete:
			ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
			hasClientHeader := r.Header.Get("X-Flick-Client") == "1"
			hasAllowedCT := strings.HasPrefix(ct, "application/json") || strings.HasPrefix(ct, "application/octet-stream")
			if !hasClientHeader && !hasAllowedCT {
				writeJSON(w, http.StatusForbidden, errorBody{Error: "missing required client header or content type"})
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func isAllowedLocalOrigin(origin, reqHost string) bool {
	if origin == "http://localhost:1420" || origin == "http://127.0.0.1:1420" {
		return true
	}
	return reqHost != "" && origin == "http://"+reqHost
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
