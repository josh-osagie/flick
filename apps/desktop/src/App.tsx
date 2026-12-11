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
import { FloatingPill } from "./components/FloatingPill";
import { PairingModal } from "./components/PairingModal";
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
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [rebeamedId, setRebeamedId] = useState<string | null>(null);
  const [historyNotice, setHistoryNotice] = useState<string | null>(null);
  const noticeTimerRef = useRef<number | null>(null);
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
      setSnapshot(next);
    });
  }, [flashPill]);

  const showHistoryNotice = useCallback((message: string) => {
    setHistoryNotice(message);
    if (noticeTimerRef.current !== null) {
      window.clearTimeout(noticeTimerRef.current);
    }
    noticeTimerRef.current = window.setTimeout(() => {
      setHistoryNotice(null);
    }, 3000);
  }, []);

  useEffect(() => {
    return () => {
      if (pillTimerRef.current !== null) {
        window.clearTimeout(pillTimerRef.current);
      }
      if (noticeTimerRef.current !== null) {
        window.clearTimeout(noticeTimerRef.current);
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
      showHistoryNotice(res.error ?? "Could not update Start with Windows setting");
    }
  };

  const handleUnpair = async () => {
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
  };

  const handleSendText = async () => {
    const trimmed = draftText.trim();
    if (!trimmed || !snapshot) return;
    setDraftText("");
    const item = await sendClipboardText(trimmed);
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
        showHistoryNotice(`Could not send ${file.name} — check file size (max 500 MB) and that flickd is running`);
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
        showHistoryNotice(`Offered ${staged.fileName} to ${peerName}`);
      } else {
        setActiveTransfer((cur) => (cur?.id === localId ? null : cur));
        showHistoryNotice(`Queued ${staged.fileName} — open Flick on ${peerName} to start transfer`);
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
    showHistoryNotice("Cancelled active transfer");
  };

  const handleCopy = async (item: TransferHistoryItem) => {
    const res = await copyHistoryItem(item);
    if (!res.ok) {
      showHistoryNotice(res.error ?? "Could not copy item");
      return;
    }
    setCopiedId(item.id);
    window.setTimeout(() => setCopiedId((cur) => (cur === item.id ? null : cur)), 1400);
  };

  const handleOpenFile = async (item: TransferHistoryItem) => {
    const res = await openHistoryFile(item.id);
    if (!res.ok) {
      showHistoryNotice(res.error ?? "File no longer exists on disk");
    }
  };

  const handleRebeam = async (item: TransferHistoryItem) => {
    const res = await rebeamHistoryItem(item.id);
    if (!res.ok) {
      showHistoryNotice(res.error ?? "Could not re-beam item");
      return;
    }
    setRebeamedId(item.id);
    window.setTimeout(() => setRebeamedId((cur) => (cur === item.id ? null : cur)), 1400);
  };

  const handleClearHistory = async () => {
    const res = await clearTransferHistory();
    if (!res.ok) {
      showHistoryNotice(res.error ?? "Could not clear history");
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
          onOpenPairing={() => setShowPairing(true)}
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
          onOpenPairing={() => setShowPairing(true)}
          onUnpair={() => void handleUnpair()}
          onCopyItem={(item) => void handleCopy(item)}
          onOpenFile={(item) => void handleOpenFile(item)}
          onRebeamItem={(item) => void handleRebeam(item)}
          onClearHistory={() => void handleClearHistory()}
          copiedId={copiedId}
          rebeamedId={rebeamedId}
          historyNotice={historyNotice}
          activeTransfer={effectiveActiveTransfer}
          latestPillEvent={latestPillEvent}
          onDismissPill={dismissPill}
          onCancelTransfer={(id) => void handleCancelTransfer(id)}
          onPillHoverChange={handlePillHoverChange}
          onBackToLanding={() => navigate("landing")}
        />
      )}

      <AnimatePresence>
        {showPairing && <PairingModal onClose={() => setShowPairing(false)} />}
      </AnimatePresence>
    </div>
  );
}
