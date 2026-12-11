import { useEffect, useId, useRef } from "react";
import { motion } from "framer-motion";
import { QRCodeSVG } from "qrcode.react";
import { Download, Smartphone, X } from "lucide-react";
import { springs } from "@flick/ui-kit";
import { ANDROID_APK_URL } from "../lib/siteConfig";

interface ApkDownloadModalProps {
  onClose: () => void;
}

const FOCUSABLE_SELECTOR =
  'a[href], button:not([disabled]), [tabindex]:not([tabindex="-1"])';

export function ApkDownloadModal({ onClose }: ApkDownloadModalProps) {
  const titleId = useId();
  const descriptionId = useId();
  const dialogRef = useRef<HTMLDivElement>(null);
  const closeButtonRef = useRef<HTMLButtonElement>(null);

  // Move focus into the dialog on open and restore it to the trigger on close.
  useEffect(() => {
    const previouslyFocused = document.activeElement as HTMLElement | null;
    closeButtonRef.current?.focus();
    return () => previouslyFocused?.focus();
  }, []);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        onClose();
        return;
      }
      if (e.key !== "Tab" || !dialogRef.current) return;

      const focusables = Array.from(
        dialogRef.current.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR),
      );
      const first = focusables[0];
      const last = focusables[focusables.length - 1];
      if (!first || !last) return;

      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onClose]);

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-[#141416]/60 p-4 backdrop-blur-sm"
      onClick={onClose}
    >
      <motion.div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={descriptionId}
        initial={{ opacity: 0, scale: 0.94, y: 10 }}
        animate={{ opacity: 1, scale: 1, y: 0 }}
        exit={{ opacity: 0, scale: 0.94, y: 10 }}
        transition={{ type: "spring", ...springs.playful }}
        onClick={(e) => e.stopPropagation()}
        className="relative w-full max-w-sm rounded-3xl border border-stone-200 bg-white p-6 shadow-[0_24px_60px_rgba(20,20,22,0.32)]"
      >
        <button
          ref={closeButtonRef}
          type="button"
          onClick={onClose}
          className="absolute top-4 right-4 cursor-pointer rounded-full p-1.5 text-stone-400 transition hover:bg-stone-100 hover:text-[#141416] focus-visible:outline-2 focus-visible:outline-[#7C3AED]"
          aria-label="Close Android download dialog"
        >
          <X className="h-4 w-4" />
        </button>

        <div className="mb-1 inline-flex items-center gap-1.5 rounded-full bg-violet-100 px-3 py-1 text-[11px] font-bold text-[#7C3AED]">
          <Smartphone className="h-3.5 w-3.5" />
          Direct APK · GitHub Releases
        </div>

        <h2
          id={titleId}
          className="mt-2.5 text-xl font-extrabold tracking-tight text-[#141416]"
        >
          Get Flick on Android
        </h2>
        <p id={descriptionId} className="mt-1 text-xs leading-relaxed text-stone-500">
          Point your phone&apos;s camera at this code to download the latest{" "}
          <span className="font-mono text-[#141416]">flick.apk</span>.
        </p>

        <div className="my-5 flex items-center justify-center rounded-2xl border-2 border-dashed border-violet-200 bg-[#FAF9F5] p-5">
          <QRCodeSVG
            value={ANDROID_APK_URL}
            size={208}
            bgColor="#FAF9F5"
            fgColor="#141416"
            level="M"
            title="QR code linking to the latest flick.apk download"
          />
        </div>

        <ol className="space-y-1.5 rounded-2xl border border-stone-200 bg-[#FAF9F5] px-3.5 py-3 text-[11px] leading-relaxed text-stone-600">
          <li>
            <span className="font-semibold text-[#141416]">1.</span> Open the downloaded{" "}
            <span className="font-mono">flick.apk</span>.
          </li>
          <li>
            <span className="font-semibold text-[#141416]">2.</span> When prompted, tap{" "}
            <span className="font-semibold text-[#141416]">Settings</span> and turn on{" "}
            <span className="font-semibold text-[#141416]">Allow from this source</span> (allow
            install from unknown apps).
          </li>
          <li>
            <span className="font-semibold text-[#141416]">3.</span> Install, open Flick, and scan
            the pairing code from Flick on your PC.
          </li>
        </ol>

        <a
          href={ANDROID_APK_URL}
          className="mt-4 inline-flex w-full items-center justify-center gap-2 rounded-full bg-[#141416] px-5 py-2.5 text-sm font-semibold text-white transition hover:-translate-y-0.5 hover:bg-[#2a2a2e] active:translate-y-0 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-[#7C3AED]"
        >
          <Download className="h-4 w-4" />
          <span>Download flick.apk directly</span>
        </a>
      </motion.div>
    </div>
  );
}
