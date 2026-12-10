import { useMemo, useState } from "react";
import { motion } from "framer-motion";
import {
  ArrowDownLeft,
  ArrowUpRight,
  Check,
  ClipboardCopy,
  FileText,
  FolderOpen,
  Image as ImageIcon,
  Pause,
  Play,
  QrCode,
  Send,
  Smartphone,
  Upload,
} from "lucide-react";
import type { TransferHistoryItem } from "@flick/protocol";
import { formatBytes, formatDurationMs, formatSpeed, springs } from "@flick/ui-kit";
import type { DesktopSnapshot } from "../lib/bridge";
import { PaperPlaneDoodle, SparkleDoodle } from "./Doodles";

type FeedFilter = "all" | "text" | "image" | "file";

interface LiveSessionSectionProps {
  snapshot: DesktopSnapshot | null;
  draftText: string;
  onDraftTextChange: (value: string) => void;
  onSendText: () => void;
  onBeamFiles: (files: File[]) => void;
  onTogglePause: () => void;
  onOpenPairing: () => void;
  onCopyItem: (item: TransferHistoryItem) => void;
  copiedId: string | null;
}

const FILTER_TABS: { id: FeedFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "text", label: "Text" },
  { id: "image", label: "Images" },
  { id: "file", label: "Files" },
];

