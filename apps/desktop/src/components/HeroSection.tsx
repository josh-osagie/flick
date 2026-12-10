import { useEffect, useState } from "react";
import { motion } from "framer-motion";
import { ArrowDown, QrCode, Wifi } from "lucide-react";
import { springs } from "@flick/ui-kit";
import type { DesktopSnapshot } from "../lib/bridge";
import { BoltDoodle } from "./Doodles";
import { HorizonIllustration } from "./HorizonIllustration";

interface HeroSectionProps {
  snapshot: DesktopSnapshot | null;
  onOpenSession: () => void;
  onOpenPairing: () => void;
}

function formatLocalTime(date: Date): string {
  return date.toLocaleTimeString([], {
    hour: "numeric",
    minute: "2-digit",
  });
}

export function HeroSection({
  snapshot,
  onOpenSession,
  onOpenPairing,
}: HeroSectionProps) {
  const [clock, setClock] = useState(() => formatLocalTime(new Date()));

  useEffect(() => {
    const id = window.setInterval(() => {
      setClock(formatLocalTime(new Date()));
    }, 10_000);
    return () => window.clearInterval(id);
  }, []);

  const peerName = snapshot?.connection.peer?.deviceName;
  const latencyMs = snapshot?.connection.latencyMs;
  const isPaused = snapshot?.paused ?? false;

  const liveHeadline = peerName
    ? isPaused
      ? `it’s ${clock} · ${peerName} is paused`
      : `it’s ${clock} · ${peerName} is ${latencyMs ?? 3}ms away`
    : `it’s ${clock} · waiting for your phone on Wi-Fi`;

  return (
    <section className="violet-hero-bg relative flex min-h-[86vh] flex-col justify-between overflow-hidden text-white">
      {/* Minimal Top Navigation */}
      <header className="mx-auto flex w-full max-w-5xl items-center justify-between px-6 pt-6">
        <div className="flex items-center gap-2.5">
          <span className="flex h-9 w-9 items-center justify-center rounded-xl bg-white/15 ring-1 ring-white/25 backdrop-blur-sm">
            <BoltDoodle className="h-4 w-4 text-white" />
          </span>
          <span className="text-base font-extrabold tracking-tight">Flick</span>
        </div>

        <button
          type="button"
          onClick={onOpenSession}
          className="inline-flex cursor-pointer items-center gap-2 rounded-full border border-white/25 bg-white/10 px-3.5 py-1.5 text-xs font-semibold text-white/95 transition hover:bg-white/20"
        >
          <span>
            {peerName
              ? isPaused
                ? `${peerName} · paused`
                : `${peerName} · ${latencyMs ?? 3}ms LAN`
              : "Listening on Wi-Fi"}
          </span>
        </button>
      </header>

      {/* Center Playful Hero Content */}
      <div className="mx-auto flex w-full max-w-3xl flex-1 flex-col items-center justify-center px-6 pt-12 pb-10 text-center">
        <motion.div
          initial={{ opacity: 0, y: 14, rotate: -2 }}
          animate={{ opacity: 1, y: 0, rotate: -1.5 }}
          transition={{ type: "spring", ...springs.playful }}
          className="mb-7"
        >
          <h1 className="font-hand text-5xl leading-[1.08] font-bold tracking-tight text-white drop-shadow-[0_2px_16px_rgba(0,0,0,0.12)] sm:text-6xl md:text-7xl">
            {liveHeadline}
          </h1>
        </motion.div>

        <motion.p
          initial={{ opacity: 0, y: 10 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ delay: 0.08, duration: 0.45, ease: "easeOut" }}
          className="max-w-xl text-base leading-relaxed font-medium text-white/90 sm:text-lg"
        >
          Flick beams your clipboard, screenshots, and full-size files straight between your
          Android phone and Windows PC at raw Wi-Fi speed — no cloud, no cables, no friction.
        </motion.p>

        {/* Pill CTAs */}
        <motion.div
          initial={{ opacity: 0, y: 10 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ delay: 0.14, duration: 0.45, ease: "easeOut" }}
          className="mt-8 flex flex-wrap items-center justify-center gap-3.5"
        >
          <button
            type="button"
            onClick={onOpenSession}
            className="inline-flex cursor-pointer items-center gap-2 rounded-full bg-white px-6 py-3 text-sm font-bold text-[#141416] shadow-[0_8px_24px_rgba(20,20,22,0.18)] transition hover:-translate-y-0.5 hover:bg-violet-50 active:translate-y-0"
          >
            <ArrowDown className="h-4 w-4 text-[#7C3AED]" />
            Open Live Session
          </button>

          <button
            type="button"
            onClick={onOpenPairing}
            className="inline-flex cursor-pointer items-center gap-2 rounded-full border border-white/45 bg-white/5 px-6 py-3 text-sm font-semibold text-white transition hover:-translate-y-0.5 hover:border-white/75 hover:bg-white/15 active:translate-y-0"
          >
            <QrCode className="h-4 w-4" />
            Pair Android
          </button>
        </motion.div>

        {/* Fine Trust Metadata Line */}
        <motion.p
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          transition={{ delay: 0.22, duration: 0.5 }}
          className="mt-6 flex flex-wrap items-center justify-center gap-x-2 gap-y-1 text-xs font-medium text-white/75"
        >
          <span>Flick is free</span>
          <span aria-hidden="true">·</span>
          <span>Windows + Android</span>
          <span aria-hidden="true">·</span>
          <span>No account</span>
          <span aria-hidden="true">·</span>
          <span className="inline-flex items-center gap-1">
            <Wifi className="h-3 w-3" />
            Stays on your Wi-Fi
          </span>
        </motion.p>
      </div>

      {/* Minimalist White Single-Line Horizon Flush With Dark Band */}
      <HorizonIllustration />
    </section>
  );
}
