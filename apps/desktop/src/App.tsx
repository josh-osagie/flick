import { useCallback, useEffect, useRef, useState } from "react";
import { AnimatePresence } from "framer-motion";
import { MAX_HISTORY_ITEMS, type TransferHistoryItem } from "@flick/protocol";
import {
  cancelActiveTransfer,
  clearTransferHistory,
  copyHistoryItem,
  getDesktopSnapshot,
  openHistoryFile,
  rebeamHistoryItem,
  sendClipboardText,
  sendFileToPeer,
  setAutoStart,
  setSyncPaused,
  subscribeDesktopSnapshots,
  unpairDesktopPeer,
  type ActiveTransfer,
  type DesktopSnapshot,
} from "./lib/bridge";
import { useAppRoute } from "./lib/route";
import { useToasts } from "./lib/useToasts";
import { FloatingPill } from "./components/FloatingPill";
import { PairingModal } from "./components/PairingModal";
import { ToastViewport } from "./components/ToastViewport";
import { DashboardPage } from "./pages/DashboardPage";
import { LandingPage } from "./pages/LandingPage";

export function App() {
  const isPillWindow =
    typeof window !== "undefined" &&
    new URLSearchParams(window.location.search).get("window") === "pill";

  const [route, navigate] = useAppRoute();
  const [snapshot, setSnapshot] = useState<DesktopSnapshot | null>(null);
  const [draftText, setDraftText] = useState("");
  const [showPairing, setShowPairing] = useState(false);
  const showPairingRef = useRef(false);
  const pairingBaselineRef = useRef<{ deviceId: string | null; pairedAtMs: number | null }>({
    deviceId: null,
    pairedAtMs: null,
  });
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [rebeamedId, setRebeamedId] = useState<string | null>(null);
  const { toasts, showToast, dismissToast } = useToasts();
  const [activeTransfer, setActiveTransfer] = useState<ActiveTransfer | null>(null);
  const stagingAbortRef = useRef<AbortController | null>(null);
  const [latestPillEvent, setLatestPillEvent] = useState<TransferHistoryItem | null>(null);
  const pillTimerRef = useRef<number | null>(null);
  const pillHoveredRef = useRef(false);
  const latestPillEventRef = useRef<TransferHistoryItem | null>(null);
  const lastTopHistoryIdRef = useRef<string | null>(null);

  const PILL_DISMISS_MS = 2500;

  const clearPillTimer = useCallback(() => {
    if (pillTimerRef.current !== null) {
      window.clearTimeout(pillTimerRef.current);
      pillTimerRef.current = null;
    }
  }, []);

  const schedulePillDismiss = useCallback(() => {
    clearPillTimer();
    if (pillHoveredRef.current) return;
    pillTimerRef.current = window.setTimeout(() => {
      latestPillEventRef.current = null;
      setLatestPillEvent(null);
      pillTimerRef.current = null;
    }, PILL_DISMISS_MS);
  }, [clearPillTimer]);

  const dismissPill = useCallback(() => {
    clearPillTimer();
    latestPillEventRef.current = null;
    setLatestPillEvent(null);
  }, [clearPillTimer]);

  const flashPill = useCallback(
    (item: TransferHistoryItem) => {
      latestPillEventRef.current = item;
      setLatestPillEvent(item);
      schedulePillDismiss();
    },
    [schedulePillDismiss],
  );

  const handlePillHoverChange = useCallback(
    (hovered: boolean) => {
      pillHoveredRef.current = hovered;
      if (hovered) {
        clearPillTimer();
      } else if (latestPillEventRef.current) {
        schedulePillDismiss();
      }
    },
    [clearPillTimer, schedulePillDismiss],
  );

  useEffect(() => {
    void getDesktopSnapshot().then((initial) => {
      lastTopHistoryIdRef.current = initial.history[0]?.id ?? null;
      setSnapshot(initial);
    });

    return subscribeDesktopSnapshots((next) => {
      const nextTop = next.history[0];
      if (
        nextTop &&
        lastTopHistoryIdRef.current !== null &&
        nextTop.id !== lastTopHistoryIdRef.current
      ) {
        flashPill(nextTop);
      }
      lastTopHistoryIdRef.current = nextTop?.id ?? null;

      if (showPairingRef.current && next.connection.peer) {
        const baseline = pairingBaselineRef.current;
        const peer = next.connection.peer;
        const isNewPairing =
          peer.deviceId !== baseline.deviceId || peer.pairedAtMs !== baseline.pairedAtMs;
        if (isNewPairing) {
          showPairingRef.current = false;
          setShowPairing(false);
          showToast({
            tone: "success",
            message: `Paired with ${peer.deviceName}`,
            dedupeKey: "pairing-status",
          });
        }
      }

      setSnapshot(next);
    });
  }, [flashPill, showToast]);

  const handleOpenPairing = useCallback(() => {
    const peer = snapshot?.connection.peer;
    pairingBaselineRef.current = {
      deviceId: peer?.deviceId ?? null,
      pairedAtMs: peer?.pairedAtMs ?? null,
    };
    showPairingRef.current = true;
    setShowPairing(true);
  }, [snapshot?.connection.peer]);

  const handleClosePairing = useCallback(() => {
    showPairingRef.current = false;
    setShowPairing(false);
  }, []);

  const handlePairingQrReady = useCallback(() => {
    showToast({
      tone: "info",
      message: "Pairing started — scan QR with Flick on Android",
      dedupeKey: "pairing-status",
    });
  }, [showToast]);

  useEffect(() => {
    return () => {
      if (pillTimerRef.current !== null) {
        window.clearTimeout(pillTimerRef.current);
      }
    };
  }, []);

  const handleTogglePause = async () => {
    if (!snapshot) return;
    const next = !snapshot.paused;
    setSnapshot({ ...snapshot, paused: next });
    await setSyncPaused(next);
  };

  const handleToggleAutoStart = async () => {
    if (!snapshot) return;
    const prev = snapshot.autoStart;
    const next = !prev;
    setSnapshot({ ...snapshot, autoStart: next });
    const res = await setAutoStart(next);
    if (!res.ok) {
      setSnapshot((cur) => (cur ? { ...cur, autoStart: prev } : cur));
      showToast({
        tone: "error",
        message: res.error ?? "Could not update Start with Windows setting",
      });
    }
  };

  const handleUnpair = async () => {
    const prevPeerName = snapshot?.connection.peer?.deviceName;
    setSnapshot((prev) =>
      prev
        ? {
            ...prev,
            paused: false,
            activeTransfer: null,
            connection: {
              ...prev.connection,
              status: "unpaired",
              peer: undefined,
              latencyMs: undefined,
            },
          }
        : prev,
    );
    setActiveTransfer(null);
    await unpairDesktopPeer();
    showToast({
      tone: "info",
      message: prevPeerName ? `Unpaired ${prevPeerName}` : "Device unpaired",
      dedupeKey: "pairing-status",
    });
  };

  const handleSendText = async () => {
    const trimmed = draftText.trim();
    if (!trimmed || !snapshot) return;
    const res = await sendClipboardText(trimmed);
    if (!res.ok) {
      showToast({
        tone: "error",
        message: res.error,
        dedupeKey: "send-text-error",
      });
      return;
    }
    setDraftText("");
    const { item } = res;
    lastTopHistoryIdRef.current = item.id;
    setSnapshot((prev) => {
      if (!prev) return prev;
      if (prev.history.some((h) => h.id === item.id)) return prev;
      return { ...prev, history: [item, ...prev.history].slice(0, MAX_HISTORY_ITEMS) };
    });
    flashPill(item);
  };

  const handleBeamFiles = async (files: File[]) => {
    const peerConnected = snapshot?.connection.status === "connected";
    const peerName = snapshot?.connection.peer?.deviceName ?? "your phone";

    for (const file of files) {
      const localId = crypto.randomUUID();
      setActiveTransfer({
        id: localId,
        direction: "outgoing",
        label: `Staging ${file.name}…`,
        progress: 0,
        speedBytesPerSec: 0,
        bytesTransferred: 0,
        totalBytes: file.size,
      });

      const abortController = new AbortController();
      stagingAbortRef.current = abortController;
      const staged = await sendFileToPeer(file, abortController.signal);
      if (stagingAbortRef.current === abortController) {
        stagingAbortRef.current = null;
      }
      if (abortController.signal.aborted) {
        setActiveTransfer((cur) => (cur?.id === localId ? null : cur));
        continue;
      }
      if (!staged) {
        setActiveTransfer((cur) => (cur?.id === localId ? null : cur));
        showToast({
          tone: "error",
          message: `Could not send ${file.name} — check size (max 500 MB) and that flickd is running`,
          dedupeKey: `send-error:${file.name}`,
        });
        continue;
      }

      if (peerConnected) {
        setActiveTransfer((cur) =>
          cur?.id === localId
            ? {
                id: staged.id,
                direction: "outgoing",
                label: `Sending ${staged.fileName} to ${peerName}…`,
                progress: 0,
                speedBytesPerSec: 0,
                bytesTransferred: 0,
                totalBytes: staged.sizeBytes,
              }
            : cur,
        );
        showToast({
          tone: "info",
          message: `Sending ${staged.fileName} to ${peerName}`,
          dedupeKey: "file-transfer-status",
        });
      } else {
        setActiveTransfer((cur) => (cur?.id === localId ? null : cur));
        showToast({
          tone: "info",
          message: `Queued ${staged.fileName} — open Flick on ${peerName} to transfer`,
          dedupeKey: "file-transfer-status",
        });
      }
    }
  };

  const handleCancelTransfer = async (id: string) => {
    stagingAbortRef.current?.abort();
    stagingAbortRef.current = null;
    setActiveTransfer((cur) => (cur?.id === id ? null : cur));
    setSnapshot((prev) =>
      prev && prev.activeTransfer?.id === id ? { ...prev, activeTransfer: null } : prev,
    );
    await cancelActiveTransfer(id);
    showToast({
      tone: "info",
      message: "Cancelled active transfer",
      dedupeKey: "file-transfer-status",
    });
  };

  const handleCopy = async (item: TransferHistoryItem) => {
    const res = await copyHistoryItem(item);
    if (!res.ok) {
      showToast({ tone: "error", message: res.error ?? "Could not copy item" });
      return;
    }
    setCopiedId(item.id);
    window.setTimeout(() => setCopiedId((cur) => (cur === item.id ? null : cur)), 1400);
  };

  const handleOpenFile = async (item: TransferHistoryItem) => {
    const res = await openHistoryFile(item.id);
    if (!res.ok) {
      showToast({ tone: "error", message: res.error ?? "File no longer exists on disk" });
    }
  };

  const handleRebeam = async (item: TransferHistoryItem) => {
    const res = await rebeamHistoryItem(item.id);
    if (!res.ok) {
      showToast({ tone: "error", message: res.error ?? "Could not re-beam item" });
      return;
    }
    setRebeamedId(item.id);
    window.setTimeout(() => setRebeamedId((cur) => (cur === item.id ? null : cur)), 1400);
  };

  const handleClearHistory = async () => {
    const res = await clearTransferHistory();
    if (!res.ok) {
      showToast({ tone: "error", message: res.error ?? "Could not clear history" });
      return;
    }
    lastTopHistoryIdRef.current = null;
    setSnapshot((prev) => (prev ? { ...prev, history: [] } : prev));
  };

  const rawActiveTransfer = snapshot?.activeTransfer ?? activeTransfer;
  const isPeerOnline = snapshot?.connection.status === "connected";
  const effectiveActiveTransfer =
    rawActiveTransfer &&
    !isPeerOnline &&
    rawActiveTransfer.direction === "outgoing" &&
    rawActiveTransfer.bytesTransferred === 0
      ? null
      : rawActiveTransfer;

  if (isPillWindow) {
    return (
      <div className="flex h-screen w-screen items-center justify-center bg-transparent">
        <FloatingPill
          activeTransfer={effectiveActiveTransfer}
          latestEvent={latestPillEvent}
          paused={snapshot?.paused ?? false}
          onDismiss={dismissPill}
          onTogglePause={() => void handleTogglePause()}
          onCancelTransfer={(id) => void handleCancelTransfer(id)}
          onCopyItem={(item) => void handleCopy(item)}
          onOpenFile={(item) => void handleOpenFile(item)}
          onHoverChange={handlePillHoverChange}
        />
      </div>
    );
  }

  return (
    <div className="relative min-h-screen">
      {route === "landing" ? (
        <LandingPage
          variant="local"
          onOpenDashboard={() => navigate("dashboard")}
          onOpenPairing={handleOpenPairing}
        />
      ) : (
        <DashboardPage
          snapshot={snapshot}
          draftText={draftText}
          onDraftTextChange={setDraftText}
          onSendText={() => void handleSendText()}
          onBeamFiles={(files) => void handleBeamFiles(files)}
          onTogglePause={() => void handleTogglePause()}
          onToggleAutoStart={() => void handleToggleAutoStart()}
          onOpenPairing={handleOpenPairing}
          onUnpair={() => void handleUnpair()}
          onCopyItem={(item) => void handleCopy(item)}
          onOpenFile={(item) => void handleOpenFile(item)}
          onRebeamItem={(item) => void handleRebeam(item)}
          onClearHistory={() => void handleClearHistory()}
          copiedId={copiedId}
          rebeamedId={rebeamedId}
          activeTransfer={effectiveActiveTransfer}
          latestPillEvent={latestPillEvent}
          onDismissPill={dismissPill}
          onCancelTransfer={(id) => void handleCancelTransfer(id)}
          onPillHoverChange={handlePillHoverChange}
          onBackToLanding={() => navigate("landing")}
        />
      )}

      <ToastViewport toasts={toasts} onDismiss={dismissToast} />

      <AnimatePresence>
        {showPairing && (
          <PairingModal onClose={handleClosePairing} onQrReady={handlePairingQrReady} />
        )}
      </AnimatePresence>
    </div>
  );
}
