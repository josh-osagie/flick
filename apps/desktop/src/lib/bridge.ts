import {
  DEFAULT_LAN_PORT,
  MAX_HISTORY_ITEMS,
  PROTOCOL_VERSION,
  type ActiveTransfer,
  type PeerConnectionState,
  type QrPairingPayload,
  type TransferHistoryItem,
} from "@flick/protocol";

export type { ActiveTransfer };

export interface DesktopSnapshot {
  connection: PeerConnectionState;
  paused: boolean;
  saveDir: string;
  lanIp: string;
  lanPort: number;
  history: TransferHistoryItem[];
  activeTransfer?: ActiveTransfer | null;
}

const FLICKD_API_BASE = "http://127.0.0.1:41732/api";

async function fetchBackend<T>(path: string, init?: RequestInit): Promise<T | null> {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 1500);
  try {
    const res = await fetch(`${FLICKD_API_BASE}${path}`, {
      ...init,
      headers: {
        "Content-Type": "application/json",
        ...(init?.headers ?? {}),
      },
      signal: controller.signal,
    });
    if (!res.ok) return null;
    if (res.status === 204) return undefined as T;
    return (await res.json()) as T;
  } catch {
    return null;
  } finally {
    clearTimeout(timeout);
  }
}

function normalizeSnapshot(snapshot: DesktopSnapshot): DesktopSnapshot {
  return {
    ...snapshot,
    history: snapshot.history.slice(0, MAX_HISTORY_ITEMS),
  };
}

export async function getDesktopSnapshot(): Promise<DesktopSnapshot> {
  const live = await fetchBackend<DesktopSnapshot>("/snapshot");
  if (live) {
    return normalizeSnapshot(live);
  }
  return {
    connection: {
      status: "unpaired",
      lanAddress: `127.0.0.1:${DEFAULT_LAN_PORT}`,
    },
    paused: false,
    saveDir: "",
    lanIp: "127.0.0.1",
    lanPort: DEFAULT_LAN_PORT,
    history: [],
  };
}

export function subscribeDesktopSnapshots(
  onSnapshot: (snapshot: DesktopSnapshot) => void,
): () => void {
  if (typeof EventSource === "undefined") {
    return () => {};
  }

  const source = new EventSource(`${FLICKD_API_BASE}/events`);
  const handleSnapshot = (event: MessageEvent<string>) => {
    try {
      const parsed = JSON.parse(event.data) as DesktopSnapshot;
      onSnapshot(normalizeSnapshot(parsed));
    } catch {
      // Ignore malformed SSE frames.
    }
  };

  source.addEventListener("snapshot", handleSnapshot as EventListener);
  return () => {
    source.removeEventListener("snapshot", handleSnapshot as EventListener);
    source.close();
  };
}

export async function getPairingQrPayload(): Promise<QrPairingPayload> {
  const live = await fetchBackend<QrPairingPayload>("/pairing-qr", { method: "POST" });
  if (live) {
    return live;
  }
  return {
    v: PROTOCOL_VERSION,
    ip: "192.168.1.42",
    port: DEFAULT_LAN_PORT,
    deviceId: "win-desktop-01",
    deviceName: "Joshua-PC",
    platform: "windows",
    certFingerprint: "ed25519:3f12:8c4a:09ef:61d2",
    pairingToken: crypto.randomUUID().replaceAll("-", ""),
    expiresAtMs: Date.now() + 5 * 60_000,
  };
}

export async function setSyncPaused(paused: boolean): Promise<void> {
  await fetchBackend<void>("/pause", {
    method: "POST",
    body: JSON.stringify({ paused }),
  });
}

export async function unpairDesktopPeer(): Promise<void> {
  await fetchBackend<void>("/unpair", {
    method: "POST",
  });
}

export async function sendClipboardText(text: string): Promise<TransferHistoryItem> {
  const live = await fetchBackend<TransferHistoryItem>("/send-text", {
    method: "POST",
    body: JSON.stringify({ text }),
  });
  if (live) {
    return live;
  }
  return {
    id: crypto.randomUUID(),
    direction: "outgoing",
    kind: "text",
    peerName: "Android",
    previewText: text,
    sizeBytes: new TextEncoder().encode(text).length,
    elapsedMs: 4 + Math.floor(Math.random() * 5),
    copiedToClipboard: true,
    timestampMs: Date.now(),
  };
}

export interface StagedFileResponse {
  id: string;
  fileName: string;
  mimeType: string;
  sizeBytes: number;
  sha256: string;
}

export async function sendFileToPeer(file: File): Promise<StagedFileResponse | null> {
  try {
    const params = new URLSearchParams({
      fileName: file.name,
      mimeType: file.type || "application/octet-stream",
    });
    const res = await fetch(`${FLICKD_API_BASE}/send-file?${params.toString()}`, {
      method: "POST",
      headers: {
        "Content-Type": "application/octet-stream",
      },
      body: file,
    });
    if (!res.ok) return null;
    return (await res.json()) as StagedFileResponse;
  } catch {
    return null;
  }
}

export async function copyHistoryItem(item: TransferHistoryItem): Promise<void> {
  await fetchBackend<void>("/copy", {
    method: "POST",
    body: JSON.stringify({ id: item.id }),
  });
  if (item.previewText && navigator.clipboard) {
    await navigator.clipboard.writeText(item.previewText);
  }
}
