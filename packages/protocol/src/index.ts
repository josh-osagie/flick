import { z } from "zod";

export const PROTOCOL_VERSION = 1 as const;
export const MDNS_SERVICE_TYPE = "_flick._tcp.local." as const;
export const DEFAULT_LAN_PORT = 41731 as const;
export const INLINE_IMAGE_MAX_BYTES = 2 * 1024 * 1024; // 2 MB
export const MAX_INLINE_IMAGE_BYTES = INLINE_IMAGE_MAX_BYTES;
export const MAX_FILE_BYTES = 500 * 1024 * 1024; // 500 MB
export const MAX_HISTORY_ITEMS = 20;
export const ECHO_SUPPRESSION_TTL_MS = 3_000;
export const PAIRING_TOKEN_TTL_MS = 5 * 60 * 1000; // 5 minutes

export const DevicePlatformSchema = z.enum(["windows", "android", "ios", "macos"]);
export type DevicePlatform = z.infer<typeof DevicePlatformSchema>;

export const PairedPeerSchema = z.object({
  deviceId: z.string().min(1),
  deviceName: z.string().min(1),
  platform: DevicePlatformSchema,
  certFingerprint: z.string().min(16),
  lastKnownIp: z.string().optional(),
  lastKnownPort: z.number().int().positive().optional(),
  pairedAtMs: z.number().int().nonnegative(),
});
export type PairedPeer = z.infer<typeof PairedPeerSchema>;

export const QrPairingPayloadSchema = z.object({
  v: z.literal(PROTOCOL_VERSION),
  ip: z.string().min(1),
  port: z.number().int().positive(),
  deviceId: z.string().min(1),
  deviceName: z.string().min(1),
  platform: DevicePlatformSchema,
  certFingerprint: z.string().min(16),
  pairingToken: z.string().min(16),
  expiresAtMs: z.number().int().positive(),
});
export type QrPairingPayload = z.infer<typeof QrPairingPayloadSchema>;

export const PairRequestSchema = z.object({
  pairingToken: z.string().min(16),
  deviceId: z.string().min(1),
  deviceName: z.string().min(1),
  platform: DevicePlatformSchema,
  certPem: z.string().min(32),
});
export type PairRequest = z.infer<typeof PairRequestSchema>;

export const PairResponseSchema = z.object({
  deviceId: z.string().min(1),
  deviceName: z.string().min(1),
  platform: DevicePlatformSchema,
  certFingerprint: z.string().min(16),
  pairedAtMs: z.number().int().nonnegative(),
});
export type PairResponse = z.infer<typeof PairResponseSchema>;

export const ControlFrameSchema = z.discriminatedUnion("type", [
  z.object({
    type: z.literal("hello"),
    protocolVersion: z.number().int().positive(),
    deviceId: z.string(),
    deviceName: z.string(),
    platform: DevicePlatformSchema,
  }),
  z.object({
    type: z.literal("ping"),
    seq: z.number().int().nonnegative(),
    sentAtMs: z.number().int().nonnegative(),
  }),
  z.object({
    type: z.literal("pong"),
    seq: z.number().int().nonnegative(),
    sentAtMs: z.number().int().nonnegative(),
    receivedAtMs: z.number().int().nonnegative(),
  }),
  z.object({
    type: z.literal("clip_text"),
    id: z.string(),
    originDeviceId: z.string(),
    text: z.string(),
    sha256: z.string(),
    timestampMs: z.number().int().nonnegative(),
  }),
  z.object({
    type: z.literal("clip_image"),
    id: z.string(),
    originDeviceId: z.string(),
    mimeType: z.string().min(1),
    fileName: z.string().min(1).optional(),
    dataBase64: z.string(),
    sizeBytes: z.number().int().nonnegative().max(MAX_INLINE_IMAGE_BYTES),
    sha256: z.string(),
    timestampMs: z.number().int().nonnegative(),
  }),
  z.object({
    type: z.literal("clip_image_inline"),
    id: z.string(),
    originDeviceId: z.string(),
    mimeType: z.enum(["image/png", "image/jpeg", "image/webp"]),
    base64: z.string(),
    width: z.number().int().positive().optional(),
    height: z.number().int().positive().optional(),
    sha256: z.string(),
    timestampMs: z.number().int().nonnegative(),
  }),
  z.object({
    type: z.literal("file_offer"),
    id: z.string(),
    originDeviceId: z.string(),
    fileName: z.string().min(1),
    mimeType: z.string().min(1),
    sizeBytes: z.number().int().nonnegative().max(MAX_FILE_BYTES),
    sha256: z.string(),
    autoCopyToClipboard: z.boolean().default(true),
    timestampMs: z.number().int().nonnegative(),
  }),
  z.object({
    type: z.literal("file_ack"),
    id: z.string(),
    accepted: z.boolean(),
    uploadPath: z.string().optional(),
    reason: z.string().optional(),
  }),
  z.object({
    type: z.literal("transfer_progress"),
    id: z.string(),
    bytesTransferred: z.number().int().nonnegative(),
    totalBytes: z.number().int().nonnegative(),
    speedBytesPerSec: z.number().nonnegative(),
  }),
  z.object({
    type: z.literal("transfer_complete"),
    id: z.string(),
    savedPath: z.string().optional(),
    copiedToClipboard: z.boolean(),
    elapsedMs: z.number().nonnegative(),
    sha256Verified: z.boolean(),
  }),
  z.object({
    type: z.literal("transfer_failed"),
    id: z.string(),
    reason: z.string().optional(),
  }),
]);
export type ControlFrame = z.infer<typeof ControlFrameSchema>;

