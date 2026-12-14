import {
  DEFAULT_LAN_PORT,
  MAX_HISTORY_ITEMS,
  type ActiveTransfer,
  type DesktopSnapshot,
  type QrPairingPayload,
  type TransferHistoryItem,
} from "@flick/protocol";

export type { ActiveTransfer, DesktopSnapshot };

const DEV_FLICKD_API_BASE = "http://127.0.0.1:41732/api";

function resolveFlickdApiBase(): string {
  if (typeof window !== "undefined" && !import.meta.env.DEV) {
    return "/api";
  }
  return DEV_FLICKD_API_BASE;
}

const FLICKD_API_BASE = resolveFlickdApiBase();

async function fetchBackend<T>(path: string, init?: RequestInit): Promise<T | null> {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 1500);
  try {
    const res = await fetch(`${FLICKD_API_BASE}${path}`, {
      ...init,
      headers: {
        "Content-Type": "application/json",
        "X-Flick-Client": "1",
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
    autoStart: Boolean(snapshot.autoStart),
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
    autoStart: false,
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

export async function getPairingQrPayload(): Promise<QrPairingPayload | null> {
  return fetchBackend<QrPairingPayload>("/pairing-qr", { method: "POST" });
}

export async function setSyncPaused(paused: boolean): Promise<void> {
  await fetchBackend<void>("/pause", {
    method: "POST",
    body: JSON.stringify({ paused }),
  });
}

export async function setAutoStart(enabled: boolean): Promise<ActionResult> {
  return postHistoryAction("/autostart", { enabled });
}

export async function unpairDesktopPeer(): Promise<void> {
  await fetchBackend<void>("/unpair", {
    method: "POST",
  });
}

export type SendTextResult =
  | { ok: true; item: TransferHistoryItem }
  | { ok: false; error: string };

export async function sendClipboardText(text: string): Promise<SendTextResult> {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 3000);
  try {
    const res = await fetch(`${FLICKD_API_BASE}/send-text`, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Flick-Client": "1",
      },
      body: JSON.stringify({ text }),
      signal: controller.signal,
    });
    if (res.ok) {
      const item = (await res.json()) as TransferHistoryItem;
      return { ok: true, item };
    }
    let message = `Request failed (${res.status})`;
    try {
      const data = (await res.json()) as { error?: string };
      if (data.error) {
        message = data.error;
      }
    } catch {
      // Ignore JSON parse errors on error response.
    }
    return { ok: false, error: message };
  } catch {
    return { ok: false, error: "Could not reach Flick desktop service" };
  } finally {
    clearTimeout(timeout);
  }
}

export interface StagedFileResponse {
  id: string;
  fileName: string;
  mimeType: string;
  sizeBytes: number;
  sha256: string;
}

export async function sendFileToPeer(
  file: File,
  signal?: AbortSignal,
): Promise<StagedFileResponse | null> {
  try {
    const params = new URLSearchParams({
      fileName: file.name,
      mimeType: file.type || "application/octet-stream",
    });
    const res = await fetch(`${FLICKD_API_BASE}/send-file?${params.toString()}`, {
      method: "POST",
      headers: {
        "Content-Type": "application/octet-stream",
        "X-Flick-Client": "1",
      },
      body: file,
      signal,
    });
    if (!res.ok) return null;
    return (await res.json()) as StagedFileResponse;
  } catch {
    return null;
  }
}

export async function cancelActiveTransfer(id: string): Promise<ActionResult> {
  return postHistoryAction("/transfers/cancel", { id });
}

export interface ActionResult {
  ok: boolean;
  error?: string;
}

async function postHistoryAction(path: string, body?: Record<string, unknown>, method: "POST" | "DELETE" = "POST"): Promise<ActionResult> {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 3000);
  try {
    const res = await fetch(`${FLICKD_API_BASE}${path}`, {
      method,
      headers: {
        "Content-Type": "application/json",
        "X-Flick-Client": "1",
      },
      body: body ? JSON.stringify(body) : undefined,
      signal: controller.signal,
    });
    if (res.ok) {
      return { ok: true };
    }
    let message = `Request failed (${res.status})`;
    try {
      const data = (await res.json()) as { error?: string };
      if (data.error) {
        message = data.error;
      }
    } catch {
      // Ignore JSON parse errors on error response.
    }
    return { ok: false, error: message };
  } catch {
    return { ok: false, error: "Could not reach Flick desktop service" };
  } finally {
    clearTimeout(timeout);
  }
}

export async function copyHistoryItem(item: TransferHistoryItem): Promise<ActionResult> {
  const result = await postHistoryAction("/copy", { id: item.id });
  if (result.ok && item.previewText && navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(item.previewText);
    } catch {
      // Native backend already wrote to OS clipboard.
    }
  }
  return result;
}

export async function revealHistoryItem(id: string): Promise<ActionResult> {
  return postHistoryAction("/reveal", { id });
}

export async function openHistoryFile(id: string): Promise<ActionResult> {
  return postHistoryAction("/open-file", { id });
}

export async function rebeamHistoryItem(id: string): Promise<ActionResult> {
  return postHistoryAction("/rebeam", { id });
}

export async function clearTransferHistory(): Promise<ActionResult> {
  return postHistoryAction("/history", undefined, "DELETE");
}
