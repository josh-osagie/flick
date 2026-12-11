import { ArrowRight } from "lucide-react";
import { BoltDoodle } from "../components/Doodles";
import {
  DashboardNavButton,
  DownloadHeroActions,
  GithubNavLink,
  LocalHeroActions,
} from "../components/HeroActions";
import { HeroSection } from "../components/HeroSection";
import { ScrollStoryBand } from "../components/ScrollStoryBand";
import { GITHUB_REPO_URL } from "../lib/siteConfig";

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

      {/* Minimal Footer */}
      <footer className="border-t border-white/8 bg-[#141416] px-6 py-8 text-zinc-400">
        <div className="mx-auto flex w-full max-w-4xl flex-wrap items-center justify-between gap-4">
          <div className="flex items-center gap-2.5 text-xs">
            <span className="flex h-6 w-6 items-center justify-center rounded-md bg-white/8 text-white">
              <BoltDoodle className="h-3.5 w-3.5" />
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
