import { Laptop, Smartphone } from "lucide-react";

export interface RadarPeer {
  id: string;
  label: string;
  latencyMs?: number;
  online: boolean;
  /** Polar angle in degrees (0 = right, -90 = top). */
  angleDeg?: number;
}

interface ProximityRadarProps {
  peers: RadarPeer[];
  /** "compact" fits inside the Dashboard sidebar; "showcase" is larger for the Landing page. */
  size?: "compact" | "showcase";
  centerLabel?: string;
}

/**
 * Maps real LAN RTT latency (ms) to a clamped polar radius (% of scope diameter, max 44%).
 *  - <= 5ms  -> inner ring (18% - 23%)
 *  - 6-20ms  -> mid ring   (26% - 34%)
 *  - > 20ms  -> outer ring (36% - 42%)
 *  - offline -> perimeter  (44%)
 */
function latencyToRadiusPct(latencyMs: number | undefined, online: boolean): number {
  if (!online) return 44;
  const ms = Math.max(1, latencyMs ?? 3);
  if (ms <= 5) {
    return 18 + ((ms - 1) / 4) * 5;
  }
  if (ms <= 20) {
    return 25 + ((ms - 5) / 15) * 9;
  }
  return Math.min(42, 35 + Math.log10(ms - 19) * 5);
}

const DEFAULT_ANGLES = [-128, 32, -45, 145];

