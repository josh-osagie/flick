import { ArrowRight } from "lucide-react";
import { FlickLogo } from "../components/FlickLogo";
import {
  DashboardNavButton,
  DownloadHeroActions,
  GithubNavLink,
  LocalHeroActions,
} from "../components/HeroActions";
import { HeroSection } from "../components/HeroSection";
import { ProximityRadar, type RadarPeer } from "../components/ProximityRadar";
import { ScrollStoryBand } from "../components/ScrollStoryBand";
import { GITHUB_REPO_URL } from "../lib/siteConfig";

const SPECIMEN_RADAR_PEERS: RadarPeer[] = [
  { id: "specimen-phone", label: "Phone A", latencyMs: 3, online: true, angleDeg: -132 },
  { id: "specimen-tablet", label: "Tablet", latencyMs: 14, online: true, angleDeg: 28 },
];

type LandingPageProps =
  | {
      /** Local dev / embedded flick.exe: daemon is reachable, show dashboard + pairing. */
      variant: "local";
      onOpenDashboard: () => void;
      onOpenPairing: () => void;
    }
  | {
      /** Static marketing site build: download CTAs only. */
      variant: "marketing";
      isAndroid: boolean;
      onOpenApkModal: () => void;
    };

export function LandingPage(props: LandingPageProps) {
  const isLocal = props.variant === "local";

  return (
    <div className="min-h-screen bg-[#141416]">
      <HeroSection
        navAction={
          isLocal ? <DashboardNavButton onOpenDashboard={props.onOpenDashboard} /> : <GithubNavLink />
        }
        actions={
          isLocal ? (
            <LocalHeroActions
              onOpenDashboard={props.onOpenDashboard}
              onOpenPairing={props.onOpenPairing}
            />
          ) : (
            <DownloadHeroActions isAndroid={props.isAndroid} onOpenApkModal={props.onOpenApkModal} />
          )
        }
      />

      <div id="how-it-works" className="scroll-mt-4">
        <ScrollStoryBand />
      </div>

      {/* Minimal LAN Proximity Radar Showcase (neutral specimen data) */}
      <section className="border-t border-white/8 bg-[#141416] px-6 py-16 text-zinc-100 sm:py-20">
        <div className="mx-auto grid w-full max-w-4xl grid-cols-1 items-center gap-8 md:grid-cols-[1fr_1.15fr]">
          <div>
            <p className="font-hand text-2xl font-bold text-[#A78BFA]">
              local proximity
            </p>
            <h2 className="mt-1 text-2xl font-bold tracking-tight text-white sm:text-3xl">
              Know how close your link is.
            </h2>
            <p className="mt-2.5 text-sm leading-relaxed text-zinc-400">
              Flick maps each paired device onto a live LAN scope by round-trip latency — inner
              ring for sub-5ms same-room Wi-Fi, outer rings as signal weakens.
            </p>

            <div className="mt-5 grid grid-cols-2 gap-2.5 font-mono text-[11px]">
              <div className="rounded-md border border-white/8 bg-[#1B1B1F] px-3 py-2">
                <span className="text-emerald-400">≤ 5ms</span>
                <p className="mt-0.5 font-sans text-xs text-zinc-400">Same-room Wi-Fi</p>
              </div>
              <div className="rounded-md border border-white/8 bg-[#1B1B1F] px-3 py-2">
                <span className="text-[#C4B5FD]">6–20ms</span>
                <p className="mt-0.5 font-sans text-xs text-zinc-400">Across the house</p>
              </div>
            </div>
          </div>

          <ProximityRadar peers={SPECIMEN_RADAR_PEERS} size="showcase" />
        </div>
      </section>

      {/* Minimal Footer */}
      <footer className="border-t border-white/8 bg-[#141416] px-6 py-8 text-zinc-400">
        <div className="mx-auto flex w-full max-w-4xl flex-wrap items-center justify-between gap-4">
          <div className="flex items-center gap-2.5 text-xs">
            <span className="flex h-6 w-6 items-center justify-center rounded-md bg-white/8 text-white">
              <FlickLogo className="h-3.5 w-3.5" />
            </span>
            <span className="font-semibold text-white">Flick</span>
            <span className="text-zinc-600">·</span>
            <span>Local LAN only · No account</span>
          </div>

          {isLocal ? (
            <button
              type="button"
              onClick={props.onOpenDashboard}
              className="inline-flex cursor-pointer items-center gap-1.5 text-xs font-semibold text-zinc-200 transition hover:text-white"
            >
              <span>Open Dashboard</span>
              <ArrowRight className="h-3.5 w-3.5 text-[#A78BFA]" />
            </button>
          ) : (
            <a
              href={`${GITHUB_REPO_URL}/releases`}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1.5 text-xs font-semibold text-zinc-200 transition hover:text-white"
            >
              <span>All releases</span>
              <ArrowRight className="h-3.5 w-3.5 text-[#A78BFA]" />
            </a>
          )}
        </div>
      </footer>
    </div>
  );
}