export interface TransferHistoryItem {
  id: string;
  direction: "incoming" | "outgoing";
  kind: "text" | "image" | "file";
  peerName: string;
  previewText?: string;
  fileName?: string;
  sizeBytes: number;
  savedPath?: string;
  elapsedMs: number;
  speedBytesPerSec?: number;
  copiedToClipboard: boolean;
  timestampMs: number;
}

export interface ActiveTransfer {
  id: string;
  direction: "incoming" | "outgoing";
  label: string;
  progress: number; // 0..1
  speedBytesPerSec: number;
  bytesTransferred: number;
  totalBytes: number;
}

export interface PeerConnectionState {
  status: "connected" | "searching" | "paused" | "unpaired";
  peer?: PairedPeer;
  latencyMs?: number;
  lanAddress?: string;
}

export interface DesktopSnapshot {
  connection: PeerConnectionState;
  paused: boolean;
  autoStart: boolean;
  saveDir: string;
  lanIp: string;
  lanPort: number;
  history: TransferHistoryItem[];
  activeTransfer?: ActiveTransfer | null;
}

/**
 * Pluggable transport seam:
 * v1 implements LanDirectTransport (mTLS WebSocket + Streaming HTTP).
 * v2 can implement WebRtcRelayTransport without touching clipboard or UI code.
 */
export interface PeerTransport {
  readonly kind: "lan-direct" | "webrtc-relay";
  connect(peer: PairedPeer): Promise<void>;
  disconnect(): Promise<void>;
  sendControl(frame: ControlFrame): Promise<void>;
  onControl(listener: (frame: ControlFrame) => void): () => void;
}

/**
 * Prevents infinite bidirectional clipboard ping-pong loops by remembering
 * recently received payload hashes for ECHO_SUPPRESSION_TTL_MS.
 */
export class EchoGuard {
  private readonly seen = new Map<string, number>();

  constructor(private readonly ttlMs: number = ECHO_SUPPRESSION_TTL_MS) {}

  markReceived(sha256: string, nowMs: number = Date.now()): void {
    this.prune(nowMs);
    this.seen.set(sha256, nowMs + this.ttlMs);
  }

  shouldSuppressOutgoing(sha256: string, nowMs: number = Date.now()): boolean {
    this.prune(nowMs);
    const expiresAt = this.seen.get(sha256);
    if (expiresAt === undefined) return false;
    return nowMs <= expiresAt;
  }

  private prune(nowMs: number): void {
    for (const [hash, exp] of this.seen.entries()) {
      if (nowMs > exp) {
        this.seen.delete(hash);
      }
    }
  }
}

export function parseControlFrame(raw: string): ControlFrame {
  const parsed: unknown = JSON.parse(raw);
  return ControlFrameSchema.parse(parsed);
}
