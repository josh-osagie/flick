package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"flick/backend/internal/crypto"
	"flick/backend/internal/discovery"
	"flick/backend/internal/instance"
	"flick/backend/internal/logging"
	"flick/backend/internal/protocol"
	"flick/backend/internal/transport"
	"flick/backend/internal/tray"
	"flick/backend/internal/webui"
)

func main() {
	lanIP := detectLANIP()
	configDir := crypto.DefaultConfigDir()
	saveDir := transport.DefaultSaveDir()

	logDir := strings.TrimSpace(os.Getenv("FLICK_LOG_DIR"))
	if logDir == "" {
		logDir = filepath.Join(configDir, "logs")
	}

	logger, logPath, closeLogs, err := logging.Setup(logging.Config{
		Level:  logging.ParseLevel(os.Getenv("FLICK_LOG_LEVEL")),
		LogDir: logDir,
	})
	if err != nil {
		// Fall back to console-only logging if the local log file cannot be opened.
		logger, _, closeLogs, _ = logging.Setup(logging.Config{
			Level: logging.ParseLevel(os.Getenv("FLICK_LOG_LEVEL")),
		})
		logger.With("component", "flickd").Warn("local log file unavailable, using console only", "dir", logDir, "err", err)
	}
	defer func() { _ = closeLogs() }()
	slog.SetDefault(logger)

	appLog := logger.With("component", "flickd")
	discLog := logger.With("component", "discovery")
	clipLog := logger.With("component", "clipboard")

	opts, err := parseLaunchOptions(os.Args[1:])
	if err != nil {
		appLog.Error("invalid launch flags", "args", os.Args[1:], "err", err)
		_ = closeLogs()
		os.Exit(2)
	}

	lanAddr := fmt.Sprintf("0.0.0.0:%d", protocol.DefaultLANPort)
	uiAddr := fmt.Sprintf("127.0.0.1:%d", protocol.DefaultUIPort)
	udpAddr := fmt.Sprintf("0.0.0.0:%d", discovery.DefaultUDPPort)
	uiURL := tray.ResolveDashboardURL(uiAddr, webui.HasEmbeddedUI())

	lock, err := instance.Acquire(instance.LockName)
	if err != nil {
		appLog.Warn("single-instance lock unavailable, continuing", "err", err)
	} else {
		defer lock.Release()
		if lock.AlreadyRunning() {
			if !opts.Background {
				if err := tray.OpenDashboard(uiURL); err != nil {
					appLog.Warn("failed to open existing Flick dashboard", "url", uiURL, "err", err)
				}
			}
			appLog.Info("flick is already running; handing off to existing instance", "url", uiURL, "background", opts.Background)
			return
		}
	}

	state, err := transport.NewAppState(lanIP, protocol.DefaultLANPort, configDir, saveDir)
	if err != nil {
		appLog.Error("failed to initialize state", "err", err)
		os.Exit(1)
	}
	state.Logger = logger
	state.GetAutoStart = tray.IsAutoStartEnabled
	state.SetAutoStart = tray.SetAutoStartEnabled

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()

	appLog.Info("starting flickd",
		"device", state.DeviceName,
		"device_id", state.DeviceID,
		"fingerprint", logging.ShortFingerprint(state.CertFingerprint),
	)
	if logPath != "" {
		appLog.Info("local log file ready", "path", logPath)
	}

	discCfg := discovery.Config{
		DeviceID:        state.DeviceID,
		DeviceName:      state.DeviceName,
		LANIP:           lanIP,
		LANPort:         protocol.DefaultLANPort,
		CertFingerprint: state.CertFingerprint,
	}

	if _, err := discovery.StartMDNS(ctx, discCfg); err != nil {
		discLog.Warn("mDNS unavailable, falling back to UDP beacon", "err", err)
	} else {
		discLog.Info("mDNS advertising",
			"service", discovery.MDNSService+"."+discovery.MDNSDomain,
			"lan", fmt.Sprintf("%s:%d", lanIP, protocol.DefaultLANPort),
		)
	}

	udpBeacon, err := discovery.ListenUDPBeacon(udpAddr, discCfg)
	if err != nil {
		discLog.Warn("UDP discovery beacon unavailable", "addr", udpAddr, "err", err)
	} else {
		discLog.Info("UDP discovery beacon listening", "addr", "udp://"+udpAddr)
	}

	appLog.Info("mTLS LAN server listening",
		"addr", "https://"+lanAddr,
		"lan", fmt.Sprintf("%s:%d", lanIP, protocol.DefaultLANPort),
	)
	appLog.Info("local UI API listening", "addr", "http://"+uiAddr)
	clipLog.Info("starting event-driven clipboard watcher")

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
				discLog.Warn("UDP discovery beacon stopped", "err", err)
			}
		}()
	}
	go func() {
		if err := state.StartClipboardWatcher(ctx); err != nil {
			clipLog.Warn("clipboard watcher stopped", "err", err)
		}
	}()
	var trayDone chan struct{}
	if os.Getenv("FLICK_DISABLE_TRAY") != "1" {
		trayDone = make(chan struct{})
		go func() {
			defer close(trayDone)
			err := tray.Run(ctx, tray.Config{
				Tooltip: tray.DefaultTooltip,
				UIURL:   uiURL,
				Logger:  logger,
			}, tray.Callbacks{
				OnOpen: func() {
					if err := tray.OpenDashboard(uiURL); err != nil {
						appLog.Warn("failed to open Flick dashboard", "url", uiURL, "err", err)
					}
				},
				IsPaused: state.IsPaused,
				OnTogglePause: func() {
					state.SetPaused(!state.IsPaused())
				},
				IsAutoStart: tray.IsAutoStartEnabled,
				OnToggleAutoStart: func() error {
					return state.SetAutoStartEnabled(!tray.IsAutoStartEnabled())
				},
				OnQuit: cancel,
			})
			if err != nil {
				appLog.Warn("system tray stopped", "err", err)
			}
		}()
	}

	if shouldOpenDashboardOnLaunch(opts, webui.HasEmbeddedUI()) {
		go func() {
			if !waitForServerReady(ctx, uiAddr, 3*time.Second) {
				return
			}
			if err := tray.OpenDashboard(uiURL); err != nil {
				appLog.Warn("failed to open Flick dashboard on launch", "url", uiURL, "err", err)
			}
		}()
	}

	exitCode := 0
	select {
	case <-ctx.Done():
		appLog.Info("shutting down cleanly")
	case err := <-errCh:
		if err != nil {
			appLog.Error("server exited with error", "err", err)
			exitCode = 1
			cancel()
		}
	}

	if trayDone != nil {
		select {
		case <-trayDone:
		case <-time.After(2 * time.Second):
		}
	}
	if exitCode != 0 {
		_ = closeLogs()
		os.Exit(exitCode)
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