export function LiveSessionSection({
  snapshot,
  draftText,
  onDraftTextChange,
  onSendText,
  onBeamFiles,
  onTogglePause,
  onOpenPairing,
  onCopyItem,
  copiedId,
}: LiveSessionSectionProps) {
  const [dragging, setDragging] = useState(false);
  const [filter, setFilter] = useState<FeedFilter>("all");

  const history = snapshot?.history ?? [];

  const counts = useMemo(
    () => ({
      all: history.length,
      text: history.filter((item) => item.kind === "text").length,
      image: history.filter((item) => item.kind === "image").length,
      file: history.filter((item) => item.kind === "file").length,
    }),
    [history],
  );

  const filteredHistory = useMemo(
    () => (filter === "all" ? history : history.filter((item) => item.kind === filter)),
    [history, filter],
  );

  const handleDrop = (e: React.DragEvent) => {
    e.preventDefault();
    setDragging(false);
    const files = Array.from(e.dataTransfer.files);
    if (files.length > 0) {
      onBeamFiles(files);
    }
  };

  const peerName = snapshot?.connection.peer?.deviceName ?? "No phone paired";
  const isPaused = snapshot?.paused ?? false;

  return (
    <section
      id="session"
      className="paper-grid relative scroll-mt-4 border-t border-stone-200/80 px-5 pt-14 pb-28 sm:px-8 sm:pt-20"
    >
      <div className="mx-auto flex w-full max-w-4xl flex-col gap-6">
        {/* Section Heading */}
        <div className="flex flex-col gap-1">
          <span className="font-hand text-2xl font-bold text-[#7C3AED]">live session</span>
          <h2 className="text-2xl font-extrabold tracking-tight text-[#141416] sm:text-3xl">
            Beam snippets &amp; files in real time
          </h2>
        </div>

        {/* Live Peer Header Bar */}
        <div className="flex flex-wrap items-center justify-between gap-4 rounded-2xl border border-stone-200 bg-white px-5 py-4 shadow-[0_2px_12px_rgba(20,20,22,0.04)]">
          <div className="flex items-center gap-3.5">
            <div className="flex h-11 w-11 items-center justify-center rounded-2xl bg-violet-100 text-[#7C3AED]">
              <Smartphone className="h-5 w-5" />
            </div>
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-base font-bold text-[#141416]">{peerName}</span>
                {isPaused ? (
                  <span className="inline-flex items-center gap-1.5 rounded-full bg-amber-100 px-2.5 py-0.5 font-mono text-[11px] font-bold text-amber-800">
                    <span className="h-1.5 w-1.5 rounded-full bg-amber-500" />
                    paused
                  </span>
                ) : snapshot?.connection.latencyMs !== undefined ? (
                  <span className="inline-flex items-center gap-1.5 rounded-full bg-emerald-100 px-2.5 py-0.5 font-mono text-[11px] font-bold text-emerald-800">
                    <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
                    {snapshot.connection.latencyMs}ms LAN
                  </span>
                ) : (
                  <span className="inline-flex items-center gap-1.5 rounded-full bg-stone-100 px-2.5 py-0.5 font-mono text-[11px] font-semibold text-stone-600">
                    waiting
                  </span>
                )}
              </div>
              <p className="mt-0.5 font-mono text-xs text-stone-500">
                {snapshot?.connection.lanAddress ?? "Local Wi-Fi listener active"}
              </p>
            </div>
          </div>

          <div className="flex items-center gap-2.5">
            <button
              type="button"
              onClick={onTogglePause}
              className={`inline-flex cursor-pointer items-center gap-1.5 rounded-full border px-4 py-2 text-xs font-bold transition ${
                isPaused
                  ? "border-amber-300 bg-amber-50 text-amber-900 hover:bg-amber-100"
                  : "border-stone-200 bg-stone-50 text-[#141416] hover:border-stone-300 hover:bg-stone-100"
              }`}
            >
              {isPaused ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}
              {isPaused ? "Resume Sync" : "Pause Sync"}
            </button>

            <button
              type="button"
              onClick={onOpenPairing}
              className="inline-flex cursor-pointer items-center gap-1.5 rounded-full border border-violet-200 bg-violet-50 px-4 py-2 text-xs font-bold text-[#7C3AED] transition hover:border-violet-300 hover:bg-violet-100"
            >
              <QrCode className="h-3.5 w-3.5" />
              Pair QR
            </button>
          </div>
        </div>

        {/* Instant Text / Snippet Beam Bar */}
        <div className="flex items-center gap-2.5 rounded-2xl border border-stone-200 bg-white p-2.5 shadow-[0_2px_12px_rgba(20,20,22,0.04)] focus-within:border-[#7C3AED] focus-within:ring-2 focus-within:ring-[#7C3AED]/15">
          <input
            type="text"
            value={draftText}
            onChange={(e) => onDraftTextChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") onSendText();
            }}
            placeholder="Paste a link, OTP, or quick note to flick straight to your phone’s clipboard…"
            className="flex-1 bg-transparent px-3 py-2 text-sm text-[#141416] placeholder:text-stone-400 focus:outline-none"
          />
          <button
            type="button"
            onClick={onSendText}
            disabled={!draftText.trim()}
            className="inline-flex cursor-pointer items-center gap-1.5 rounded-xl bg-[#7C3AED] px-4 py-2.5 text-xs font-bold text-white shadow-sm transition hover:bg-[#6D28D9] disabled:cursor-not-allowed disabled:opacity-40"
          >
            <Send className="h-3.5 w-3.5" />
            Flick
          </button>
        </div>

        {/* Tactile Drag-and-Drop File Drop Zone */}
        <motion.div
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={handleDrop}
          animate={{ scale: dragging ? 1.012 : 1 }}
          transition={{ type: "spring", ...springs.snappy }}
          className={`relative flex flex-col items-center justify-center rounded-3xl border-2 border-dashed px-6 py-9 text-center transition-colors ${
            dragging
              ? "border-[#7C3AED] bg-violet-50/90"
              : "border-stone-300 bg-white/90 hover:border-[#7C3AED]/60 hover:bg-white"
          }`}
        >
          <div
            className={`mb-3 flex h-12 w-12 items-center justify-center rounded-2xl border transition-colors ${
              dragging
                ? "border-[#7C3AED] bg-[#7C3AED] text-white"
                : "border-stone-200 bg-[#FAF9F5] text-[#141416]"
            }`}
          >
            {dragging ? (
              <PaperPlaneDoodle className="h-6 w-6" />
            ) : (
              <Upload className="h-5 w-5" />
            )}
          </div>
          <p className="font-hand text-3xl font-bold text-[#141416]">
            {dragging
              ? "let go to beam at full Wi-Fi speed!"
              : "drop any file here to toss it to your phone"}
          </p>
          <p className="mt-1 text-xs text-stone-500">
            Up to 500 MB streamed directly over mTLS LAN · $0 cloud · zero compression
          </p>
          <label className="mt-4 inline-flex cursor-pointer items-center gap-2 rounded-full bg-[#141416] px-5 py-2 text-xs font-bold text-white transition hover:bg-[#7C3AED]">
            Pick files
            <input
              type="file"
              multiple
              className="hidden"
              onChange={(e) => {
                const files = Array.from(e.target.files ?? []);
                if (files.length > 0) {
                  onBeamFiles(files);
                  e.target.value = "";
                }
              }}
            />
          </label>
        </motion.div>

        {/* Filterable Live Feed */}
        <div className="mt-2 flex flex-col gap-3.5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-1.5" role="tablist" aria-label="Filter transfers">
              {FILTER_TABS.map((tab) => {
                const active = filter === tab.id;
                const count = counts[tab.id];
                return (
                  <button
                    key={tab.id}
                    type="button"
                    role="tab"
                    aria-selected={active}
                    onClick={() => setFilter(tab.id)}
                    className={`inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-bold transition ${
                      active
                        ? "bg-[#141416] text-white"
                        : "bg-white text-stone-600 ring-1 ring-stone-200 hover:bg-stone-100 hover:text-[#141416]"
                    }`}
                  >
                    <span>{tab.label}</span>
                    <span
                      className={`font-mono text-[10px] ${
                        active ? "text-violet-300" : "text-stone-400"
                      }`}
                    >
                      {count}
                    </span>
                  </button>
                );
              })}
            </div>

            <span className="inline-flex items-center gap-1.5 text-xs text-stone-500">
              <FolderOpen className="h-3.5 w-3.5 text-stone-400" />
              Auto-saves to <code className="font-mono text-stone-700">Downloads/Flick</code>
            </span>
          </div>

          {filteredHistory.length === 0 ? (
            <div className="flex flex-col items-center justify-center rounded-2xl border border-dashed border-stone-200 bg-white/70 px-6 py-12 text-center">
              <SparkleDoodle className="mb-2 h-6 w-6 text-[#7C3AED]" />
              <p className="text-sm font-bold text-[#141416]">
                No {filter === "all" ? "transfers" : `${filter}s`} in this session yet
              </p>
              <p className="mt-1 text-xs text-stone-500">
                Copy something on your phone or drop a file above to see it land here in milliseconds.
              </p>
            </div>
          ) : (
            <div className="flex flex-col gap-2.5">
              {filteredHistory.map((item) => {
                const isIncoming = item.direction === "incoming";
                const isCopied = copiedId === item.id;
                return (
                  <motion.div
                    key={item.id}
                    layout
                    initial={{ opacity: 0, y: 6 }}
                    animate={{ opacity: 1, y: 0 }}
                    className="flex items-center justify-between gap-4 rounded-2xl border border-stone-200/90 bg-white px-4 py-3.5 shadow-[0_1px_4px_rgba(20,20,22,0.03)] transition hover:border-stone-300"
                  >
                    <div className="flex min-w-0 items-center gap-3.5">
                      <div
                        className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-xl ${
                          isIncoming
                            ? "bg-emerald-50 text-emerald-700 ring-1 ring-emerald-200/70"
                            : "bg-violet-50 text-[#7C3AED] ring-1 ring-violet-200/70"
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
                        <p className="truncate text-sm font-semibold text-[#141416]">
                          {item.fileName ?? item.previewText}
                        </p>
                        <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-stone-500">
                          <span className="inline-flex items-center gap-1 font-medium text-stone-600">
                            {isIncoming ? (
                              <ArrowDownLeft className="h-3 w-3 text-emerald-600" />
                            ) : (
                              <ArrowUpRight className="h-3 w-3 text-[#7C3AED]" />
                            )}
                            {isIncoming ? `from ${item.peerName}` : `to ${item.peerName}`}
                          </span>
                          <span className="rounded-md bg-stone-100 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-stone-700">
                            {formatBytes(item.sizeBytes)}
                          </span>
                          <span className="rounded-md bg-emerald-50 px-1.5 py-0.5 font-mono text-[10px] font-bold text-emerald-700">
                            {formatDurationMs(item.elapsedMs)}
                          </span>
                          {item.speedBytesPerSec && (
                            <span className="rounded-md bg-violet-50 px-1.5 py-0.5 font-mono text-[10px] font-bold text-[#7C3AED]">
                              {formatSpeed(item.speedBytesPerSec)}
                            </span>
                          )}
                        </div>
                      </div>
                    </div>

                    <button
                      type="button"
                      onClick={() => onCopyItem(item)}
                      className={`shrink-0 cursor-pointer rounded-full px-3.5 py-1.5 text-xs font-bold transition ${
                        isCopied
                          ? "bg-emerald-100 text-emerald-800"
                          : "border border-stone-200 bg-[#FAF9F5] text-stone-700 hover:border-[#7C3AED] hover:text-[#7C3AED]"
                      }`}
                    >
                      {isCopied ? (
                        <span className="inline-flex items-center gap-1">
                          <Check className="h-3.5 w-3.5" />
                          Copied
                        </span>
                      ) : (
                        "Copy"
                      )}
                    </button>
                  </motion.div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
