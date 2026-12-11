import { ArrowRight, Download, Github, QrCode, Smartphone } from "lucide-react";
import { ANDROID_APK_URL, GITHUB_REPO_URL, WINDOWS_INSTALLER_URL } from "../lib/siteConfig";

const primaryPillClass =
  "inline-flex cursor-pointer items-center gap-2 rounded-full bg-white px-6 py-2.5 text-sm font-semibold text-[#141416] shadow-[0_10px_28px_rgba(20,20,22,0.18)] transition hover:-translate-y-0.5 hover:bg-violet-50 active:translate-y-0 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-white";

const secondaryPillClass =
  "inline-flex cursor-pointer items-center gap-2 rounded-full border border-white/35 bg-white/5 px-5 py-2.5 text-sm font-medium text-white transition hover:-translate-y-0.5 hover:border-white/65 hover:bg-white/15 active:translate-y-0 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-white";

const navPillClass =
  "inline-flex cursor-pointer items-center gap-1.5 rounded-full border border-white/25 bg-white/10 px-4 py-1.5 text-xs font-semibold text-white transition hover:bg-white/20 active:scale-[0.98] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-white";

/* ── Local (dev / embedded flick.exe) ─────────────────────────────── */

export function DashboardNavButton({ onOpenDashboard }: { onOpenDashboard: () => void }) {
  return (
    <button type="button" onClick={onOpenDashboard} className={navPillClass}>
      <span>Open Dashboard</span>
      <ArrowRight className="h-3.5 w-3.5" />
    </button>
  );
}

interface LocalHeroActionsProps {
  onOpenDashboard: () => void;
  onOpenPairing: () => void;
}

export function LocalHeroActions({ onOpenDashboard, onOpenPairing }: LocalHeroActionsProps) {
  return (
    <>
      <button type="button" onClick={onOpenDashboard} className={primaryPillClass}>
        <span>Open Dashboard</span>
        <ArrowRight className="h-4 w-4 text-[#7C3AED]" />
      </button>

      <button type="button" onClick={onOpenPairing} className={secondaryPillClass}>
        <QrCode className="h-4 w-4" />
        <span>Pair Android</span>
      </button>
    </>
  );
}

/* ── Marketing site ────────────────────────────────────────────────── */

export function GithubNavLink() {
  return (
    <a href={GITHUB_REPO_URL} target="_blank" rel="noreferrer" className={navPillClass}>
      <Github className="h-3.5 w-3.5" />
      <span>GitHub</span>
    </a>
  );
}

interface DownloadHeroActionsProps {
  /** On Android the APK link downloads directly; elsewhere this opens the QR modal. */
  isAndroid: boolean;
  onOpenApkModal: () => void;
}

export function DownloadHeroActions({ isAndroid, onOpenApkModal }: DownloadHeroActionsProps) {
  return (
    <>
      <a href={WINDOWS_INSTALLER_URL} className={primaryPillClass}>
        <Download className="h-4 w-4 text-[#7C3AED]" />
        <span>Download for Windows</span>
      </a>

      {isAndroid ? (
        <a href={ANDROID_APK_URL} className={secondaryPillClass}>
          <Smartphone className="h-4 w-4" />
          <span>Get Android APK</span>
        </a>
      ) : (
        <button
          type="button"
          onClick={onOpenApkModal}
          aria-haspopup="dialog"
          className={secondaryPillClass}
        >
          <Smartphone className="h-4 w-4" />
          <span>Get Android APK</span>
        </button>
      )}
    </>
  );
}