export function ProximityRadar({
  peers,
  size = "showcase",
  centerLabel = "This PC",
}: ProximityRadarProps) {
  const isCompact = size === "compact";
  const boxClass = isCompact ? "h-48 w-full" : "h-72 w-full sm:h-80";

  return (
    <div
      className={`relative overflow-hidden rounded-lg border border-white/10 bg-[#111114] ${boxClass}`}
      role="img"
      aria-label={
        peers.length > 0
          ? `LAN proximity radar showing ${peers
              .map((p) =>
                p.online
                  ? `${p.label} at ${p.latencyMs ?? 3} milliseconds`
                  : `${p.label} offline`,
              )
              .join(", ")}`
          : "LAN proximity radar listening for nearby paired devices"
      }
    >
      {/* Square centered polar coordinate stage */}
      <div className="pointer-events-none absolute inset-0 flex items-center justify-center">
        <div
          className={`relative aspect-square ${
            isCompact ? "h-[176px]" : "h-[264px] sm:h-[296px]"
          }`}
        >
          {/* Faint crosshair axes */}
          <div className="absolute inset-x-0 top-1/2 h-px bg-white/[0.05]" />
          <div className="absolute inset-y-0 left-1/2 w-px bg-white/[0.05]" />

          {/* Concentric RTT range rings */}
          <div className="absolute inset-[28%] rounded-full border border-white/[0.11]" />
          <div className="absolute inset-[13%] rounded-full border border-white/[0.08]" />
          <div className="absolute inset-0 rounded-full border border-dashed border-white/[0.07]" />

          {/* Range scale micro-labels */}
          {!isCompact && (
            <>
              <span className="absolute top-[28%] left-1/2 -translate-x-1/2 -translate-y-1/2 bg-[#111114] px-1 font-mono text-[9px] text-zinc-500">
                5ms
              </span>
              <span className="absolute top-[13%] left-1/2 -translate-x-1/2 -translate-y-1/2 bg-[#111114] px-1 font-mono text-[9px] text-zinc-600">
                15ms
              </span>
              <span className="absolute top-0 left-1/2 -translate-x-1/2 -translate-y-1/2 bg-[#111114] px-1 font-mono text-[9px] text-zinc-600">
                30ms+
              </span>
            </>
          )}

          {/* GPU-composited sweeping conic-gradient scanner cone */}
          <div className="radar-sweep-cone absolute inset-0 rounded-full" />

          {/* Center Origin Node (This PC) */}
          <div className="absolute top-1/2 left-1/2 z-10 -translate-x-1/2 -translate-y-1/2">
            <div
              className={`flex items-center justify-center rounded-full border border-white/25 bg-[#1B1B1F] text-white shadow-[0_0_24px_rgba(124,58,237,0.35)] ${
                isCompact ? "h-9 w-9" : "h-12 w-12"
              }`}
            >
              <Laptop className={isCompact ? "h-4 w-4 text-[#C4B5FD]" : "h-5 w-5 text-[#C4B5FD]"} />
            </div>
            {!isCompact && (
              <span className="mt-1.5 block text-center font-mono text-[10px] font-medium text-zinc-400">
                {centerLabel}
              </span>
            )}
          </div>

          {/* Radially Positioned Peer Blips */}
          {peers.map((peer, idx) => {
            const angleDeg = peer.angleDeg ?? DEFAULT_ANGLES[idx % DEFAULT_ANGLES.length]!;
            const rad = (angleDeg * Math.PI) / 180;
            const r = latencyToRadiusPct(peer.latencyMs, peer.online);
            const leftPct = 50 + r * Math.cos(rad);
            const topPct = 50 + r * Math.sin(rad);

            const isClose = peer.online && (peer.latencyMs ?? 3) <= 5;
            const isMid = peer.online && (peer.latencyMs ?? 3) > 5 && (peer.latencyMs ?? 3) <= 20;

            return (
              <div
                key={peer.id}
                style={{ left: `${leftPct}%`, top: `${topPct}%` }}
                className="absolute z-20 -translate-x-1/2 -translate-y-1/2 transition-all duration-700 ease-out"
              >
                <div className="flex flex-col items-center">
                  <div
                    className={`relative flex items-center justify-center rounded-full border ${
                      isCompact ? "h-7 w-7" : "h-9 w-9"
                    } ${
                      !peer.online
                        ? "border-zinc-700 bg-zinc-900 text-zinc-500"
                        : isClose
                          ? "border-emerald-400/70 bg-emerald-500/20 text-emerald-300 shadow-[0_0_16px_rgba(16,185,129,0.35)]"
                          : isMid
                            ? "border-[#A78BFA]/70 bg-[#7C3AED]/25 text-[#C4B5FD] shadow-[0_0_14px_rgba(124,58,237,0.3)]"
                            : "border-amber-400/60 bg-amber-500/15 text-amber-300"
                    }`}
                  >
                    <Smartphone className={isCompact ? "h-3.5 w-3.5" : "h-4 w-4"} />
                    {peer.online && (
                      <span
                        className={`absolute -top-0.5 -right-0.5 h-2 w-2 rounded-full ring-2 ring-[#111114] ${
                          isClose
                            ? "bg-emerald-400"
                            : isMid
                              ? "bg-[#A78BFA]"
                              : "bg-amber-400"
                        }`}
                      />
                    )}
                  </div>

                  <div className="mt-1 flex items-center gap-1 rounded-sm border border-white/10 bg-[#141416]/95 px-1.5 py-0.5 whitespace-nowrap">
                    <span className="max-w-[84px] truncate text-[10px] font-semibold text-zinc-100">
                      {peer.label}
                    </span>
                    <span
                      className={`font-mono text-[9px] font-semibold ${
                        !peer.online
                          ? "text-zinc-500"
                          : isClose
                            ? "text-emerald-400"
                            : isMid
                              ? "text-[#C4B5FD]"
                              : "text-amber-300"
                      }`}
                    >
                      {peer.online ? `${peer.latencyMs ?? 3}ms` : "offline"}
                    </span>
                  </div>
                </div>
              </div>
            );
          })}
        </div>
      </div>

      {/* Subtle Corner Legend */}
      <div className="pointer-events-none absolute right-3 bottom-2.5 left-3 flex items-center justify-between font-mono text-[10px] text-zinc-500">
        <span>LAN proximity</span>
        <span>{peers.some((p) => p.online) ? "RTT mapped" : "listening"}</span>
      </div>
    </div>
  );
}
