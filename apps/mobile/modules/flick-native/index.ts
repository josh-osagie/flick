import { requireOptionalNativeModule } from "expo";
import { PairedPeerSchema, type PairedPeer } from "@flick/protocol";

export interface PairWithQrResult {
  deviceId: string;
  deviceName: string;
  host: string;
  port: number;
  certFingerprint: string;
}

export interface DetectedPreviousPeer {
  deviceId: string;
  deviceName: string;
  ip: string;
  port: number;
  certFingerprint: string;
}

export type SessionConnectionStatus =
  | "connected"
  | "searching"
  | "paused"
  | "disconnected"
  | "unpaired";

export interface SessionStatus {
  status: SessionConnectionStatus;
  latencyMs?: number;
  host?: string;
  peerName?: string;
  lastError?: string;
}

export interface MobileTransferHistoryItem {
  id: string;
  direction: "incoming" | "outgoing";
  kind: "text" | "image" | "file";
  peerName: string;
  previewText?: string;
  fileName?: string;
  sizeBytes: number;
  elapsedMs: number;
  timestampMs: number;
}

interface FlickNativeModuleSpec {
  pairWithQrJson(qrJson: string, deviceName: string): Promise<PairWithQrResult>;
  getPairedPeer(): Promise<unknown | null>;
  writeClipboardText(text: string): Promise<void>;
  connectToPairedPeer(): Promise<void>;
  disconnectPeer(): Promise<void>;
  startBackgroundService(): Promise<void>;
  stopBackgroundService(): Promise<void>;
  unpairPeer(): Promise<void>;
  detectPreviouslyPairedPeers(): Promise<DetectedPreviousPeer[]>;
  forgetPreviousPeer(deviceId: string): Promise<void>;
  isAutoSyncEnabled(): Promise<boolean>;
  openAccessibilitySettings(): Promise<void>;
  sendClipboardText(text: string): Promise<boolean>;
  setPaused(paused: boolean): Promise<void>;
  getSessionStatus(): Promise<SessionStatus>;
  getTransferHistory(): Promise<MobileTransferHistoryItem[]>;
  clearTransferHistory(): Promise<void>;
  rebeamHistoryText(text: string): Promise<boolean>;
}

const nativeModule = requireOptionalNativeModule<FlickNativeModuleSpec>("FlickNative");

function getNativeModuleOrThrow(): FlickNativeModuleSpec {
  if (!nativeModule) {
    throw new Error(
      "FlickNative module is unavailable. Build and install the Android APK via EAS or `expo run:android` (Expo Go does not include custom native modules).",
    );
  }
  return nativeModule;
}

export function isFlickNativeAvailable(): boolean {
  return nativeModule !== null;
}

export async function pairWithQrJson(
  qrJson: string,
  deviceName: string,
): Promise<PairWithQrResult> {
  return getNativeModuleOrThrow().pairWithQrJson(qrJson, deviceName);
}

export async function getPairedPeer(): Promise<PairedPeer | null> {
  if (!nativeModule) {
    return null;
  }
  const raw = await nativeModule.getPairedPeer();
  if (raw === null || raw === undefined) {
    return null;
  }
  return PairedPeerSchema.parse(raw);
}

export async function writeClipboardText(text: string): Promise<void> {
  return getNativeModuleOrThrow().writeClipboardText(text);
}

export async function connectToPairedPeer(): Promise<void> {
  return getNativeModuleOrThrow().connectToPairedPeer();
}

export async function disconnectPeer(): Promise<void> {
  return getNativeModuleOrThrow().disconnectPeer();
}

export async function startBackgroundService(): Promise<void> {
  if (!nativeModule) {
    return;
  }
  return nativeModule.startBackgroundService();
}

export async function stopBackgroundService(): Promise<void> {
  if (!nativeModule) {
    return;
  }
  return nativeModule.stopBackgroundService();
}

export async function unpairPeer(): Promise<void> {
  return getNativeModuleOrThrow().unpairPeer();
}

export async function detectPreviouslyPairedPeers(): Promise<DetectedPreviousPeer[]> {
  if (!nativeModule) {
    return [];
  }
  return nativeModule.detectPreviouslyPairedPeers();
}

export async function forgetPreviousPeer(deviceId: string): Promise<void> {
  if (!nativeModule) {
    return;
  }
  return nativeModule.forgetPreviousPeer(deviceId);
}

export async function isAutoSyncEnabled(): Promise<boolean> {
  if (!nativeModule) {
    return false;
  }
  return nativeModule.isAutoSyncEnabled();
}

export async function openAccessibilitySettings(): Promise<void> {
  return getNativeModuleOrThrow().openAccessibilitySettings();
}

export async function sendClipboardText(text: string): Promise<boolean> {
  return getNativeModuleOrThrow().sendClipboardText(text);
}

export async function setPaused(paused: boolean): Promise<void> {
  return getNativeModuleOrThrow().setPaused(paused);
}

export async function getSessionStatus(): Promise<SessionStatus> {
  if (!nativeModule) {
    return { status: "unpaired" };
  }
  return nativeModule.getSessionStatus();
}

export async function getTransferHistory(): Promise<MobileTransferHistoryItem[]> {
  if (!nativeModule) {
    return [];
  }
  return nativeModule.getTransferHistory();
}

export async function clearTransferHistory(): Promise<void> {
  if (!nativeModule) {
    return;
  }
  return nativeModule.clearTransferHistory();
}

export async function rebeamHistoryText(text: string): Promise<boolean> {
  return getNativeModuleOrThrow().rebeamHistoryText(text);
}
