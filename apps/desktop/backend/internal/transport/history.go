package transport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"flick/backend/internal/protocol"
)

const transferHistoryFile = "transfer_history.json"

func loadTransferHistory(configDir string) []protocol.TransferHistoryItem {
	filePath := filepath.Join(configDir, transferHistoryFile)
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return make([]protocol.TransferHistoryItem, 0)
	}

	var items []protocol.TransferHistoryItem
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return make([]protocol.TransferHistoryItem, 0)
	}

	if len(items) > protocol.MaxHistoryItems {
		items = items[:protocol.MaxHistoryItems]
	}
	return items
}

func persistTransferHistory(filePath string, items []protocol.TransferHistoryItem) error {
	if filePath == "" {
		return nil
	}
	if items == nil {
		items = make([]protocol.TransferHistoryItem, 0)
	}
	if len(items) > protocol.MaxHistoryItems {
		items = items[:protocol.MaxHistoryItems]
	}

	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize transfer history: %w", err)
	}

	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("failed to create history dir: %w", err)
	}

	tmpPath := filePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return fmt.Errorf("failed to write transfer_history.json temp file: %w", err)
	}
	if err := os.Rename(tmpPath, filePath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to replace transfer_history.json: %w", err)
	}
	return nil
}
