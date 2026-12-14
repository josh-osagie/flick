import { AnimatePresence, motion } from "framer-motion";
import { Pause, Play, X } from "lucide-react";
import { formatSpeed, getTransferQuip, springs } from "@flick/ui-kit";
import type { TransferHistoryItem } from "@flick/protocol";
import type { ActiveTransfer } from "../lib/bridge";
import { MagnetDoodle, PaperPlaneDoodle, SquiggleProgress } from "./Doodles";
import { FlickLogo } from "./FlickLogo";

interface FloatingPillProps {
  activeTransfer: ActiveTransfer | null;
  latestEvent: TransferHistoryItem | null;
  paused: boolean;
  onDismiss: () => void;
  onTogglePause?: () => void;
  onCancelTransfer?: (id: string) => void;
  onCopyItem?: (item: TransferHistoryItem) => void;
  onOpenFile?: (item: TransferHistoryItem) => void;
  onHoverChange?: (hovered: boolean) => void;
}

export function FloatingPill({
  activeTransfer,
  latestEvent,
  paused,
  onDismiss,
  onTogglePause,
  onCancelTransfer,
  onCopyItem,
  onOpenFile,
  onHoverChange,
}: FloatingPillProps) {
  const mode = activeTransfer ? "transferring" : latestEvent ? "landed" : "idle";
  const hasSavedFile = Boolean(
    latestEvent &&
      (latestEvent.kind === "file" || latestEvent.kind === "image") &&
      latestEvent.savedPath,
  );
  const canCopy = Boolean(
    latestEvent &&
      onCopyItem &&
      (latestEvent.previewText || latestEvent.savedPath),
  );

  return (
    <div className="pointer-events-none flex items-center justify-center px-4">
      <motion.div
        layout
        transition={{ type: "spring", ...springs.pillMorph }}
        onMouseEnter={() => onHoverChange?.(true)}
        onMouseLeave={() => onHoverChange?.(false)}
        className="pointer-events-auto flex items-center gap-2.5 rounded-full border border-white/15 bg-[#141416]/95 px-4 py-2 text-[#FAF9F5] shadow-[0_14px_36px_rgba(20,20,22,0.38)] backdrop-blur-md"
      >
        <AnimatePresence mode="wait" initial={false}>
          {mode === "transferring" && activeTransfer && (
            <motion.div
              key="transferring"
              initial={{ opacity: 0, scale: 0.94 }}
              animate={{ opacity: 1, scale: 1 }}
              exit={{ opacity: 0, scale: 0.94 }}
              className="flex items-center gap-3"
            >
              <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-[#7C3AED] text-white">
                <FlickLogo className="h-3.5 w-3.5" />
              </span>
              <div className="flex flex-col leading-tight">
                <span className="max-w-[220px] truncate text-xs font-semibold tracking-tight text-white">
                  {activeTransfer.label}
                </span>
                <div className="flex items-center gap-2 text-[11px] text-zinc-400">
                  <SquiggleProgress progress={activeTransfer.progress} />
                  <span className="font-mono text-[#A78BFA]">
                    {formatSpeed(activeTransfer.speedBytesPerSec)}
                  </span>
                </div>
              </div>
              <div className="flex items-center gap-1 pl-1">
                {onTogglePause && (
                  <button
                    type="button"
                    onClick={onTogglePause}
                    aria-label={paused ? "Resume sync" : "Pause sync"}
                    title={paused ? "Resume sync" : "Pause sync"}
                    className="flex h-6 w-6 cursor-pointer items-center justify-center rounded-full border border-white/15 bg-white/10 text-zinc-200 transition hover:bg-white/20 hover:text-white"
                  >
                    {paused ? <Play className="h-3 w-3" /> : <Pause className="h-3 w-3" />}
                  </button>
                )}
                {onCancelTransfer && (
                  <button
                    type="button"
                    onClick={() => onCancelTransfer(activeTransfer.id)}
                    aria-label="Cancel active transfer"
                    title="Cancel transfer"
                    className="flex h-6 w-6 cursor-pointer items-center justify-center rounded-full border border-white/15 bg-white/10 text-zinc-300 transition hover:border-red-400/40 hover:bg-red-500/20 hover:text-red-200"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
            </motion.div>
          )}

          {mode === "landed" && latestEvent && (
            <motion.div
              key={latestEvent.id}
              initial={{ opacity: 0, y: 6 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -6 }}
              className="flex items-center gap-2"
            >
              <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-[#10B981] text-[#141416]">
                {latestEvent.direction === "incoming" ? (
                  <MagnetDoodle className="h-3.5 w-3.5" />
                ) : (
                  <PaperPlaneDoodle className="h-3.5 w-3.5" />
                )}
              </span>
              <span className="max-w-[280px] truncate text-xs font-medium text-zinc-100">
                {getTransferQuip({
                  direction: latestEvent.direction,
                  kind: latestEvent.kind,
                  peerName: latestEvent.peerName,
                  fileName: latestEvent.fileName,
                  sizeBytes: latestEvent.sizeBytes,
                  elapsedMs: latestEvent.elapsedMs,
                })}
              </span>

              <div className="flex items-center gap-1.5 pl-0.5">
                {canCopy && onCopyItem && (
                  <button
                    type="button"
                    onClick={() => onCopyItem(latestEvent)}
                    className="cursor-pointer rounded-full bg-[#7C3AED] px-2.5 py-0.5 text-[11px] font-semibold text-white transition hover:bg-[#8B5CF6]"
                  >
                    Copy
                  </button>
                )}
                {hasSavedFile && onOpenFile && (
                  <button
                    type="button"
                    onClick={() => onOpenFile(latestEvent)}
                    className="cursor-pointer rounded-full border border-white/15 bg-white/10 px-2.5 py-0.5 text-[11px] font-semibold text-zinc-100 transition hover:bg-white/20"
                  >
                    Open
                  </button>
                )}
              </div>

              <button
                type="button"
                onClick={onDismiss}
                className="cursor-pointer rounded-full px-1.5 text-xs text-zinc-400 transition hover:text-white"
                aria-label="Dismiss pill"
              >
                ×
              </button>
            </motion.div>
          )}

          {mode === "idle" && (
            <motion.div
              key="idle"
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              className="flex items-center px-1.5"
            >
              <span className="text-[11px] font-medium text-zinc-300">
                {paused ? "shh — sync paused" : "flick listening on LAN"}
              </span>
            </motion.div>
          )}
        </AnimatePresence>
      </motion.div>
    </div>
  );
}
