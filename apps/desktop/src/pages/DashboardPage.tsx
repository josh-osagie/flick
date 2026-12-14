import { useMemo, useRef, useState } from "react";
import { motion } from "framer-motion";
import {
  ArrowDownLeft,
  ArrowLeft,
  ArrowUpRight,
  Check,
  ClipboardCopy,
  FileText,
  Image as ImageIcon,
  Pause,
  Play,
  QrCode,
  RotateCw,
  Search,
  Send,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import type { TransferHistoryItem } from "@flick/protocol";
import { formatBytes, formatDurationMs, formatSpeed, springs } from "@flick/ui-kit";
import type { ActiveTransfer, DesktopSnapshot } from "../lib/bridge";
import { ConnectedDevicesCard } from "../components/ConnectedDevicesCard";
import { FlickLogo } from "../components/FlickLogo";
import { FloatingPill } from "../components/FloatingPill";

type FeedFilter = "all" | "text" | "image" | "file";

interface DashboardPageProps {
  snapshot: DesktopSnapshot | null;
  draftText: string;
  onDraftTextChange: (value: string) => void;
  onSendText: () => void;
  onBeamFiles: (files: File[]) => void;
  onTogglePause: () => void;
  onToggleAutoStart: () => void;
  onOpenPairing: () => void;
  onUnpair: () => void;
  onCopyItem: (item: TransferHistoryItem) => void;
  onOpenFile: (item: TransferHistoryItem) => void;
  onRebeamItem: (item: TransferHistoryItem) => void;
  onClearHistory: () => void;
  copiedId: string | null;
  rebeamedId: string | null;
  activeTransfer: ActiveTransfer | null;
  latestPillEvent: TransferHistoryItem | null;
  onDismissPill: () => void;
  onCancelTransfer: (id: string) => void;
  onPillHoverChange: (hovered: boolean) => void;
  onBackToLanding: () => void;
}

const FILTER_TABS: { id: FeedFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "text", label: "Text" },
  { id: "image", label: "Images" },
  { id: "file", label: "Files" },
];

