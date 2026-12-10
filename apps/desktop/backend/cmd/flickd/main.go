package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"os/signal"
	"strings"
	"syscall"

	"flick/backend/internal/crypto"
	"flick/backend/internal/discovery"
	"flick/backend/internal/protocol"
	"flick/backend/internal/transport"
)

func main() {
	lanIP := detectLANIP()
	configDir := crypto.DefaultConfigDir()
	saveDir := transport.DefaultSaveDir()

	state, err := transport.NewAppState(lanIP, protocol.DefaultLANPort, configDir, saveDir)
	if err != nil {
		log.Fatalf("flickd: failed to initialize state: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	lanAddr := fmt.Sprintf("0.0.0.0:%d", protocol.DefaultLANPort)
	uiAddr := fmt.Sprintf("127.0.0.1:%d", protocol.DefaultUIPort)
	udpAddr := fmt.Sprintf("0.0.0.0:%d", discovery.DefaultUDPPort)

	discCfg := discovery.Config{
		DeviceID:        state.DeviceID,
		DeviceName:      state.DeviceName,
		LANIP:           lanIP,
		LANPort:         protocol.DefaultLANPort,
		CertFingerprint: state.CertFingerprint,
	}

	if _, err := discovery.StartMDNS(ctx, discCfg); err != nil {
		log.Printf("flickd: warning: mDNS advertisement unavailable (%v); falling back to UDP beacon", err)
	} else {
		log.Printf("flickd: mDNS advertising %s.%s on %s:%d", discovery.MDNSService, discovery.MDNSDomain, lanIP, protocol.DefaultLANPort)
	}

	udpBeacon, err := discovery.ListenUDPBeacon(udpAddr, discCfg)
	if err != nil {
		log.Printf("flickd: warning: UDP discovery beacon unavailable on %s (%v)", udpAddr, err)
	} else {
		log.Printf("flickd: UDP discovery beacon listening on udp://%s", udpAddr)
	}

	log.Printf("flickd: device=%s (%s) fingerprint=%s", state.DeviceName, state.DeviceID, state.CertFingerprint)
	log.Printf("flickd: mTLS LAN server listening on https://%s (LAN %s:%d)", lanAddr, lanIP, protocol.DefaultLANPort)
	log.Printf("flickd: local UI API listening on http://%s", uiAddr)
	log.Printf("flickd: starting event-driven clipboard watcher")

	errCh := make(chan error, 4)
	go func() {
		errCh <- state.StartLANServer(ctx, lanAddr)
	}()
	go func() {
		errCh <- state.StartUIServer(ctx, uiAddr)
	}()
	if udpBeacon != nil {
		go func() {
			if err := udpBeacon.Serve(ctx); err != nil {
				log.Printf("flickd: UDP discovery beacon stopped: %v", err)
			}
		}()
	}
	go func() {
		if err := state.StartClipboardWatcher(ctx); err != nil {
			log.Printf("flickd: clipboard watcher stopped: %v", err)
		}
	}()

	select {
	case <-ctx.Done():
		log.Printf("flickd: shutting down cleanly")
	case err := <-errCh:
		if err != nil {
			log.Fatalf("flickd: server error: %v", err)
		}
	}
}

func detectLANIP() string {
	type candidate struct {
		ip    string
		score int
	}

	var best candidate
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			lower := strings.ToLower(iface.Name)
			// Skip VPNs, tunnels, and virtual switches (Cloudflare WARP, WSL, Hyper-V, Docker, VMware, etc.)
			if isVirtualOrVPNInterface(lower) {
				continue
			}

			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok || ipNet.IP == nil {
					continue
				}
				v4 := ipNet.IP.To4()
				if v4 == nil || v4.IsLoopback() || v4.IsLinkLocalUnicast() {
					continue
				}
				ones, _ := ipNet.Mask.Size()
				if ones == 32 {
					// Point-to-point VPN tunnel address (e.g. Cloudflare WARP 172.16.0.2/32)
					continue
				}

				score := 10
				if strings.Contains(lower, "wi-fi") || strings.Contains(lower, "wifi") || strings.Contains(lower, "wlan") {
					score += 50
				} else if strings.Contains(lower, "ethernet") || strings.Contains(lower, "eth") {
					score += 40
				}
				if v4.IsPrivate() {
					score += 20
				}
				if score > best.score {
					best = candidate{ip: v4.String(), score: score}
				}
			}
		}
	}

	if best.ip != "" {
		return best.ip
	}

	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil && !addr.IP.IsLoopback() {
			return addr.IP.String()
		}
	}

	return "127.0.0.1"
}

func isVirtualOrVPNInterface(lowerName string) bool {
	blocked := []string{
		"warp", "cloudflare", "vethernet", "wsl", "hyper-v",
		"docker", "vbox", "virtualbox", "vmware", "tailscale",
		"wireguard", "zerotier", "tun", "tap", "wg", "vpn", "nordlynx",
	}
	for _, token := range blocked {
		if strings.Contains(lowerName, token) {
			return true
		}
	}
	return false
}
