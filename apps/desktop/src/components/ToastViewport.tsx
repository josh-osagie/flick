import { AnimatePresence, motion } from "framer-motion";
import { AlertCircle, CheckCircle2, Info, X } from "lucide-react";
import { springs } from "@flick/ui-kit";
import type { ToastItem, ToastTone } from "../lib/useToasts";

interface ToastViewportProps {
  toasts: ToastItem[];
  onDismiss: (id: string) => void;
}

const TONE_STYLES: Record<
  ToastTone,
  { container: string; iconWrap: string; Icon: typeof CheckCircle2 }
> = {
  success: {
    container: "border-emerald-200/80 bg-white/95 text-[#141416]",
    iconWrap: "bg-emerald-100 text-emerald-700",
    Icon: CheckCircle2,
  },
  info: {
    container: "border-stone-200/90 bg-white/95 text-[#141416]",
    iconWrap: "bg-violet-100 text-[#7C3AED]",
    Icon: Info,
  },
  error: {
    container: "border-amber-200/90 bg-amber-50/95 text-amber-950",
    iconWrap: "bg-amber-200/70 text-amber-800",
    Icon: AlertCircle,
  },
};

export function ToastViewport({ toasts, onDismiss }: ToastViewportProps) {
  return (
    <div
      aria-live="polite"
      className="pointer-events-none fixed top-4 right-4 z-[60] flex max-w-sm flex-col items-end gap-2"
    >
      <AnimatePresence initial={false}>
        {toasts.map((toast) => {
          const { container, iconWrap, Icon } = TONE_STYLES[toast.tone];
          return (
            <motion.div
              key={toast.id}
              layout
              role={toast.tone === "error" ? "alert" : "status"}
              initial={{ opacity: 0, y: -10, scale: 0.96 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={{ opacity: 0, y: -8, scale: 0.96 }}
              transition={{ type: "spring", ...springs.playful }}
              className={`pointer-events-auto flex items-center gap-2.5 rounded-2xl border px-3.5 py-2.5 text-xs font-medium shadow-[0_12px_30px_rgba(20,20,22,0.12)] backdrop-blur-md ${container}`}
            >
              <span
                className={`flex h-5 w-5 shrink-0 items-center justify-center rounded-full ${iconWrap}`}
              >
                <Icon className="h-3.5 w-3.5" />
              </span>
              <span className="leading-snug">{toast.message}</span>
              <button
                type="button"
                onClick={() => onDismiss(toast.id)}
                aria-label="Dismiss notification"
                className="ml-1 shrink-0 cursor-pointer rounded-full p-0.5 text-stone-400 transition hover:bg-black/5 hover:text-[#141416]"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            </motion.div>
          );
        })}
      </AnimatePresence>
    </div>
  );
}
