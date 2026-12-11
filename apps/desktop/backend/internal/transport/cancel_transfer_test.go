package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"flick/backend/internal/protocol"
)

func TestCancelActiveTransferOnly(t *testing.T) {
	state, err := NewAppState("127.0.0.1", 41731, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("NewAppState failed: %v", err)
	}

	first, err := state.stageOutgoingFile(strings.NewReader("first-file-payload"), "first.mkv", "video/matroska", false)
	if err != nil {
		t.Fatalf("stage first failed: %v", err)
	}
	second, err := state.stageOutgoingFile(strings.NewReader("second-file-payload"), "second.mkv", "video/matroska", false)
	if err != nil {
		t.Fatalf("stage second failed: %v", err)
	}

	state.setActiveTransfer(&protocol.ActiveTransfer{
		ID:         first.ID,
		Direction:  "outgoing",
		Label:      "Sending first.mkv",
		Progress:   0.25,
		TotalBytes: first.SizeBytes,
	})

	outbound := state.subscribeOutbound()
	defer state.unsubscribeOutbound(outbound)

	dlCtx, cancelDl := context.WithCancel(context.Background())
	state.registerTransferCancel(first.ID, cancelDl)
	defer state.unregisterTransferCancel(first.ID)

	uiSrv := httptest.NewServer(state.UIHandler())
	defer uiSrv.Close()

	body, _ := json.Marshal(map[string]string{"id": first.ID})
	req, _ := http.NewRequest(http.MethodPost, uiSrv.URL+"/api/transfers/cancel", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Flick-Client", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /api/transfers/cancel failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", resp.StatusCode)
	}

	// 1. In-flight download context must be canceled immediately.
	if !errors.Is(dlCtx.Err(), context.Canceled) {
		t.Fatalf("expected download context to be canceled, got %v", dlCtx.Err())
	}

	// 2. downloadProgressWriter must immediately stop writing once canceled.
	pw := &downloadProgressWriter{ctx: dlCtx, dst: io.Discard, state: state, transferID: first.ID}
	if _, err := pw.Write([]byte("more bytes")); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from downloadProgressWriter.Write, got %v", err)
	}

	// 3. First staged transfer & temp file removed; second queued transfer untouched.
	state.stagingMu.Lock()
	_, firstExists := state.stagedTransfers[first.ID]
	_, secondExists := state.stagedTransfers[second.ID]
	state.stagingMu.Unlock()
	if firstExists {
		t.Fatalf("expected first staged transfer to be deleted")
	}
	if !secondExists {
		t.Fatalf("expected second queued transfer to remain intact")
	}
	if _, err := os.Stat(first.TempPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected first temp file to be removed, stat err=%v", err)
	}

	// 4. Active transfer cleared and transfer_failed broadcast.
	if snap := state.Snapshot(); snap.ActiveTransfer != nil {
		t.Fatalf("expected activeTransfer to be cleared, got %+v", snap.ActiveTransfer)
	}
	select {
	case raw := <-outbound:
		var frame protocol.ControlFrame
		if err := json.Unmarshal([]byte(raw), &frame); err != nil || frame.Type != "transfer_failed" || frame.ID != first.ID {
			t.Fatalf("unexpected outbound frame: %s", raw)
		}
	case <-time.After(1 * time.Second):
		t.Fatalf("timed out waiting for transfer_failed broadcast")
	}
}
