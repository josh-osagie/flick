interface FlickLogoProps {
  className?: string;
}

/**
 * 24x24 optical-grid brand mark depicting fast bidirectional LAN transfer:
 * two local endpoint nodes launching opposing high-speed directional beams.
 */
export function FlickLogo({ className = "h-5 w-5" }: FlickLogoProps) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      className={className}
      aria-hidden="true"
    >
      {/* Top beam: Left node -> Right */}
      <circle cx="4" cy="8" r="1.6" fill="currentColor" />
      <path
        d="M8 8H19.5M15.5 4L19.5 8L15.5 12"
        stroke="currentColor"
        strokeWidth="2.1"
        strokeLinecap="round"
        strokeLinejoin="round"
      />

      {/* Bottom beam: Right node -> Left */}
      <circle cx="20" cy="16" r="1.6" fill="currentColor" />
      <path
        d="M16 16H4.5M8.5 12L4.5 16L8.5 20"
        stroke="currentColor"
        strokeWidth="2.1"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}
