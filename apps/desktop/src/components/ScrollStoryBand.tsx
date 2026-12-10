import { useState } from "react";
import { AnimatePresence, motion } from "framer-motion";
import {
  Check,
  ClipboardCopy,
  CloudOff,
  Film,
  Image as ImageIcon,
  Laptop,
  Lock,
  Smartphone,
  Sparkles,
} from "lucide-react";
import { springs } from "@flick/ui-kit";

type ScenarioId = "otp" | "screenshot" | "video";

interface Scenario {
  id: ScenarioId;
  label: string;
  size: string;
  lanTime: string;
  lanSpeed: string;
  lanDetail: string;
  cloudTime: string;
  cloudDetail: string;
  durationSec: number;
  preview: string;
  badge: string;
}

const SCENARIOS: Scenario[] = [
  {
    id: "otp",
    label: "OTP & Links",
    size: "44 B",
    lanTime: "4ms",
    lanSpeed: "Direct TCP",
    lanDetail: "Lands straight in Windows clipboard — Ctrl+V ready before you look up.",
    cloudTime: "~2.4s",
    cloudDetail: "App switch → message yourself → wait for push sync → copy again.",
    durationSec: 0.35,
    preview: "Login code: 849201 · https://github.com/josh-osagie",
    badge: "Ctrl+V ready",
  },
  {
    id: "screenshot",
    label: "Screenshot",
    size: "1.8 MB",
    lanTime: "34ms",
    lanSpeed: "54 MB/s",
    lanDetail: "Full PNG copied to clipboard & saved to Downloads/Flick in one hop.",
    cloudTime: "~6.8s",
    cloudDetail: "Upload to drive or chat, re-compressed JPEG, manual download.",
    durationSec: 0.6,
    preview: "screenshot_2026.png · 1440×3120 · lossless PNG",
    badge: "Lossless PNG",
  },
  {
    id: "video",
    label: "Raw Video",
    size: "200 MB",
    lanTime: "2.9s",
    lanSpeed: "68 MB/s",
    lanDetail: "Streamed chunk-by-chunk over local Wi-Fi 6 with zero compression.",
    cloudTime: "~48s+",
    cloudDetail: "Hits chat size limits or burns upload bandwidth & cloud storage.",
    durationSec: 1.05,
    preview: "studio_demo_4k.mp4 · 200 MB · original bitrate",
    badge: "Zero compression",
  },
];

function ScenarioIcon({ id }: { id: ScenarioId }) {
  switch (id) {
    case "otp":
      return <ClipboardCopy className="h-3.5 w-3.5" />;
    case "screenshot":
      return <ImageIcon className="h-3.5 w-3.5" />;
    case "video":
      return <Film className="h-3.5 w-3.5" />;
  }
}

