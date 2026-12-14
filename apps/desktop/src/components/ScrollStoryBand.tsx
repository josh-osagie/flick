import { useEffect, useMemo, useRef, useState } from "react";
import { AnimatePresence, motion, useInView, useReducedMotion } from "framer-motion";
import {
  Check,
  ClipboardCopy,
  CloudOff,
  FileText,
  Film,
  Lock,
  RotateCcw,
  Sparkles,
} from "lucide-react";
import { springs } from "@flick/ui-kit";

type StepId = "file" | "text" | "video";

interface SequenceStep {
  id: StepId;
  indexLabel: string;
  label: string;
  size: string;
  lanTime: string;
  lanSpeed: string;
  lanDetail: string;
  cloudTime: string;
  cloudDetail: string;
  /** Perceptually compressed race durations (seconds) */
  lanDurationSec: number;
  cloudDurationSec: number;
  /** Total dwell time before auto-advancing (ms) */
  dwellMs: number;
  preview: string;
  badge: string;
}

const SEQUENCE: SequenceStep[] = [
  {
    id: "file",
    indexLabel: "01",
    label: "File",
    size: "1.8 MB",
    lanTime: "34ms",
    lanSpeed: "54 MB/s",
    lanDetail: "Original bytes land in Downloads/Flick in one local hop — zero re-encoding.",
    cloudTime: "~6.8s",
    cloudDetail: "Upload to cloud drive or chat, wait for server sync, then manually download.",
    lanDurationSec: 0.68,
    cloudDurationSec: 4.2,
    dwellMs: 4200,
    preview: "document.pdf · 1.8 MB · SHA-256 verified",
    badge: "Original file",
  },
  {
    id: "text",
    indexLabel: "02",
    label: "Text",
    size: "48 B",
    lanTime: "4ms",
    lanSpeed: "Direct TCP",
    lanDetail: "Drops straight into Windows clipboard — Ctrl+V ready before you look up.",
    cloudTime: "~2.4s",
    cloudDetail: "Switch apps, message yourself, wait for push sync, copy again.",
    lanDurationSec: 0.42,
    cloudDurationSec: 3.2,
    dwellMs: 3600,
    preview: "123456 · Lorem ipsum dolor sit amet",
    badge: "Ctrl+V ready",
  },
  {
    id: "video",
    indexLabel: "03",
    label: "Video",
    size: "200 MB",
    lanTime: "2.9s",
    lanSpeed: "68 MB/s",
    lanDetail: "Streamed chunk-by-chunk over local Wi-Fi with zero compression.",
    cloudTime: "~48s+",
    cloudDetail: "Hits chat size limits or burns upload bandwidth and cloud storage.",
    lanDurationSec: 1.15,
    cloudDurationSec: 5.4,
    dwellMs: 4800,
    preview: "sample_4k.mp4 · 200 MB · original bitrate",
    badge: "Zero compression",
  },
];

// Coordinate-locked SVG topology geometry (viewBox 0 0 760 286)
const CLOUD_START = { x: 118, y: 170 };
const CLOUD_CTRL = { x: 380, y: 18 };
const CLOUD_END = { x: 642, y: 170 };
const CLOUD_ARC_PATH = `M ${CLOUD_START.x} ${CLOUD_START.y} Q ${CLOUD_CTRL.x} ${CLOUD_CTRL.y} ${CLOUD_END.x} ${CLOUD_END.y}`;

const LAN_START_X = 122;
const LAN_END_X = 636;
const LAN_Y = 202;
const LAN_CHORD_PATH = `M ${LAN_START_X} ${LAN_Y} L ${LAN_END_X} ${LAN_Y}`;

function sampleQuadBezier(steps: number) {
  const xs: number[] = [];
  const ys: number[] = [];
  for (let i = 0; i <= steps; i++) {
    const t = i / steps;
    const inv = 1 - t;
    xs.push(
      inv * inv * CLOUD_START.x + 2 * inv * t * CLOUD_CTRL.x + t * t * CLOUD_END.x,
    );
    ys.push(
      inv * inv * CLOUD_START.y + 2 * inv * t * CLOUD_CTRL.y + t * t * CLOUD_END.y,
    );
  }
  return { xs, ys };
}

