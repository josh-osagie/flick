package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/grandcat/zeroconf"

	"flick/backend/internal/protocol"
)

const (
	// ProbeMagic is the UDP broadcast payload sent by Android peers to locate flickd
	// on routers that block or delay mDNS multicast packets.
	ProbeMagic = "FLICK_DISCOVER_V1"

	// DefaultUDPPort is the UDP port the discovery beacon listens on.
	// UDP 41731 does not conflict with TCP 41731 (the mTLS LAN server).
	DefaultUDPPort = protocol.DefaultLANPort

	// MDNSService is the DNS-SD service type advertised by flickd.
	MDNSService = "_flick._tcp"

	// MDNSDomain is the local mDNS domain.
	MDNSDomain = "local."
)

// Config holds the non-sensitive discovery metadata advertised on the LAN.
type Config struct {
	DeviceID        string
	DeviceName      string
	LANIP           string
	LANPort         int
	CertFingerprint string
}

// BeaconResponse is the JSON payload returned by the UDP discovery responder.
type BeaconResponse struct {
	DeviceID        string `json:"deviceId"`
	DeviceName      string `json:"deviceName"`
	IP              string `json:"ip"`
	Port            int    `json:"port"`
	CertFingerprint string `json:"certFingerprint"`
}

// TXTRecords builds the DNS-SD TXT key/value list advertised via mDNS.
func (c Config) TXTRecords() []string {
	return []string{
		"device_id=" + c.DeviceID,
		"device_name=" + c.DeviceName,
		fmt.Sprintf("proto_ver=%d", protocol.ProtocolVersion),
		"pub_fp=" + c.CertFingerprint,
	}
}

// BeaconPayload returns the JSON response payload for UDP discovery probes.
func (c Config) BeaconPayload() BeaconResponse {
	return BeaconResponse{
		DeviceID:        c.DeviceID,
		DeviceName:      c.DeviceName,
		IP:              c.LANIP,
		Port:            c.LANPort,
		CertFingerprint: c.CertFingerprint,
	}
}

func sanitizeInstanceName(name, fallback string) string {
	cleaned := strings.TrimSpace(name)
	cleaned = strings.ReplaceAll(cleaned, ".", "-")
	cleaned = strings.ReplaceAll(cleaned, "\r", "")
	cleaned = strings.ReplaceAll(cleaned, "\n", "")
	if cleaned == "" {
		return fallback
	}
	return cleaned
}

// findInterfacesForIP returns the network interface(s) owning targetIP so mDNS
// never advertises WSL, Hyper-V, or VPN virtual adapter addresses.
func findInterfacesForIP(targetIP string) []net.Interface {
	target := net.ParseIP(strings.TrimSpace(targetIP))
	if target == nil {
		return nil
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var matched []net.Interface
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP != nil && ipNet.IP.Equal(target) {
				matched = append(matched, iface)
				break
			}
		}
	}
	return matched
}

// StartMDNS registers `_flick._tcp.` on the LAN with non-sensitive TXT metadata
// bound strictly to cfg.LANIP (so virtual WSL/VPN IPs are never advertised)
// and shuts it down cleanly when ctx is canceled.
func StartMDNS(ctx context.Context, cfg Config) (*zeroconf.Server, error) {
	instance := sanitizeInstanceName(cfg.DeviceName, cfg.DeviceID)
	ifaces := findInterfacesForIP(cfg.LANIP)
	var (
		srv *zeroconf.Server
		err error
	)
	if ip := strings.TrimSpace(cfg.LANIP); ip != "" {
		srv, err = zeroconf.RegisterProxy(
			instance,
			MDNSService,
			MDNSDomain,
			cfg.LANPort,
			instance,
			[]string{ip},
			cfg.TXTRecords(),
			ifaces,
		)
	} else {
		srv, err = zeroconf.Register(
			instance,
			MDNSService,
			MDNSDomain,
			cfg.LANPort,
			cfg.TXTRecords(),
			ifaces,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to register mDNS service %s: %w", MDNSService, err)
	}

	go func() {
		<-ctx.Done()
		srv.Shutdown()
	}()

	return srv, nil
}

// UDPBeacon listens for ProbeMagic UDP packets and replies with JSON discovery metadata.
type UDPBeacon struct {
	conn    net.PacketConn
	payload []byte
}

// ListenUDPBeacon binds a UDP packet listener on addr (e.g. "0.0.0.0:41731" or "127.0.0.1:0").
func ListenUDPBeacon(addr string, cfg Config) (*UDPBeacon, error) {
	conn, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to bind UDP discovery beacon on %s: %w", addr, err)
	}

	payload, err := json.Marshal(cfg.BeaconPayload())
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("failed to marshal UDP beacon payload: %w", err)
	}

	return &UDPBeacon{
		conn:    conn,
		payload: payload,
	}, nil
}

// Addr returns the bound local UDP address.
func (b *UDPBeacon) Addr() net.Addr {
	return b.conn.LocalAddr()
}

// Serve handles incoming UDP discovery probes until ctx is canceled.
func (b *UDPBeacon) Serve(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		_ = b.conn.Close()
	}()

	buf := make([]byte, 512)
	for {
		n, remoteAddr, err := b.conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("UDP discovery read error: %w", err)
		}

		msg := strings.TrimSpace(string(buf[:n]))
		if msg != ProbeMagic {
			continue
		}

		_, _ = b.conn.WriteTo(b.payload, remoteAddr)
	}
}
