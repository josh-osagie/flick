import { useCallback, useEffect, useRef, useState } from "react";

export type ToastTone = "success" | "info" | "error";

export interface ToastItem {
  id: string;
  tone: ToastTone;
  message: string;
  dedupeKey: string;
}

export interface ShowToastOptions {
  tone?: ToastTone;
  message: string;
  dedupeKey?: string;
  durationMs?: number;
}

const DEFAULT_DURATION_MS = 3400;
const MAX_VISIBLE_TOASTS = 2;

export function useToasts() {
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const toastsRef = useRef<ToastItem[]>([]);
  const timersRef = useRef<Map<string, number>>(new Map());

  const clearTimer = useCallback((id: string) => {
    const timer = timersRef.current.get(id);
    if (timer !== undefined) {
      window.clearTimeout(timer);
      timersRef.current.delete(id);
    }
  }, []);

  const dismissToast = useCallback(
    (id: string) => {
      clearTimer(id);
      const next = toastsRef.current.filter((item) => item.id !== id);
      toastsRef.current = next;
      setToasts(next);
    },
    [clearTimer],
  );

  const showToast = useCallback(
    ({ tone = "info", message, dedupeKey, durationMs = DEFAULT_DURATION_MS }: ShowToastOptions) => {
      const trimmed = message.trim();
      if (!trimmed) return;

      const key = dedupeKey ?? `${tone}:${trimmed}`;
      const current = toastsRef.current;
      const existingIndex = current.findIndex((item) => item.dedupeKey === key);
      const existing = existingIndex !== -1 ? current[existingIndex] : undefined;

      let targetId: string;
      let next: ToastItem[];

      if (existing) {
        targetId = existing.id;
        clearTimer(targetId);
        next = [...current];
        next[existingIndex] = {
          ...existing,
          tone,
          message: trimmed,
        };
      } else {
        targetId = crypto.randomUUID();
        const combined: ToastItem[] = [
          ...current,
          {
            id: targetId,
            tone,
            message: trimmed,
            dedupeKey: key,
          },
        ];
        if (combined.length > MAX_VISIBLE_TOASTS) {
          const evicted = combined.slice(0, combined.length - MAX_VISIBLE_TOASTS);
          for (const item of evicted) {
            clearTimer(item.id);
          }
          next = combined.slice(combined.length - MAX_VISIBLE_TOASTS);
        } else {
          next = combined;
        }
      }

      toastsRef.current = next;
      setToasts(next);

      const timer = window.setTimeout(() => {
        timersRef.current.delete(targetId);
        const pruned = toastsRef.current.filter((item) => item.id !== targetId);
        toastsRef.current = pruned;
        setToasts(pruned);
      }, durationMs);
      timersRef.current.set(targetId, timer);
    },
    [clearTimer],
  );

  useEffect(() => {
    return () => {
      for (const timer of timersRef.current.values()) {
        window.clearTimeout(timer);
      }
      timersRef.current.clear();
    };
  }, []);

  return { toasts, showToast, dismissToast };
}