export function ScrollStoryBand() {
  const [selectedId, setSelectedId] = useState<ScenarioId>("otp");
  const [beamKey, setBeamKey] = useState(0);

  const scenario = SCENARIOS.find((s) => s.id === selectedId) ?? SCENARIOS[0]!;

  const handleSelect = (id: ScenarioId) => {
    setSelectedId(id);
    setBeamKey((k) => k + 1);
  };

  return (
    <section className="relative bg-[#141416] px-6 py-20 text-zinc-100 sm:py-24">
      <div className="mx-auto flex w-full max-w-4xl flex-col gap-10">
        {/* Compact, proportionate header + scenario switcher */}
        <div className="flex flex-col justify-between gap-5 sm:flex-row sm:items-end">
          <div className="max-w-lg">
            <p className="font-mono text-[11px] font-semibold tracking-[0.16em] text-[#A78BFA] uppercase">
              Direct LAN Tunnel
            </p>
            <h2 className="mt-2 text-2xl font-bold tracking-tight text-white sm:text-3xl">
              Skip the cloud detour.
            </h2>
            <p className="mt-2 text-sm leading-relaxed text-zinc-400">
              Pick a payload below to see how Flick moves it across your router instead of
              bouncing through a server thousands of miles away.
            </p>
          </div>

          <div
            className="inline-flex self-start rounded-full border border-white/10 bg-[#1C1C20] p-1"
            role="tablist"
            aria-label="Payload scenarios"
          >
            {SCENARIOS.map((item) => {
              const active = item.id === selectedId;
              return (
                <button
                  key={item.id}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => handleSelect(item.id)}
                  className={`inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-semibold transition ${
                    active
                      ? "bg-[#7C3AED] text-white"
                      : "text-zinc-400 hover:text-zinc-100"
                  }`}
                >
                  <ScenarioIcon id={item.id} />
                  <span>{item.label}</span>
                </button>
              );
            })}
          </div>
        </div>

        {/* Interactive Phone <-> PC LAN Beam Visualizer */}
        <div className="rounded-3xl border border-white/10 bg-[#1B1B1F] p-5 sm:p-7">
          <div className="grid grid-cols-1 items-center gap-6 md:grid-cols-[180px_1fr_180px]">
            {/* Android Node */}
            <div className="flex items-center gap-3 rounded-2xl border border-white/10 bg-[#141416] px-4 py-3.5 md:flex-col md:items-start md:gap-2">
              <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-white/5 text-zinc-200">
                <Smartphone className="h-4 w-4" />
              </div>
              <div>
                <p className="text-xs font-bold text-white">Android</p>
                <p className="font-mono text-[11px] text-zinc-500">192.168.1.88</p>
              </div>
            </div>

            {/* Live Packet Wire */}
            <div className="flex flex-col gap-3">
              <div className="flex items-center justify-between text-[11px] font-mono">
                <span className="text-zinc-400">{scenario.size}</span>
                <span className="text-[#A78BFA]">{scenario.lanSpeed} · mTLS</span>
                <span className="font-bold text-emerald-400">{scenario.lanTime}</span>
              </div>

              <div className="relative h-2 overflow-hidden rounded-full bg-white/8">
                <motion.div
                  key={`${scenario.id}-${beamKey}`}
                  initial={{ x: "-100%" }}
                  animate={{ x: "0%" }}
                  transition={{ duration: scenario.durationSec, ease: [0.22, 1, 0.36, 1] }}
                  className="h-full w-full rounded-full bg-[#7C3AED]"
                />
              </div>

              <AnimatePresence mode="wait">
                <motion.div
                  key={`${scenario.id}-${beamKey}`}
                  initial={{ opacity: 0, y: 4 }}
                  animate={{ opacity: 1, y: 0 }}
                  exit={{ opacity: 0, y: -4 }}
                  transition={{ type: "spring", ...springs.snappy }}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-white/8 bg-[#141416] px-3.5 py-2.5"
                >
                  <span className="truncate font-mono text-xs text-zinc-300">
                    {scenario.preview}
                  </span>
                  <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-0.5 font-mono text-[10px] font-bold text-emerald-300">
                    <Check className="h-3 w-3" />
                    {scenario.badge}
                  </span>
                </motion.div>
              </AnimatePresence>
            </div>

            {/* Windows PC Node */}
            <div className="flex items-center gap-3 rounded-2xl border border-white/10 bg-[#141416] px-4 py-3.5 md:flex-col md:items-start md:gap-2">
              <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-[#7C3AED]/20 text-[#A78BFA]">
                <Laptop className="h-4 w-4" />
              </div>
              <div>
                <p className="text-xs font-bold text-white">Windows PC</p>
                <p className="font-mono text-[11px] text-zinc-500">192.168.1.42</p>
              </div>
            </div>
          </div>

          {/* Flick vs Cloud Comparison Strip */}
          <div className="mt-6 grid grid-cols-1 gap-3 border-t border-white/8 pt-5 sm:grid-cols-2">
            <div className="rounded-2xl border border-[#7C3AED]/30 bg-[#7C3AED]/10 px-4 py-3.5">
              <div className="flex items-center justify-between">
                <span className="text-xs font-bold text-white">With Flick LAN</span>
                <span className="font-mono text-xs font-bold text-[#C4B5FD]">
                  {scenario.lanTime}
                </span>
              </div>
              <p className="mt-1 text-xs leading-relaxed text-zinc-300">
                {scenario.lanDetail}
              </p>
            </div>

            <div className="rounded-2xl border border-white/8 bg-[#141416]/70 px-4 py-3.5">
              <div className="flex items-center justify-between">
                <span className="text-xs font-semibold text-zinc-400">
                  Messaging yourself / Cloud
                </span>
                <span className="font-mono text-xs font-semibold text-zinc-500">
                  {scenario.cloudTime}
                </span>
              </div>
              <p className="mt-1 text-xs leading-relaxed text-zinc-500">
                {scenario.cloudDetail}
              </p>
            </div>
          </div>
        </div>

        {/* Three Compact Engineering Invariants */}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div className="rounded-2xl border border-white/8 bg-[#1B1B1F]/70 p-4">
            <Lock className="h-4 w-4 text-[#A78BFA]" />
            <h3 className="mt-2.5 text-sm font-bold text-white">Pinned mTLS</h3>
            <p className="mt-1 text-xs leading-relaxed text-zinc-400">
              Ed25519 certs pinned during QR pairing. Only your two devices can talk.
            </p>
          </div>

          <div className="rounded-2xl border border-white/8 bg-[#1B1B1F]/70 p-4">
            <CloudOff className="h-4 w-4 text-[#A78BFA]" />
            <h3 className="mt-2.5 text-sm font-bold text-white">$0 cloud hop</h3>
            <p className="mt-1 text-xs leading-relaxed text-zinc-400">
              No account, no relay server, no bandwidth bill. Works even when your ISP drops.
            </p>
          </div>

          <div className="rounded-2xl border border-white/8 bg-[#1B1B1F]/70 p-4">
            <Sparkles className="h-4 w-4 text-[#A78BFA]" />
            <h3 className="mt-2.5 text-sm font-bold text-white">Original bytes</h3>
            <p className="mt-1 text-xs leading-relaxed text-zinc-400">
              Photos, PDFs, and APKs land bit-for-bit intact in your Downloads/Flick folder.
            </p>
          </div>
        </div>
      </div>
    </section>
  );
}
