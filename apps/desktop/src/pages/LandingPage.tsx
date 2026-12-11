import { ArrowRight } from "lucide-react";
import { BoltDoodle } from "../components/Doodles";
import { HeroSection } from "../components/HeroSection";
import { ScrollStoryBand } from "../components/ScrollStoryBand";

interface LandingPageProps {
  onOpenDashboard: () => void;
  onOpenPairing: () => void;
}

export function LandingPage({ onOpenDashboard, onOpenPairing }: LandingPageProps) {
  return (
    <div className="min-h-screen bg-[#141416]">
      <HeroSection onOpenDashboard={onOpenDashboard} onOpenPairing={onOpenPairing} />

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

          <button
            type="button"
            onClick={onOpenDashboard}
            className="inline-flex cursor-pointer items-center gap-1.5 text-xs font-semibold text-zinc-200 transition hover:text-white"
          >
            <span>Open Dashboard</span>
            <ArrowRight className="h-3.5 w-3.5 text-[#A78BFA]" />
          </button>
        </div>
      </footer>
    </div>
  );
}
