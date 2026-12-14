import { FolderOpen, Laptop, Plus, QrCode, ShieldCheck, Smartphone, Unlink } from "lucide-react";
import type { DesktopSnapshot } from "../lib/bridge";
import { ProximityRadar, type RadarPeer } from "./ProximityRadar";

interface ConnectedDevicesCardProps {
  snapshot: DesktopSnapshot | null;
  onOpenPairing: () => void;
  onUnpair: () => void;
  onToggleAutoStart?: () => void;
}

export function ConnectedDevicesCard({
  snapshot,
  onOpenPairing,
  onUnpair,
  onToggleAutoStart,
}: ConnectedDevicesCardProps) {
  const peer = snapshot?.connection.peer;
  const isConnected = snapshot?.connection.status === "connected";
  const isPaused = snapshot?.paused ?? false;
  const autoStart = snapshot?.autoStart ?? false;
  const latencyMs = snapshot?.connection.latencyMs;

  const radarPeers: RadarPeer[] = peer
    ? [
        {
          id: peer.deviceId,
          label: peer.deviceName,
          latencyMs,
          online: isConnected,
          angleDeg: -128,
        },
      ]
    : [];

  return (
    <aside className="flex flex-col gap-4">
      <div className="flex items-center justify-between">
        <h2 className="text-xs font-semibold tracking-wider text-stone-500 uppercase">
          Connected Devices
        </h2>
        <span className="font-mono text-[11px] text-stone-400">
          {peer && isConnected ? "1 online" : "0 online"}
        </span>
      </div>

      {/* Live LAN Proximity Scope */}
      <ProximityRadar peers={radarPeers} size="compact" />

      {/* Paired Phone Card */}
      <div className="rounded-2xl border border-stone-200/90 bg-white p-4 shadow-[0_1px_3px_rgba(20,20,22,0.03)]">
        {peer ? (
          <>
            <div className="flex items-start justify-between gap-3">
              <div className="flex min-w-0 items-center gap-3">
                <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-violet-50 text-[#7C3AED] ring-1 ring-violet-200/70">
                  <Smartphone className="h-4 w-4" />
                </div>
                <div className="min-w-0">
                  <p className="truncate text-sm font-bold text-[#141416]">
                    {peer.deviceName}
                  </p>
                  <p className="text-xs text-stone-500 capitalize">{peer.platform}</p>
                </div>
              </div>

              {!isConnected ? (
                <span className="inline-flex shrink-0 items-center gap-1.5 rounded-full bg-stone-100 px-2.5 py-0.5 font-mono text-[10px] font-semibold text-stone-500 ring-1 ring-stone-200/80">
                  <span className="h-1.5 w-1.5 rounded-full bg-stone-400" />
                  offline
                </span>
              ) : isPaused ? (
                <span className="inline-flex shrink-0 items-center gap-1.5 rounded-full bg-amber-50 px-2.5 py-0.5 font-mono text-[10px] font-semibold text-amber-700 ring-1 ring-amber-200/80">
                  <span className="h-1.5 w-1.5 rounded-full bg-amber-500" />
                  paused
                </span>
              ) : (
                <span className="inline-flex shrink-0 items-center gap-1.5 rounded-full bg-emerald-50 px-2.5 py-0.5 font-mono text-[10px] font-semibold text-emerald-700 ring-1 ring-emerald-200/80">
                  <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
                  {latencyMs ?? 1}ms
                </span>
              )}
            </div>

            <div className="mt-4 space-y-2 border-t border-stone-100 pt-3 font-mono text-[11px]">
              <div className="flex items-center justify-between text-stone-500">
                <span>Address</span>
                <span className="text-stone-700">
                  {peer.lastKnownPort
                    ? `${peer.lastKnownIp}:${peer.lastKnownPort}`
                    : (peer.lastKnownIp ?? "—")}
                </span>
              </div>
              <div className="flex items-center justify-between text-stone-500">
                <span className="inline-flex items-center gap-1">
                  <ShieldCheck className="h-3 w-3 text-[#7C3AED]" />
                  mTLS
                </span>
                <span className="max-w-[140px] truncate text-stone-700">
                  {peer.certFingerprint}
                </span>
              </div>
            </div>

            <div className="mt-4 flex flex-col gap-2">
              <button
                type="button"
                onClick={onOpenPairing}
                className="flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-xl border border-stone-200 bg-[#FAF9F5] px-3 py-2 text-xs font-semibold text-stone-700 transition hover:border-stone-300 hover:bg-stone-100 hover:text-[#141416]"
              >
                <Plus className="h-3.5 w-3.5" />
                <span>Pair another device</span>
              </button>
              <button
                type="button"
                onClick={onUnpair}
                className="flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-xl px-3 py-1.5 text-xs font-medium text-stone-500 transition hover:bg-rose-50 hover:text-rose-700"
              >
                <Unlink className="h-3.5 w-3.5" />
                <span>Unpair device</span>
              </button>
            </div>
          </>
        ) : (
          <div className="flex flex-col items-center py-5 text-center">
            <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-stone-100 text-stone-500">
              <Smartphone className="h-4 w-4" />
            </div>
            <p className="mt-3 text-sm font-semibold text-[#141416]">No phone connected</p>
            <p className="mt-1 text-xs leading-relaxed text-stone-500">
              Scan the QR code from Flick on your Android phone to start syncing.
            </p>
            <button
              type="button"
              onClick={onOpenPairing}
              className="mt-4 inline-flex cursor-pointer items-center gap-1.5 rounded-full bg-[#141416] px-4 py-2 text-xs font-semibold text-white transition hover:bg-[#7C3AED]"
            >
              <QrCode className="h-3.5 w-3.5" />
              <span>Pair via QR</span>
            </button>
          </div>
        )}
      </div>

      {/* Local Host Summary */}
      <div className="rounded-2xl border border-stone-200/80 bg-white/70 p-4">
        <div className="flex items-center gap-2.5">
          <Laptop className="h-4 w-4 text-stone-500" />
          <span className="text-xs font-semibold text-[#141416]">This PC</span>
        </div>
        <div className="mt-3 space-y-2 font-mono text-[11px] text-stone-500">
          <div className="flex items-center justify-between gap-2">
            <span>Listener</span>
            <span className="truncate text-stone-700">
              {snapshot ? `${snapshot.lanIp}:${snapshot.lanPort}` : "Starting…"}
            </span>
          </div>
          <div className="flex items-center justify-between gap-2">
            <span className="inline-flex items-center gap-1">
              <FolderOpen className="h-3 w-3" />
              Saves to
            </span>
            <span className="truncate text-stone-700">Downloads/Flick</span>
          </div>
          {onToggleAutoStart && (
            <div className="mt-2 flex items-center justify-between gap-2 border-t border-stone-100 pt-2.5 font-sans">
              <span className="text-xs font-medium text-stone-600">Start with Windows</span>
              <button
                type="button"
                role="switch"
                aria-checked={autoStart}
                aria-label="Start with Windows"
                onClick={onToggleAutoStart}
                className={`relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full transition-colors ${
                  autoStart ? "bg-[#7C3AED]" : "bg-stone-300"
                }`}
              >
                <span
                  className={`inline-block h-3.5 w-3.5 transform rounded-full bg-white shadow-xs transition-transform ${
                    autoStart ? "translate-x-4.5" : "translate-x-1"
                  }`}
                />
              </button>
            </div>
          )}
        </div>
      </div>
    </aside>
  );
}
