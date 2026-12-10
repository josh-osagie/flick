package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupDualSinkAndRedaction(t *testing.T) {
	t.Parallel()

	logDir := t.TempDir()
	var console bytes.Buffer
	noColor := false

	logger, logPath, closeFn, err := Setup(Config{
		Level:   slog.LevelDebug,
		LogDir:  logDir,
		Console: &console,
		Color:   &noColor,
	})
	if err != nil {
		t.Fatalf("Setup failed: %v", err)
	}
	defer func() {
		if err := closeFn(); err != nil {
			t.Errorf("closeFn failed: %v", err)
		}
	}()

	expectedPath := filepath.Join(logDir, LogFileName)
	if logPath != expectedPath {
		t.Fatalf("expected logPath %q, got %q", expectedPath, logPath)
	}

	logger.With("component", "pairing").Info(
		"peer paired",
		"peer", "Pixel 9",
		"pairing_token", "super-secret-token",
		"cert_pem", "-----BEGIN CERTIFICATE-----",
		"text", "my-bank-password",
		"size_bytes", 128,
		slog.Group("auth", slog.String("private_key", "raw-key-material")),
	)

	consoleOut := console.String()
	for _, secret := range []string{"super-secret-token", "BEGIN CERTIFICATE", "my-bank-password", "raw-key-material"} {
		if strings.Contains(consoleOut, secret) {
			t.Errorf("console output leaked sensitive value %q:\n%s", secret, consoleOut)
		}
	}
	if !strings.Contains(consoleOut, "[pairing]") || !strings.Contains(consoleOut, `peer="Pixel 9"`) || !strings.Contains(consoleOut, "size_bytes=128") {
		t.Errorf("console output missing expected structured fields:\n%s", consoleOut)
	}
	if !strings.Contains(consoleOut, "pairing_token=[REDACTED]") {
		t.Errorf("console output missing redacted marker:\n%s", consoleOut)
	}

	rawFile, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed to read log file: %v", err)
	}
	line := strings.TrimSpace(string(rawFile))
	for _, secret := range []string{"super-secret-token", "BEGIN CERTIFICATE", "my-bank-password", "raw-key-material"} {
		if strings.Contains(line, secret) {
			t.Errorf("file log leaked sensitive value %q:\n%s", secret, line)
		}
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(line), &parsed); err != nil {
		t.Fatalf("log file line is not valid JSON: %v\nline: %s", err, line)
	}
	if parsed["component"] != "pairing" {
		t.Errorf("expected component=pairing, got %v", parsed["component"])
	}
	if parsed["msg"] != "peer paired" {
		t.Errorf("expected msg='peer paired', got %v", parsed["msg"])
	}
	if parsed["pairing_token"] != "[REDACTED]" {
		t.Errorf("expected pairing_token=[REDACTED], got %v", parsed["pairing_token"])
	}
	if parsed["text"] != "[REDACTED]" {
		t.Errorf("expected text=[REDACTED], got %v", parsed["text"])
	}
	if _, ok := parsed["time"].(string); !ok {
		t.Errorf("expected RFC3339 time string in JSON log, got %T", parsed["time"])
	}
}

func TestRotatingFileWriter(t *testing.T) {
	t.Parallel()

	logPath := filepath.Join(t.TempDir(), "flickd.log")
	w, err := NewRotatingFileWriter(logPath, 64, 2)
	if err != nil {
		t.Fatalf("NewRotatingFileWriter failed: %v", err)
	}
	defer w.Close()

	chunk := []byte(strings.Repeat("a", 40) + "\n")
	for i := 0; i < 6; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatalf("write %d failed: %v", i, err)
		}
	}

	if _, err := os.Stat(logPath); err != nil {
		t.Errorf("expected active log file to exist: %v", err)
	}
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Errorf("expected backup .1 to exist: %v", err)
	}
	if _, err := os.Stat(logPath + ".2"); err != nil {
		t.Errorf("expected backup .2 to exist: %v", err)
	}
	if _, err := os.Stat(logPath + ".3"); !os.IsNotExist(err) {
		t.Errorf("expected backup .3 to be pruned, got err=%v", err)
	}
}

func TestShortFingerprintAndParseLevel(t *testing.T) {
	t.Parallel()

	if got := ShortFingerprint("abcdef0123456789abcdef"); got != "abcdef012345…" {
		t.Errorf("unexpected ShortFingerprint: %q", got)
	}
	if got := ShortFingerprint("sha256:abcdef0123456789abcdef"); got != "sha256:abcdef012345…" {
		t.Errorf("unexpected prefixed ShortFingerprint: %q", got)
	}
	if got := ShortFingerprint("short"); got != "short" {
		t.Errorf("unexpected ShortFingerprint for short input: %q", got)
	}
	if ParseLevel("DEBUG") != slog.LevelDebug {
		t.Errorf("expected LevelDebug")
	}
	if ParseLevel("warn") != slog.LevelWarn {
		t.Errorf("expected LevelWarn")
	}
	if ParseLevel("error") != slog.LevelError {
		t.Errorf("expected LevelError")
	}
	if ParseLevel("unknown") != slog.LevelInfo {
		t.Errorf("expected default LevelInfo")
	}
}
