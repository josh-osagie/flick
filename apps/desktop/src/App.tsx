import { useCallback, useEffect, useRef, useState } from "react";
import { AnimatePresence } from "framer-motion";
import { MAX_HISTORY_ITEMS, type TransferHistoryItem } from "@flick/protocol";
import {
  copyHistoryItem,
  getDesktopSnapshot,
  sendClipboardText,
  sendFileToPeer,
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
  const [activeTransfer, setActiveTransfer] = useState<ActiveTransfer | null>(null);
  const [latestPillEvent, setLatestPillEvent] = useState<TransferHistoryItem | null>(null);
  const pillTimerRef = useRef<number | null>(null);
  const lastTopHistoryIdRef = useRef<string | null>(null);

  const flashPill = useCallback((item: TransferHistoryItem) => {
    setLatestPillEvent(item);
    if (pillTimerRef.current !== null) {
      window.clearTimeout(pillTimerRef.current);
    }
    pillTimerRef.current = window.setTimeout(() => {
      setLatestPillEvent(null);
    }, 3200);
  }, []);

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
    for (const file of files) {
      const localId = crypto.randomUUID();
      setActiveTransfer({
        id: localId,
        direction: "outgoing",
        label: `beaming ${file.name}…`,
        progress: 0,
        speedBytesPerSec: 0,
        bytesTransferred: 0,
        totalBytes: file.size,
      });
      await sendFileToPeer(file);
      setActiveTransfer((cur) => (cur?.id === localId ? null : cur));
    }
  };

  const handleCopy = async (item: TransferHistoryItem) => {
    await copyHistoryItem(item);
    setCopiedId(item.id);
    window.setTimeout(() => setCopiedId((cur) => (cur === item.id ? null : cur)), 1400);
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
          onDismiss={() => setLatestPillEvent(null)}
        />
      </div>
    );
  }

  return (
    <div className="relative min-h-screen">
      {route === "landing" ? (
        <LandingPage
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
          onOpenPairing={() => setShowPairing(true)}
          onUnpair={() => void handleUnpair()}
          onCopyItem={(item) => void handleCopy(item)}
          copiedId={copiedId}
          activeTransfer={effectiveActiveTransfer}
          latestPillEvent={latestPillEvent}
          onDismissPill={() => setLatestPillEvent(null)}
          onBackToLanding={() => navigate("landing")}
        />
      )}

      <AnimatePresence>
        {showPairing && <PairingModal onClose={() => setShowPairing(false)} />}
      </AnimatePresence>
    </div>
  );
}
