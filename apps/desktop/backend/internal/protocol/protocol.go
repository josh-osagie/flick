package protocol

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

const (
	ProtocolVersion     = 1
	DefaultLANPort      = 41731
	DefaultUIPort       = 41732
	MDNSServiceType     = "_flick._tcp.local."
	InlineImageMaxBytes  = 2 * 1024 * 1024   // 2 MB
	MaxInlineImageBytes  = InlineImageMaxBytes
	MaxControlFrameBytes = 4 * 1024 * 1024   // 4 MB (accommodates base64 of 2 MB image + JSON overhead)
	MaxFileBytes         = 500 * 1024 * 1024 // 500 MB
	MaxHistoryItems      = 20
	EchoSuppressionTTL   = 3 * time.Second
	PairingTokenTTLMs   = 5 * 60 * 1000 // 5 minutes
)

func NowMs() int64 {
	return time.Now().UnixMilli()
}

func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// NewUUID generates an RFC 4122 v4 UUID using crypto/rand.
func NewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type PairedPeer struct {
	DeviceID        string `json:"deviceId"`
	DeviceName      string `json:"deviceName"`
	Platform        string `json:"platform"`
	CertFingerprint string `json:"certFingerprint"`
	LastKnownIP     string `json:"lastKnownIp,omitempty"`
	LastKnownPort   int    `json:"lastKnownPort,omitempty"`
	PairedAtMs      int64  `json:"pairedAtMs"`
}

type QrPairingPayload struct {
	V               int    `json:"v"`
	IP              string `json:"ip"`
	Port            int    `json:"port"`
	DeviceID        string `json:"deviceId"`
	DeviceName      string `json:"deviceName"`
	Platform        string `json:"platform"`
	CertFingerprint string `json:"certFingerprint"`
	PairingToken    string `json:"pairingToken"`
	ExpiresAtMs     int64  `json:"expiresAtMs"`
}

type PairRequest struct {
	PairingToken string `json:"pairingToken"`
	DeviceID     string `json:"deviceId"`
	DeviceName   string `json:"deviceName"`
	Platform     string `json:"platform"`
	CertPEM      string `json:"certPem"`
}

type PairResponse struct {
	DeviceID        string `json:"deviceId"`
	DeviceName      string `json:"deviceName"`
	Platform        string `json:"platform"`
	CertFingerprint string `json:"certFingerprint"`
	PairedAtMs      int64  `json:"pairedAtMs"`
}

// ControlFrame mirrors the discriminated union ControlFrameSchema in @flick/protocol.
type ControlFrame struct {
	Type string `json:"type"`

	// hello
	ProtocolVersion int    `json:"protocolVersion,omitempty"`
	DeviceID        string `json:"deviceId,omitempty"`
	DeviceName      string `json:"deviceName,omitempty"`
	Platform        string `json:"platform,omitempty"`

	// ping / pong
	Seq          uint64 `json:"seq,omitempty"`
	SentAtMs     int64  `json:"sentAtMs,omitempty"`
	ReceivedAtMs int64  `json:"receivedAtMs,omitempty"`

	// clip_text / clip_image / clip_image_inline / file_offer / file_ack / transfer_*
	ID                  string `json:"id,omitempty"`
	OriginDeviceID      string `json:"originDeviceId,omitempty"`
	Text                string `json:"text,omitempty"`
	MimeType            string `json:"mimeType,omitempty"`
	DataBase64          string `json:"dataBase64,omitempty"`
	Base64              string `json:"base64,omitempty"`
	Width               int    `json:"width,omitempty"`
	Height              int    `json:"height,omitempty"`
	FileName            string `json:"fileName,omitempty"`
	SizeBytes           int64  `json:"sizeBytes,omitempty"`
	SHA256              string `json:"sha256,omitempty"`
	AutoCopyToClipboard bool   `json:"autoCopyToClipboard,omitempty"`
	TimestampMs         int64  `json:"timestampMs,omitempty"`

	// file_ack
	Accepted   bool   `json:"accepted,omitempty"`
	UploadPath string `json:"uploadPath,omitempty"`
	Reason     string `json:"reason,omitempty"`

	// transfer_progress
	BytesTransferred int64   `json:"bytesTransferred,omitempty"`
	TotalBytes       int64   `json:"totalBytes,omitempty"`
	SpeedBytesPerSec float64 `json:"speedBytesPerSec,omitempty"`

	// transfer_complete
	SavedPath         string `json:"savedPath,omitempty"`
	CopiedToClipboard bool   `json:"copiedToClipboard,omitempty"`
	ElapsedMs         int64  `json:"elapsedMs,omitempty"`
	SHA256Verified    bool   `json:"sha256Verified,omitempty"`
}

type TransferHistoryItem struct {
	ID                string  `json:"id"`
	Direction         string  `json:"direction"`
	Kind              string  `json:"kind"`
	PeerName          string  `json:"peerName"`
	PreviewText       string  `json:"previewText,omitempty"`
	FileName          string  `json:"fileName,omitempty"`
	SizeBytes         int64   `json:"sizeBytes"`
	SavedPath         string  `json:"savedPath,omitempty"`
	ElapsedMs         int64   `json:"elapsedMs"`
	SpeedBytesPerSec  *uint64 `json:"speedBytesPerSec,omitempty"`
	CopiedToClipboard bool    `json:"copiedToClipboard"`
	TimestampMs       int64   `json:"timestampMs"`
}

type PeerConnectionState struct {
	Status     string      `json:"status"`
	Peer       *PairedPeer `json:"peer,omitempty"`
	LatencyMs  *int64      `json:"latencyMs,omitempty"`
	LANAddress string      `json:"lanAddress"`
}

type ActiveTransfer struct {
	ID               string  `json:"id"`
	Direction        string  `json:"direction"`
	Label            string  `json:"label"`
	Progress         float64 `json:"progress"`
	SpeedBytesPerSec float64 `json:"speedBytesPerSec"`
	BytesTransferred int64   `json:"bytesTransferred"`
	TotalBytes       int64   `json:"totalBytes"`
}

type DesktopSnapshot struct {
	Connection     PeerConnectionState   `json:"connection"`
	Paused         bool                  `json:"paused"`
	AutoStart      bool                  `json:"autoStart"`
	SaveDir        string                `json:"saveDir"`
	LANIP          string                `json:"lanIp"`
	LANPort        int                   `json:"lanPort"`
	History        []TransferHistoryItem `json:"history"`
	ActiveTransfer *ActiveTransfer       `json:"activeTransfer,omitempty"`
}

// EchoGuard prevents infinite bidirectional clipboard ping-pong loops by remembering
// recently received payload hashes for a configurable TTL (default 3s).
type EchoGuard struct {
	mu   sync.Mutex
	ttl  time.Duration
	seen map[string]time.Time
}

func NewEchoGuard(ttl time.Duration) *EchoGuard {
	if ttl <= 0 {
		ttl = EchoSuppressionTTL
	}
	return &EchoGuard{
		ttl:  ttl,
		seen: make(map[string]time.Time),
	}
}

func (g *EchoGuard) MarkReceived(hash string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	g.pruneLocked(now)
	g.seen[hash] = now.Add(g.ttl)
}

func (g *EchoGuard) ShouldSuppress(hash string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	g.pruneLocked(now)
	exp, ok := g.seen[hash]
	return ok && !now.After(exp)
}

func (g *EchoGuard) pruneLocked(now time.Time) {
	for h, exp := range g.seen {
		if now.After(exp) {
			delete(g.seen, h)
		}
	}
}
