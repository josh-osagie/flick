export const palette = {
  light: {
    paper: "#FAF9F5",
    surface: "#FFFFFF",
    surfaceAlt: "#F3F1EA",
    ink: "#1C1917",
    inkMuted: "#78716C",
    stroke: "#292524",
    strokeSoft: "#D6D3CB",
    accent: "#F97316",
    accentSoft: "#FFEDD5",
    mint: "#10B981",
    mintSoft: "#D1FAE5",
    cobalt: "#2563EB",
    amber: "#F59E0B",
  },
  dark: {
    paper: "#141416",
    surface: "#1C1C20",
    surfaceAlt: "#242429",
    ink: "#F4F4F5",
    inkMuted: "#A1A1AA",
    stroke: "#E4E4E7",
    strokeSoft: "#3F3F46",
    accent: "#FB923C",
    accentSoft: "#431407",
    mint: "#34D399",
    mintSoft: "#064E3B",
    cobalt: "#60A5FA",
    amber: "#FBBF24",
  },
} as const;

export const springs = {
  snappy: { stiffness: 460, damping: 32, mass: 0.8 },
  playful: { stiffness: 380, damping: 24, mass: 0.9 },
  pillMorph: { stiffness: 520, damping: 36, mass: 0.7 },
} as const;

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const units = ["KB", "MB", "GB"];
  let value = bytes / 1024;
  let unitIdx = 0;
  while (value >= 1024 && unitIdx < units.length - 1) {
    value /= 1024;
    unitIdx++;
  }
  return `${value >= 100 ? value.toFixed(0) : value.toFixed(1)} ${units[unitIdx]}`;
}

export function formatSpeed(bytesPerSec: number): string {
  return `${formatBytes(bytesPerSec)}/s`;
}

export function formatDurationMs(ms: number): string {
  if (ms < 1000) return `${Math.max(1, Math.round(ms))}ms`;
  return `${(ms / 1000).toFixed(2)}s`;
}

export interface QuipInput {
  direction: "incoming" | "outgoing";
  kind: "text" | "image" | "file";
  peerName: string;
  fileName?: string;
  sizeBytes: number;
  elapsedMs: number;
}

export function getTransferQuip(input: QuipInput): string {
  const time = formatDurationMs(input.elapsedMs);
  if (input.direction === "incoming") {
    if (input.kind === "text") {
      return `snatched text from ${input.peerName} in ${time} · Ctrl+V ready`;
    }
    if (input.kind === "image") {
      return `caught a snapshot from ${input.peerName} in ${time} · Ctrl+V ready`;
    }
    return `landed ${input.fileName ?? "file"} (${formatBytes(input.sizeBytes)}) in ${time}`;
  }

  if (input.kind === "text") {
    return `flicked text to ${input.peerName} in ${time}`;
  }
  if (input.kind === "image") {
    return `beamed image to ${input.peerName} in ${time}`;
  }
  return `tossed ${input.fileName ?? "file"} (${formatBytes(input.sizeBytes)}) in ${time}`;
}

/**
 * Hand-drawn sketchy SVG path strings (24x24 & 32x32 viewBoxes)
 * shared between Desktop React and Mobile React Native.
 */
export const doodlePaths = {
  paperPlane: "M3 11.5L21 3.5L14.2 21L10.8 13.7L3 11.5ZM10.8 13.7L20.5 4",
  bolt: "M13.5 2.5L4.5 13.5H11.5L10.2 21.5L19.5 10.2H12.5L13.5 2.5Z",
  magnet: "M6 4V12C6 15.5 8.7 18.5 12 18.5C15.3 18.5 18 15.5 18 12V4M6 8.5H9.5M14.5 8.5H18",
  squiggleProgress:
    "M2 6C8 2 14 10 20 6C26 2 32 10 38 6C44 2 50 10 56 6C62 2 68 10 74 6C80 2 86 10 92 6",
  sleepZ: "M5 7H11L5 14H11M14 4H19L14 10H19",
  sparkle: "M12 2L14 9L21 11L14 13L12 20L10 13L3 11L10 9L12 2Z",
} as const;
