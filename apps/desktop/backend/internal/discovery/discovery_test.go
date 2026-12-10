package discovery

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"
)

func TestUDPBeaconRespondsToProbeAndIgnoresNoise(t *testing.T) {
	cfg := Config{
		DeviceID:        "win-12345678",
		DeviceName:      "WORKSTATION-PC",
		LANIP:           "192.168.1.42",
		LANPort:         41731,
		CertFingerprint: "sha256:abcdef0123456789",
	}

	beacon, err := ListenUDPBeacon("127.0.0.1:0", cfg)
	if err != nil {
		t.Fatalf("ListenUDPBeacon failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- beacon.Serve(ctx)
	}()

	clientConn, err := net.DialUDP("udp4", nil, beacon.Addr().(*net.UDPAddr))
	if err != nil {
		t.Fatalf("DialUDP failed: %v", err)
	}
	defer clientConn.Close()

	// 1. Unrelated UDP noise must not receive a response.
	if _, err := clientConn.Write([]byte("NOT_FLICK_PROBE")); err != nil {
		t.Fatalf("write noise failed: %v", err)
	}
	_ = clientConn.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	noiseBuf := make([]byte, 512)
	if n, err := clientConn.Read(noiseBuf); err == nil {
		t.Fatalf("expected timeout for unrelated UDP packet, got %q", string(noiseBuf[:n]))
	}

	// 2. Valid FLICK_DISCOVER_V1 probe must return JSON BeaconResponse.
	if _, err := clientConn.Write([]byte(ProbeMagic + "\n")); err != nil {
		t.Fatalf("write probe failed: %v", err)
	}
	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	respBuf := make([]byte, 1024)
	n, err := clientConn.Read(respBuf)
	if err != nil {
		t.Fatalf("failed reading UDP beacon response: %v", err)
	}

	var got BeaconResponse
	if err := json.Unmarshal(respBuf[:n], &got); err != nil {
		t.Fatalf("failed decoding BeaconResponse JSON: %v (raw=%q)", err, string(respBuf[:n]))
	}
	if got.DeviceID != cfg.DeviceID ||
		got.DeviceName != cfg.DeviceName ||
		got.IP != cfg.LANIP ||
		got.Port != cfg.LANPort ||
		got.CertFingerprint != cfg.CertFingerprint {
		t.Fatalf("unexpected BeaconResponse: got %+v, want %+v", got, cfg.BeaconPayload())
	}

	// 3. Context cancellation shuts down Serve cleanly with nil error.
	cancel()
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve returned error after cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("UDP beacon Serve did not exit promptly after context cancel")
	}
}

func TestConfigTXTRecords(t *testing.T) {
	cfg := Config{
		DeviceID:        "win-aabbccdd",
		DeviceName:      "DESKTOP",
		LANIP:           "10.0.0.5",
		LANPort:         41731,
		CertFingerprint: "sha256:deadbeef",
	}

	txt := cfg.TXTRecords()
	want := []string{
		"device_id=win-aabbccdd",
		"device_name=DESKTOP",
		"proto_ver=1",
		"pub_fp=sha256:deadbeef",
	}
	if len(txt) != len(want) {
		t.Fatalf("len(TXTRecords) = %d, want %d", len(txt), len(want))
	}
	for i := range want {
		if txt[i] != want[i] {
			t.Fatalf("TXTRecords[%d] = %q, want %q", i, txt[i], want[i])
		}
	}
}
