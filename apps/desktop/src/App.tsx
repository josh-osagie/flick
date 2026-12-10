import { useCallback, useEffect, useRef, useState } from "react";
import { AnimatePresence } from "framer-motion";
import type { TransferHistoryItem } from "@flick/protocol";
import {
  copyHistoryItem,
  getDesktopSnapshot,
  sendClipboardText,
  sendFileToPeer,
  setSyncPaused,
  subscribeDesktopSnapshots,
  type ActiveTransfer,
  type DesktopSnapshot,
} from "./lib/bridge";
import { FloatingPill } from "./components/FloatingPill";
import { HeroSection } from "./components/HeroSection";
import { LiveSessionSection } from "./components/LiveSessionSection";
import { PairingModal } from "./components/PairingModal";
import { ScrollStoryBand } from "./components/ScrollStoryBand";

export function App() {
  const isPillWindow =
    typeof window !== "undefined" &&
    new URLSearchParams(window.location.search).get("window") === "pill";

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
      if (nextTop && lastTopHistoryIdRef.current !== null && nextTop.id !== lastTopHistoryIdRef.current) {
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

  const handleSendText = async () => {
    const trimmed = draftText.trim();
    if (!trimmed || !snapshot) return;
    setDraftText("");
    const item = await sendClipboardText(trimmed);
    lastTopHistoryIdRef.current = item.id;
    setSnapshot((prev) => {
      if (!prev) return prev;
      if (prev.history.some((h) => h.id === item.id)) return prev;
      return { ...prev, history: [item, ...prev.history] };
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

  const scrollToSession = () => {
    document.getElementById("session")?.scrollIntoView({ behavior: "smooth" });
  };

  const effectiveActiveTransfer = snapshot?.activeTransfer ?? activeTransfer;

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
    <div className="relative min-h-screen bg-[#141416]">
      <HeroSection
        snapshot={snapshot}
        onOpenSession={scrollToSession}
        onOpenPairing={() => setShowPairing(true)}
      />

      <ScrollStoryBand />

      <LiveSessionSection
        snapshot={snapshot}
        draftText={draftText}
        onDraftTextChange={setDraftText}
        onSendText={() => void handleSendText()}
        onBeamFiles={(files) => void handleBeamFiles(files)}
        onTogglePause={() => void handleTogglePause()}
        onOpenPairing={() => setShowPairing(true)}
        onCopyItem={(item) => void handleCopy(item)}
        copiedId={copiedId}
      />

      {/* Wispr-style ambient Floating Pill */}
      <div className="fixed inset-x-0 bottom-5 z-40">
        <FloatingPill
          activeTransfer={effectiveActiveTransfer}
          latestEvent={latestPillEvent}
          paused={snapshot?.paused ?? false}
          onDismiss={() => setLatestPillEvent(null)}
          onCopyLatest={
            latestPillEvent ? () => void handleCopy(latestPillEvent) : undefined
          }
        />
      </div>

      <AnimatePresence>
        {showPairing && <PairingModal onClose={() => setShowPairing(false)} />}
      </AnimatePresence>
    </div>
  );
}