export function DashboardPage({
  snapshot,
  draftText,
  onDraftTextChange,
  onSendText,
  onBeamFiles,
  onTogglePause,
  onToggleAutoStart,
  onOpenPairing,
  onUnpair,
  onCopyItem,
  onOpenFile,
  onRebeamItem,
  onClearHistory,
  copiedId,
  rebeamedId,
  activeTransfer,
  latestPillEvent,
  onDismissPill,
  onCancelTransfer,
  onPillHoverChange,
  onBackToLanding,
}: DashboardPageProps) {
  const [dragging, setDragging] = useState(false);
  const [filter, setFilter] = useState<FeedFilter>("all");
  const [searchQuery, setSearchQuery] = useState("");
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const history = snapshot?.history ?? [];
  const isPaused = snapshot?.paused ?? false;
  const isConnected = snapshot?.connection.status === "connected";
  const isPaired = Boolean(snapshot?.connection.peer);
  const rebeamTooltip = isConnected
    ? "Re-Beam to paired device"
    : isPaired
      ? "Phone offline — open Flick on your phone to re-beam"
      : "Pair a phone to re-beam";

  const counts = useMemo(
    () => ({
      all: history.length,
      text: history.filter((item) => item.kind === "text").length,
      image: history.filter((item) => item.kind === "image").length,
      file: history.filter((item) => item.kind === "file").length,
    }),
    [history],
  );

  const filteredHistory = useMemo(() => {
    const byKind = filter === "all" ? history : history.filter((item) => item.kind === filter);
    const q = searchQuery.trim().toLowerCase();
    if (!q) return byKind;
    return byKind.filter((item) => {
      const haystack = [item.fileName, item.previewText, item.peerName, item.kind]
        .filter(Boolean)
        .join(" ")
        .toLowerCase();
      return haystack.includes(q);
    });
  }, [history, filter, searchQuery]);

  const handleDrop = (e: React.DragEvent) => {
    e.preventDefault();
    setDragging(false);
    const files = Array.from(e.dataTransfer.files);
    if (files.length > 0) {
      onBeamFiles(files);
    }
  };

  return (
    <div className="min-h-screen bg-[#FAF9F5] text-[#141416]">
      {/* Minimal Sticky Top Bar */}
      <header className="sticky top-0 z-30 border-b border-stone-200/80 bg-[#FAF9F5]/90 backdrop-blur-md">
        <div className="mx-auto flex h-14 w-full max-w-5xl items-center justify-between px-5 sm:px-6">
          <div className="flex items-center gap-3">
            <button
              type="button"
              onClick={onBackToLanding}
              className="inline-flex cursor-pointer items-center gap-2 rounded-lg py-1 pr-2 text-sm font-bold tracking-tight text-[#141416] transition hover:text-[#7C3AED]"
              title="Back to landing page"
            >
              <span className="flex h-7 w-7 items-center justify-center rounded-lg bg-[#7C3AED] text-white">
                <FlickLogo className="h-3.5 w-3.5" />
              </span>
              <span>Flick</span>
            </button>
            <span className="text-stone-300" aria-hidden="true">
              /
            </span>
            <span className="text-xs font-medium text-stone-500">Dashboard</span>
          </div>

          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onBackToLanding}
              className="hidden cursor-pointer items-center gap-1 rounded-full px-3 py-1.5 text-xs font-medium text-stone-500 transition hover:bg-stone-200/60 hover:text-[#141416] sm:inline-flex"
            >
              <ArrowLeft className="h-3.5 w-3.5" />
              <span>Home</span>
            </button>

            {(isConnected || isPaused) && (
              <button
                type="button"
                onClick={onTogglePause}
                className={`inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-3.5 py-1.5 text-xs font-semibold transition ${
                  isPaused
                    ? "border-amber-300 bg-amber-50 text-amber-900 hover:bg-amber-100"
                    : "border-stone-200 bg-white text-stone-700 hover:border-stone-300 hover:text-[#141416]"
                }`}
              >
                {isPaused ? <Play className="h-3 w-3" /> : <Pause className="h-3 w-3" />}
                <span>{isPaused ? "Resume" : "Pause"}</span>
              </button>
            )}

            <button
              type="button"
              onClick={onOpenPairing}
              className="inline-flex cursor-pointer items-center gap-1.5 rounded-full bg-[#141416] px-3.5 py-1.5 text-xs font-semibold text-white transition hover:bg-[#7C3AED]"
            >
              <QrCode className="h-3.5 w-3.5" />
              <span>Pair QR</span>
            </button>
          </div>
        </div>
      </header>

      {/* Main Two-Column Minimal Workspace */}
      <main className="mx-auto grid w-full max-w-5xl grid-cols-1 gap-8 px-5 pt-8 pb-28 sm:px-6 lg:grid-cols-[280px_1fr]">
        {/* Left: Connected Devices */}
        <ConnectedDevicesCard
          snapshot={snapshot}
          onOpenPairing={onOpenPairing}
          onUnpair={onUnpair}
          onToggleAutoStart={onToggleAutoStart}
        />

        {/* Right: Quick Beam + Activity */}
        <section className="flex min-w-0 flex-col gap-6">
          {/* Quick Send Composer */}
          <div className="flex flex-col gap-3">
            <h1 className="text-xs font-semibold tracking-wider text-stone-500 uppercase">
              Quick Beam
            </h1>

            <div className="flex items-center gap-2 rounded-2xl border border-stone-200/90 bg-white p-2 shadow-[0_1px_3px_rgba(20,20,22,0.03)] focus-within:border-[#7C3AED] focus-within:ring-2 focus-within:ring-[#7C3AED]/15">
              <input
                type="text"
                value={draftText}
                onChange={(e) => onDraftTextChange(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && isConnected && draftText.trim()) onSendText();
                }}
                placeholder={
                  isConnected
                    ? "Send a link, OTP, or text snippet to your phone…"
                    : isPaired
                      ? "Phone offline — open Flick on your phone to send text…"
                      : "Pair a phone to send links, OTPs, or text snippets…"
                }
                className="flex-1 bg-transparent px-3 py-1.5 text-sm text-[#141416] placeholder:text-stone-400 focus:outline-none"
              />
              <button
                type="button"
                onClick={onSendText}
                disabled={!isConnected || !draftText.trim()}
                title={
                  isConnected
                    ? "Send to phone"
                    : isPaired
                      ? "Phone offline — open Flick on your phone to send text"
                      : "Pair a phone to send text"
                }
                className="inline-flex cursor-pointer items-center gap-1.5 rounded-xl bg-[#7C3AED] px-4 py-2 text-xs font-semibold text-white transition hover:bg-[#6D28D9] disabled:cursor-not-allowed disabled:opacity-40"
              >
                <Send className="h-3.5 w-3.5" />
                <span>Send</span>
              </button>
            </div>

            {/* Minimal Drag-and-Drop Strip */}
            <motion.div
              role="button"
              tabIndex={0}
              onClick={() => fileInputRef.current?.click()}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === " ") {
                  e.preventDefault();
                  fileInputRef.current?.click();
                }
              }}
              onDragEnter={(e) => {
                e.preventDefault();
                setDragging(true);
              }}
              onDragOver={(e) => {
                e.preventDefault();
                e.dataTransfer.dropEffect = "copy";
                setDragging(true);
              }}
              onDragLeave={(e) => {
                if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                  setDragging(false);
                }
              }}
              onDrop={handleDrop}
              animate={{ scale: dragging ? 1.01 : 1 }}
              transition={{ type: "spring", ...springs.snappy }}
              className={`flex cursor-pointer flex-wrap items-center justify-between gap-3 rounded-2xl border border-dashed px-4 py-3.5 transition-colors ${
                dragging
                  ? "border-[#7C3AED] bg-violet-50/80"
                  : "border-stone-300 bg-white/70 hover:border-stone-400 hover:bg-white"
              }`}
            >
              <div className="flex items-center gap-3">
                <span
                  className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-xl transition-colors ${
                    dragging
                      ? "bg-[#7C3AED] text-white"
                      : "bg-stone-100 text-stone-600"
                  }`}
                >
                  <Upload className="h-4 w-4" />
                </span>
                <div>
                  <p className="text-xs font-semibold text-[#141416]">
                    {dragging
                      ? "Release to send over LAN"
                      : isConnected
                        ? "Drop files here or click to send"
                        : "Phone offline — files will queue until Flick opens"}
                  </p>
                  <p className="text-[11px] text-stone-500">
                    Lossless local transfer · up to 500 MB
                  </p>
                </div>
              </div>

              <span className="inline-flex items-center rounded-full border border-stone-200 bg-white px-3.5 py-1.5 text-xs font-semibold text-stone-700 transition hover:border-stone-300 hover:text-[#141416]">
                Choose files
              </span>
              <input
                ref={fileInputRef}
                type="file"
                multiple
                className="hidden"
                onClick={(e) => e.stopPropagation()}
                onChange={(e) => {
                  const files = Array.from(e.target.files ?? []);
                  if (files.length > 0) {
                    onBeamFiles(files);
                    e.target.value = "";
                  }
                }}
              />
            </motion.div>
          </div>

          {/* Activity Feed */}
          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex items-center gap-2.5">
                <h2 className="text-xs font-semibold tracking-wider text-stone-500 uppercase">
                  Activity
                </h2>
                {history.length > 0 && (
                  <button
                    type="button"
                    onClick={onClearHistory}
                    className="inline-flex cursor-pointer items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-stone-400 transition hover:bg-stone-200/60 hover:text-stone-700"
                    title="Clear transfer history"
                  >
                    <Trash2 className="h-3 w-3" />
                    <span>Clear</span>
                  </button>
                )}
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <div className="relative flex items-center">
                  <Search className="pointer-events-none absolute left-2.5 h-3.5 w-3.5 text-stone-400" />
                  <input
                    type="text"
                    value={searchQuery}
                    onChange={(e) => setSearchQuery(e.target.value)}
                    placeholder="Search history…"
                    aria-label="Search transfer history"
                    className="w-40 rounded-full border border-stone-200/90 bg-white py-1 pr-7 pl-7 text-xs text-[#141416] placeholder:text-stone-400 focus:border-[#7C3AED] focus:ring-2 focus:ring-[#7C3AED]/15 focus:outline-none sm:w-48"
                  />
                  {searchQuery && (
                    <button
                      type="button"
                      onClick={() => setSearchQuery("")}
                      aria-label="Clear search"
                      className="absolute right-2 cursor-pointer text-stone-400 hover:text-stone-700"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  )}
                </div>

                <div
                  className="flex items-center gap-1"
                  role="tablist"
                  aria-label="Filter transfers"
                >
                  {FILTER_TABS.map((tab) => {
                    const active = filter === tab.id;
                    return (
                      <button
                        key={tab.id}
                        type="button"
                        role="tab"
                        aria-selected={active}
                        onClick={() => setFilter(tab.id)}
                        className={`inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3 py-1 text-xs font-medium transition ${
                          active
                            ? "bg-[#141416] text-white"
                            : "text-stone-500 hover:bg-stone-200/60 hover:text-[#141416]"
                        }`}
                      >
                        <span>{tab.label}</span>
                        <span
                          className={`font-mono text-[10px] ${
                            active ? "text-stone-300" : "text-stone-400"
                          }`}
                        >
                          {counts[tab.id]}
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>
            </div>

            {filteredHistory.length === 0 ? (
              <div className="rounded-2xl border border-dashed border-stone-200 bg-white/60 px-6 py-12 text-center">
                <p className="text-sm font-medium text-stone-700">
                  {searchQuery.trim()
                    ? `No matches for "${searchQuery.trim()}"`
                    : `No ${filter === "all" ? "activity" : `${filter}s`} yet`}
                </p>
                <p className="mt-1 text-xs text-stone-500">
                  {searchQuery.trim()
                    ? "Try a different keyword or clear the search filter."
                    : "Copy text on your phone or send a file above to see it here."}
                </p>
              </div>
            ) : (
              <div className="divide-y divide-stone-100 overflow-hidden rounded-2xl border border-stone-200/90 bg-white shadow-[0_1px_3px_rgba(20,20,22,0.03)]">
                {filteredHistory.map((item) => {
                  const isIncoming = item.direction === "incoming";
                  const isCopied = copiedId === item.id;
                  const isRebeamed = rebeamedId === item.id;
                  const canRebeam =
                    item.kind === "text"
                      ? Boolean(item.previewText)
                      : Boolean(item.savedPath);
                  return (
                    <motion.div
                      key={item.id}
                      layout
                      initial={{ opacity: 0, y: 4 }}
                      animate={{ opacity: 1, y: 0 }}
                      className="flex items-center justify-between gap-4 px-4 py-3.5 transition hover:bg-stone-50/70"
                    >
                      <div className="flex min-w-0 items-center gap-3">
                        <div
                          className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-xl ${
                            isIncoming
                              ? "bg-emerald-50 text-emerald-700"
                              : "bg-violet-50 text-[#7C3AED]"
                          }`}
                        >
                          {item.kind === "image" ? (
                            <ImageIcon className="h-4 w-4" />
                          ) : item.kind === "file" ? (
                            <FileText className="h-4 w-4" />
                          ) : (
                            <ClipboardCopy className="h-4 w-4" />
                          )}
                        </div>

                        <div className="min-w-0">
                          <p className="truncate text-sm font-medium text-[#141416]">
                            {item.fileName ?? item.previewText}
                          </p>
                          <div className="mt-0.5 flex flex-wrap items-center gap-2 text-[11px] text-stone-500">
                            <span className="inline-flex items-center gap-1">
                              {isIncoming ? (
                                <ArrowDownLeft className="h-3 w-3 text-emerald-600" />
                              ) : (
                                <ArrowUpRight className="h-3 w-3 text-[#7C3AED]" />
                              )}
                              {isIncoming ? item.peerName : `To ${item.peerName}`}
                            </span>
                            <span className="text-stone-300">·</span>
                            <span className="font-mono">{formatBytes(item.sizeBytes)}</span>
                            <span className="text-stone-300">·</span>
                            <span className="font-mono text-emerald-700">
                              {formatDurationMs(item.elapsedMs)}
                            </span>
                            {item.speedBytesPerSec && (
                              <>
                                <span className="text-stone-300">·</span>
                                <span className="font-mono text-[#7C3AED]">
                                  {formatSpeed(item.speedBytesPerSec)}
                                </span>
                              </>
                            )}
                          </div>
                        </div>
                      </div>

                      <div className="flex shrink-0 items-center gap-1.5">
                        {canRebeam && (
                          <button
                            type="button"
                            onClick={() => onRebeamItem(item)}
                            disabled={!isConnected}
                            title={rebeamTooltip}
                            aria-label={rebeamTooltip}
                            className={`inline-flex cursor-pointer items-center gap-1 rounded-full px-2.5 py-1 text-xs font-semibold transition disabled:cursor-not-allowed disabled:border-stone-200 disabled:bg-stone-50 disabled:text-stone-400 disabled:hover:border-stone-200 disabled:hover:text-stone-400 ${
                              isRebeamed
                                ? "bg-violet-100 text-[#6D28D9]"
                                : "border border-stone-200 bg-white text-stone-700 hover:border-[#7C3AED]/40 hover:text-[#7C3AED]"
                            }`}
                          >
                            {isRebeamed ? (
                              <>
                                <Check className="h-3 w-3" />
                                <span>Sent</span>
                              </>
                            ) : (
                              <>
                                <RotateCw className="h-3 w-3" />
                                <span>Re-Beam</span>
                              </>
                            )}
                          </button>
                        )}

                        <button
                          type="button"
                          onClick={() => onCopyItem(item)}
                          className={`shrink-0 cursor-pointer rounded-full px-3 py-1 text-xs font-semibold transition ${
                            isCopied
                              ? "bg-emerald-100 text-emerald-800"
                              : "border border-stone-200 bg-white text-stone-700 hover:border-stone-300 hover:text-[#141416]"
                          }`}
                        >
                          {isCopied ? (
                            <span className="inline-flex items-center gap-1">
                              <Check className="h-3 w-3" />
                              Copied
                            </span>
                          ) : (
                            "Copy"
                          )}
                        </button>
                      </div>
                    </motion.div>
                  );
                })}
              </div>
            )}
          </div>
        </section>
      </main>

      {/* Ambient Floating Pill — scoped to Dashboard */}
      <div className="fixed inset-x-0 bottom-5 z-40">
        <FloatingPill
          activeTransfer={activeTransfer}
          latestEvent={latestPillEvent}
          paused={isPaused}
          onDismiss={onDismissPill}
          onTogglePause={onTogglePause}
          onCancelTransfer={onCancelTransfer}
          onCopyItem={onCopyItem}
          onOpenFile={onOpenFile}
          onHoverChange={onPillHoverChange}
        />
      </div>
    </div>
  );
}
