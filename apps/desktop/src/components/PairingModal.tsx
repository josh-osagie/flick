import { useCallback, useEffect, useState } from "react";
import { motion } from "framer-motion";
import { QRCodeSVG } from "qrcode.react";
import { AlertTriangle, RefreshCw, ShieldCheck, X } from "lucide-react";
import type { QrPairingPayload } from "@flick/protocol";
import { springs } from "@flick/ui-kit";
import { getPairingQrPayload } from "../lib/bridge";

interface PairingModalProps {
  onClose: () => void;
  onQrReady?: () => void;
}

export function PairingModal({ onClose, onQrReady }: PairingModalProps) {
  const [payload, setPayload] = useState<QrPairingPayload | null>(null);
  const [status, setStatus] = useState<"loading" | "ready" | "offline">("loading");

  const loadQr = useCallback(async () => {
    setStatus("loading");
    const live = await getPairingQrPayload();
    if (live) {
      setPayload(live);
      setStatus("ready");
      onQrReady?.();
      return;
    }
    setPayload(null);
    setStatus("offline");
  }, [onQrReady]);

  useEffect(() => {
    let active = true;
    setStatus("loading");
    void getPairingQrPayload().then((live) => {
      if (!active) return;
      if (live) {
        setPayload(live);
        setStatus("ready");
        onQrReady?.();
      } else {
        setPayload(null);
        setStatus("offline");
      }
    });
    return () => {
      active = false;
    };
  }, [onQrReady]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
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
        initial={{ opacity: 0, scale: 0.94, y: 10 }}
        animate={{ opacity: 1, scale: 1, y: 0 }}
        exit={{ opacity: 0, scale: 0.94, y: 10 }}
        transition={{ type: "spring", ...springs.playful }}
        onClick={(e) => e.stopPropagation()}
        className="relative w-full max-w-sm rounded-3xl border border-stone-200 bg-white p-6 shadow-[0_24px_60px_rgba(20,20,22,0.32)]"
      >
        <button
          type="button"
          onClick={onClose}
          className="absolute top-4 right-4 cursor-pointer rounded-full p-1.5 text-stone-400 transition hover:bg-stone-100 hover:text-[#141416]"
          aria-label="Close pairing dialog"
        >
          <X className="h-4 w-4" />
        </button>

        <div className="mb-1 inline-flex items-center gap-1.5 rounded-full bg-violet-100 px-3 py-1 text-[11px] font-bold text-[#7C3AED]">
          <ShieldCheck className="h-3.5 w-3.5" />
          E2E mTLS · Zero-Cloud Pairing
        </div>

        <h2 className="mt-2.5 text-xl font-extrabold tracking-tight text-[#141416]">
          Pair your Android
        </h2>
        <p className="mt-1 text-xs leading-relaxed text-stone-500">
          Open Flick on your phone and scan this code. Keys are exchanged directly over your Wi-Fi
          and never leave your two devices.
        </p>

        <div className="my-5 flex items-center justify-center rounded-2xl border-2 border-dashed border-violet-200 bg-[#FAF9F5] p-5">
          {status === "ready" && payload ? (
            <QRCodeSVG
              value={JSON.stringify(payload)}
              size={228}
              bgColor="#FAF9F5"
              fgColor="#141416"
              level="L"
            />
          ) : status === "offline" ? (
            <div className="flex flex-col items-center py-6 text-center">
              <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-2xl bg-amber-100 text-amber-700">
                <AlertTriangle className="h-5 w-5" />
              </div>
              <p className="text-sm font-bold text-[#141416]">Flick daemon is offline</p>
              <p className="mt-1 max-w-[230px] text-xs leading-relaxed text-stone-500">
                Start <code className="rounded bg-stone-200/70 px-1 py-0.5 text-[11px] text-[#141416]">flickd</code> on
                this PC, then retry to generate a live pairing QR.
              </p>
              <button
                type="button"
                onClick={() => void loadQr()}
                className="mt-4 inline-flex cursor-pointer items-center gap-1.5 rounded-full bg-[#141416] px-4 py-2 text-xs font-semibold text-white transition hover:bg-stone-800"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                Retry
              </button>
            </div>
          ) : (
            <div className="h-[188px] w-[188px] animate-pulse rounded-xl bg-stone-200" />
          )}
        </div>

        {status === "ready" && payload && (
          <div className="rounded-2xl border border-stone-200 bg-[#FAF9F5] px-3.5 py-2.5 font-mono text-[11px] text-stone-500">
            <div className="flex items-center justify-between">
              <span>LAN Endpoint</span>
              <span className="font-semibold text-[#141416]">
                {payload.ip}:{payload.port}
              </span>
            </div>
            <div className="mt-1 flex items-center justify-between">
              <span>Fingerprint</span>
              <span className="truncate pl-3 font-semibold text-[#7C3AED]">
                {payload.certFingerprint.slice(0, 22)}…
              </span>
            </div>
          </div>
        )}
      </motion.div>
    </div>
  );
}