function StepIcon({ id }: { id: StepId }) {
  switch (id) {
    case "file":
      return <FileText className="h-3.5 w-3.5" />;
    case "text":
      return <ClipboardCopy className="h-3.5 w-3.5" />;
    case "video":
      return <Film className="h-3.5 w-3.5" />;
  }
}

export function ScrollStoryBand() {
  const [stepIndex, setStepIndex] = useState(0);
  const [raceKey, setRaceKey] = useState(0);
  const [hovered, setHovered] = useState(false);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const isInView = useInView(stageRef, { once: false, amount: 0.35 });
  const prefersReducedMotion = useReducedMotion();

  const step = SEQUENCE[stepIndex] ?? SEQUENCE[0]!;
  const cloudCurve = useMemo(() => sampleQuadBezier(20), []);

  // Autonomous File -> Text -> Video state-machine sequencer (pauses on hover)
  useEffect(() => {
    if (!isInView || hovered || prefersReducedMotion) return;
    const timer = window.setTimeout(() => {
      setStepIndex((prev) => (prev + 1) % SEQUENCE.length);
      setRaceKey((k) => k + 1);
    }, step.dwellMs);
    return () => window.clearTimeout(timer);
  }, [isInView, hovered, prefersReducedMotion, step.dwellMs, stepIndex, raceKey]);

  const handleJump = (idx: number) => {
    setStepIndex(idx);
    setRaceKey((k) => k + 1);
  };

  const handleReplay = () => {
    setRaceKey((k) => k + 1);
  };

  const animateKey = `${step.id}-${raceKey}-${isInView ? "live" : "wait"}`;
  const shouldAnimate = isInView && !prefersReducedMotion;

  return (
    <section className="relative bg-[#141416] px-6 py-20 text-zinc-100 sm:py-24">
      <div className="mx-auto flex w-full max-w-4xl flex-col gap-10">
        {/* Compact Header */}
        <div className="max-w-xl">
          <p className="font-hand text-2xl font-bold text-[#A78BFA]">
            direct LAN tunnel
          </p>
          <h2 className="mt-1 text-2xl font-bold tracking-tight text-white sm:text-3xl">
            Skip the cloud detour.
          </h2>
          <p className="mt-2 text-sm leading-relaxed text-zinc-400">
            Watch how Flick moves a file, text snippet, and raw video straight across your
            router instead of bouncing through a server thousands of miles away.
          </p>
        </div>

        {/* Concentric Architectural Stage (outer rounded-xl -> inner rounded-lg -> tags rounded-sm) */}
        <div
          ref={stageRef}
          onMouseEnter={() => setHovered(true)}
          onMouseLeave={() => setHovered(false)}
          className="rounded-xl border border-white/10 bg-[#1B1B1F] p-4 sm:p-6"
        >
          {/* Quiet Telemetry + Sequence Step Dots */}
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3 border-b border-white/8 pb-3.5">
            <div className="flex flex-wrap items-center gap-2 font-mono text-[11px]">
              <span className="inline-flex items-center gap-1.5 rounded-sm border border-white/10 bg-white/5 px-2 py-0.5 text-zinc-200">
                <StepIcon id={step.id} />
                <span>{step.label}</span>
              </span>
              <span className="rounded-sm bg-white/5 px-2 py-0.5 text-zinc-300">
                {step.size}
              </span>
              <span className="text-[#A78BFA]">{step.lanSpeed} · mTLS</span>
              <span className="text-zinc-600">·</span>
              <span className="font-bold text-emerald-400">{step.lanTime} LAN</span>
              <span className="text-zinc-600">vs</span>
              <span className="text-zinc-500">{step.cloudTime} cloud</span>
            </div>

            <div className="flex items-center gap-3">
              {/* Quiet clickable sequence dots (no bulky tab bar) */}
              <div className="flex items-center gap-1.5" aria-label="Sequence progress">
                {SEQUENCE.map((item, idx) => {
                  const active = idx === stepIndex;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => handleJump(idx)}
                      title={`Jump to ${item.label}`}
                      aria-label={`Show ${item.label} transfer`}
                      aria-current={active ? "step" : undefined}
                      className="group flex cursor-pointer items-center py-1 focus:outline-none"
                    >
                      <span
                        className={`block h-1.5 rounded-xs transition-all duration-300 ${
                          active
                            ? "w-6 bg-[#A78BFA]"
                            : "w-2 bg-white/20 group-hover:bg-white/45"
                        }`}
                      />
                    </button>
                  );
                })}
              </div>

              <button
                type="button"
                onClick={handleReplay}
                aria-label="Replay current transfer"
                className="inline-flex cursor-pointer items-center gap-1 rounded-md border border-white/10 bg-[#141416] px-2.5 py-1 text-[11px] font-medium text-zinc-300 transition hover:border-white/25 hover:text-white active:scale-[0.98]"
              >
                <RotateCcw className="h-3 w-3" />
                <span className="hidden sm:inline">Replay</span>
              </button>
            </div>
          </div>

          {/* Coordinate-Locked Monoline SVG Race Illustration */}
          <div className="relative overflow-hidden rounded-lg border border-white/8 bg-[#141416] px-2 py-3 sm:px-4">
            <svg
              viewBox="0 0 760 286"
              fill="none"
              className="block h-auto w-full select-none"
              role="img"
              aria-label={`Animated comparison showing ${step.label} transferring in ${step.lanTime} over direct local Wi-Fi versus ${step.cloudTime} through a distant cloud server`}
            >
              <defs>
                <linearGradient
                  id="lanBeamGrad"
                  x1="122"
                  y1="202"
                  x2="636"
                  y2="202"
                  gradientUnits="userSpaceOnUse"
                >
                  <stop offset="0%" stopColor="#7C3AED" />
                  <stop offset="65%" stopColor="#A78BFA" />
                  <stop offset="100%" stopColor="#10B981" />
                </linearGradient>
                <filter id="packetGlow" x="-80%" y="-80%" width="260%" height="260%">
                  <feGaussianBlur stdDeviation="4" result="blur" />
                  <feMerge>
                    <feMergeNode in="blur" />
                    <feMergeNode in="SourceGraphic" />
                  </feMerge>
                </filter>
              </defs>

              {/* Subtle dot grid texture */}
              <g fill="white" fillOpacity="0.06">
                <circle cx="210" cy="118" r="1" />
                <circle cx="290" cy="142" r="1" />
                <circle cx="470" cy="142" r="1" />
                <circle cx="550" cy="118" r="1" />
                <circle cx="250" cy="240" r="1" />
                <circle cx="510" cy="240" r="1" />
              </g>

              {/* ===== TOP PATH: CLOUD DETOUR ARC ===== */}
              <path
                d={CLOUD_ARC_PATH}
                stroke="#52525B"
                strokeOpacity="0.45"
                strokeWidth="1.35"
                strokeDasharray="4 6"
                strokeLinecap="round"
              />

              {/* Distant Cloud Server Node (centered x=380, y=56) */}
              <g transform="translate(380, 56)">
                <rect
                  x="-66"
                  y="-28"
                  width="132"
                  height="50"
                  rx="6"
                  fill="#141416"
                  stroke="#27272A"
                  strokeWidth="1"
                />
                <g
                  transform="translate(-16, -21)"
                  stroke="#71717A"
                  strokeWidth="1.35"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <path d="M8 20h17a5.5 5.5 0 0 0 1-10.9A7.5 7.5 0 0 0 11.4 7.5 5.5 5.5 0 0 0 8 20Z" />
                  <line x1="12" y1="15.5" x2="21" y2="15.5" strokeOpacity="0.55" />
                </g>
                <text
                  x="0"
                  y="13"
                  textAnchor="middle"
                  fill="#71717A"
                  fontSize="10"
                  fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
                >
                  cloud relay · {step.cloudTime}
                </text>
              </g>

              {/* Slow Cloud Packet crawling along the high detour arc */}
              {shouldAnimate ? (
                <motion.circle
                  key={`cloud-${animateKey}`}
                  r="4"
                  fill="#71717A"
                  initial={{ cx: CLOUD_START.x, cy: CLOUD_START.y, opacity: 0.85 }}
                  animate={{
                    cx: cloudCurve.xs,
                    cy: cloudCurve.ys,
                    opacity: [0.85, 0.75, 0.4],
                  }}
                  transition={{
                    duration: step.cloudDurationSec,
                    ease: "linear",
                  }}
                />
              ) : (
                <circle cx={CLOUD_CTRL.x - 54} cy={88} r="4" fill="#71717A" fillOpacity="0.65" />
              )}

              {/* ===== BOTTOM PATH: DIRECT LAN TUNNEL ===== */}
              <path
                d={LAN_CHORD_PATH}
                stroke="#7C3AED"
                strokeOpacity="0.22"
                strokeWidth="2"
                strokeLinecap="round"
              />

              {shouldAnimate ? (
                <motion.path
                  key={`beam-${animateKey}`}
                  d={LAN_CHORD_PATH}
                  stroke="url(#lanBeamGrad)"
                  strokeWidth="2.5"
                  strokeLinecap="round"
                  initial={{ pathLength: 0, opacity: 0.9 }}
                  animate={{ pathLength: 1, opacity: 1 }}
                  transition={{
                    duration: step.lanDurationSec,
                    ease: [0.22, 1, 0.36, 1],
                  }}
                />
              ) : (
                <path
                  d={LAN_CHORD_PATH}
                  stroke="url(#lanBeamGrad)"
                  strokeWidth="2.5"
                  strokeLinecap="round"
                />
              )}

              {/* Central Illustrated Wi-Fi Router Node */}
              <g transform="translate(380, 202)">
                {shouldAnimate && (
                  <motion.circle
                    key={`router-pulse-${animateKey}`}
                    cx="0"
                    cy="-4"
                    r="16"
                    stroke="#A78BFA"
                    strokeWidth="1.2"
                    initial={{ scale: 0.7, opacity: 0 }}
                    animate={{ scale: [0.7, 1.9], opacity: [0, 0.55, 0] }}
                    transition={{
                      delay: step.lanDurationSec * 0.42,
                      duration: 0.7,
                      ease: "easeOut",
                    }}
                  />
                )}

                <rect
                  x="-36"
                  y="-24"
                  width="72"
                  height="44"
                  rx="6"
                  fill="#1B1B1F"
                  stroke="#7C3AED"
                  strokeOpacity="0.55"
                  strokeWidth="1.25"
                />

                <g
                  stroke="white"
                  strokeOpacity="0.88"
                  strokeWidth="1.3"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <line x1="-13" y1="-6" x2="-17" y2="-16" />
                  <line x1="13" y1="-6" x2="17" y2="-16" />
                  <path d="M-6 -12 A9 9 0 0 1 6 -12" stroke="#A78BFA" />
                  <path d="M-10 -16 A14 14 0 0 1 10 -16" stroke="#A78BFA" strokeOpacity="0.55" />
                  <rect x="-22" y="-6" width="44" height="15" rx="2.5" fill="#141416" />
                  <circle cx="-13" cy="1.5" r="1.2" fill="#10B981" stroke="none" />
                  <circle cx="-7" cy="1.5" r="1.2" fill="#A78BFA" stroke="none" />
                  <line x1="2" y1="1.5" x2="15" y2="1.5" strokeOpacity="0.4" />
                </g>

                <text
                  x="0"
                  y="36"
                  textAnchor="middle"
                  fill="#A78BFA"
                  fontSize="10.5"
                  fontWeight="600"
                  fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
                >
                  your router · 1 hop · {step.lanTime}
                </text>
              </g>

              {/* Fast Glowing LAN Packet riding the chord */}
              {shouldAnimate && (
                <motion.g
                  key={`packet-${animateKey}`}
                  initial={{ x: LAN_START_X, opacity: 1 }}
                  animate={{ x: LAN_END_X, opacity: [1, 1, 0] }}
                  transition={{
                    duration: step.lanDurationSec,
                    ease: [0.22, 1, 0.36, 1],
                  }}
                >
                  <circle cx="0" cy={LAN_Y} r="5.5" fill="#C4B5FD" filter="url(#packetGlow)" />
                  <circle cx="0" cy={LAN_Y} r="2.6" fill="#FFFFFF" />
                </motion.g>
              )}

              {/* ===== LEFT NODE: ILLUSTRATED ANDROID PHONE ===== */}
              <g transform="translate(76, 152)">
                {shouldAnimate && (
                  <motion.circle
                    key={`emit-${animateKey}`}
                    cx="44"
                    cy="50"
                    r="10"
                    stroke="#A78BFA"
                    strokeWidth="1.4"
                    initial={{ scale: 0.5, opacity: 0.85 }}
                    animate={{ scale: 2.1, opacity: 0 }}
                    transition={{ duration: 0.5, ease: "easeOut" }}
                  />
                )}

                <g
                  stroke="white"
                  strokeOpacity="0.88"
                  strokeWidth="1.35"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <rect x="4" y="8" width="38" height="68" rx="6" fill="#1B1B1F" />
                  <line x1="18" y1="15" x2="28" y2="15" strokeOpacity="0.45" />
                  <rect x="10" y="23" width="26" height="16" rx="2" stroke="#A78BFA" strokeOpacity="0.7" />
                  <line x1="11" y1="47" x2="34" y2="47" strokeOpacity="0.35" />
                  <line x1="11" y1="53" x2="27" y2="53" strokeOpacity="0.28" />
                  <line x1="17" y1="69" x2="29" y2="69" strokeOpacity="0.45" />
                </g>

                <text x="23" y="96" textAnchor="middle" fill="#FFFFFF" fontSize="12" fontWeight="700">
                  Android
                </text>
                <text
                  x="23"
                  y="112"
                  textAnchor="middle"
                  fill="#71717A"
                  fontSize="10"
                  fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
                >
                  192.168.1.12
                </text>
              </g>

              {/* ===== RIGHT NODE: ILLUSTRATED WINDOWS LAPTOP ===== */}
              <g transform="translate(636, 152)">
                {shouldAnimate && (
                  <motion.circle
                    key={`arrive-${animateKey}`}
                    cx="4"
                    cy="50"
                    r="12"
                    stroke="#10B981"
                    strokeWidth="1.5"
                    initial={{ scale: 0.5, opacity: 0 }}
                    animate={{ scale: [0.5, 2.2], opacity: [0, 0.9, 0] }}
                    transition={{
                      delay: step.lanDurationSec,
                      duration: 0.65,
                      ease: "easeOut",
                    }}
                  />
                )}

                <g
                  stroke="white"
                  strokeOpacity="0.9"
                  strokeWidth="1.35"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                >
                  <rect x="8" y="16" width="66" height="44" rx="3.5" fill="#1B1B1F" />
                  <path d="M0 60 H82 L87 68 H-5 Z" fill="#1B1B1F" />
                  <line x1="16" y1="28" x2="42" y2="28" strokeOpacity="0.45" />
                  <line x1="16" y1="36" x2="56" y2="36" strokeOpacity="0.3" />
                  <line x1="16" y1="44" x2="36" y2="44" strokeOpacity="0.3" />
                </g>

                <motion.g
                  key={`check-${animateKey}`}
                  initial={shouldAnimate ? { scale: 0, opacity: 0 } : { scale: 1, opacity: 1 }}
                  animate={{ scale: 1, opacity: 1 }}
                  transition={{
                    delay: shouldAnimate ? step.lanDurationSec : 0,
                    type: "spring",
                    stiffness: 420,
                    damping: 22,
                  }}
                >
                  <rect x="62" y="11" width="18" height="18" rx="4" fill="#10B981" />
                  <path
                    d="M67.2 20.2 L69.8 22.8 L75 17.6"
                    stroke="#141416"
                    strokeWidth="2"
                    strokeLinecap="round"
                    strokeLinejoin="round"
                  />
                </motion.g>

                <text x="41" y="96" textAnchor="middle" fill="#FFFFFF" fontSize="12" fontWeight="700">
                  Windows PC
                </text>
                <text
                  x="41"
                  y="112"
                  textAnchor="middle"
                  fill="#71717A"
                  fontSize="10"
                  fontFamily="ui-monospace, SFMono-Regular, Menlo, monospace"
                >
                  192.168.1.42
                </text>
              </g>
            </svg>
          </div>

          {/* Live Delivered Specimen Payload Strip */}
          <AnimatePresence mode="wait">
            <motion.div
              key={`${step.id}-${raceKey}`}
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: -4 }}
              transition={{ type: "spring", ...springs.snappy }}
              className="mt-3.5 flex flex-wrap items-center justify-between gap-2 rounded-md border border-white/8 bg-[#141416] px-3.5 py-2.5"
            >
              <span className="truncate font-mono text-xs text-zinc-300">
                {step.preview}
              </span>
              <span className="inline-flex shrink-0 items-center gap-1 rounded-sm border border-emerald-500/25 bg-emerald-500/10 px-2 py-0.5 font-mono text-[10px] font-semibold text-emerald-300">
                <Check className="h-3 w-3" />
                {step.badge}
              </span>
            </motion.div>
          </AnimatePresence>

          {/* Flick vs Cloud Comparison Strip (tight rounded-lg) */}
          <div className="mt-4 grid grid-cols-1 gap-3 border-t border-white/8 pt-4 sm:grid-cols-2">
            <div className="rounded-lg border border-[#7C3AED]/30 bg-[#7C3AED]/10 px-4 py-3">
              <div className="flex items-center justify-between">
                <span className="text-xs font-bold text-white">With Flick LAN</span>
                <span className="font-mono text-xs font-bold text-[#C4B5FD]">
                  {step.lanTime}
                </span>
              </div>
              <p className="mt-1 text-xs leading-relaxed text-zinc-300">
                {step.lanDetail}
              </p>
            </div>

            <div className="rounded-lg border border-white/8 bg-[#141416]/70 px-4 py-3">
              <div className="flex items-center justify-between">
                <span className="text-xs font-semibold text-zinc-400">
                  Messaging yourself / Cloud
                </span>
                <span className="font-mono text-xs font-semibold text-zinc-500">
                  {step.cloudTime}
                </span>
              </div>
              <p className="mt-1 text-xs leading-relaxed text-zinc-500">
                {step.cloudDetail}
              </p>
            </div>
          </div>
        </div>

        {/* Three Compact Engineering Invariants (architectural rounded-lg) */}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div className="rounded-lg border border-white/8 bg-[#1B1B1F]/70 p-4">
            <Lock className="h-4 w-4 text-[#A78BFA]" />
            <h3 className="mt-2.5 text-sm font-bold text-white">Pinned mTLS</h3>
            <p className="mt-1 text-xs leading-relaxed text-zinc-400">
              Ed25519 certs pinned during QR pairing. Only your two devices can talk.
            </p>
          </div>

          <div className="rounded-lg border border-white/8 bg-[#1B1B1F]/70 p-4">
            <CloudOff className="h-4 w-4 text-[#A78BFA]" />
            <h3 className="mt-2.5 text-sm font-bold text-white">$0 cloud hop</h3>
            <p className="mt-1 text-xs leading-relaxed text-zinc-400">
              No account, no relay server, no bandwidth bill. Works even when your ISP drops.
            </p>
          </div>

          <div className="rounded-lg border border-white/8 bg-[#1B1B1F]/70 p-4">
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
