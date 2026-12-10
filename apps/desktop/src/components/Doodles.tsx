import { doodlePaths } from "@flick/ui-kit";

interface IconProps {
  className?: string;
}

export function PaperPlaneDoodle({ className = "w-5 h-5" }: IconProps) {
  return (
    <svg viewBox="0 0 24 24" fill="none" className={className} aria-hidden="true">
      <path
        d={doodlePaths.paperPlane}
        stroke="currentColor"
        strokeWidth="1.9"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

export function BoltDoodle({ className = "w-5 h-5" }: IconProps) {
  return (
    <svg viewBox="0 0 24 24" fill="none" className={className} aria-hidden="true">
      <path
        d={doodlePaths.bolt}
        stroke="currentColor"
        strokeWidth="1.9"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

export function MagnetDoodle({ className = "w-5 h-5" }: IconProps) {
  return (
    <svg viewBox="0 0 24 24" fill="none" className={className} aria-hidden="true">
      <path
        d={doodlePaths.magnet}
        stroke="currentColor"
        strokeWidth="1.9"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

export function SquiggleProgress({ progress }: { progress: number }) {
  const clamped = Math.max(0.05, Math.min(1, progress));
  return (
    <svg viewBox="0 0 96 12" fill="none" className="h-3 w-24" aria-hidden="true">
      <path
        d={doodlePaths.squiggleProgress}
        stroke="currentColor"
        strokeOpacity="0.22"
        strokeWidth="2.4"
        strokeLinecap="round"
      />
      <path
        d={doodlePaths.squiggleProgress}
        stroke="#A78BFA"
        strokeWidth="2.6"
        strokeLinecap="round"
        strokeDasharray="120"
        strokeDashoffset={120 - clamped * 120}
        style={{ transition: "stroke-dashoffset 80ms linear" }}
      />
    </svg>
  );
}

export function SparkleDoodle({ className = "w-4 h-4" }: IconProps) {
  return (
    <svg viewBox="0 0 24 24" fill="none" className={className} aria-hidden="true">
      <path
        d={doodlePaths.sparkle}
        stroke="currentColor"
        strokeWidth="1.8"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}
