import type { ReactNode } from "react";
import { motion } from "framer-motion";
import { BoltDoodle } from "./Doodles";
import { HorizonIllustration } from "./HorizonIllustration";

interface HeroSectionProps {
  /** Right-aligned action in the top navigation. */
  navAction: ReactNode;
  /** Primary hero call-to-action row. */
  actions: ReactNode;
}

export function HeroSection({ navAction, actions }: HeroSectionProps) {
  return (
    <section className="violet-hero-bg relative flex min-h-[88vh] flex-col justify-between overflow-hidden text-white">
      {/* Minimal Top Navigation — no device state or telemetry */}
      <header className="mx-auto flex w-full max-w-5xl items-center justify-between px-6 pt-6">
        <a
          href="/"
          onClick={(e) => {
            e.preventDefault();
            window.scrollTo({ top: 0, behavior: "smooth" });
          }}
          className="flex items-center gap-2.5 focus:outline-none"
        >
          <span className="flex h-8 w-8 items-center justify-center rounded-lg bg-white/15 ring-1 ring-white/25 backdrop-blur-sm">
            <BoltDoodle className="h-4 w-4 text-white" />
          </span>
          <span className="text-[15px] font-bold tracking-tight">Flick</span>
        </a>

        <nav className="flex items-center gap-5" aria-label="Primary">
          <a
            href="#how-it-works"
            className="hidden text-xs font-medium text-white/75 transition hover:text-white sm:inline-block"
          >
            How it works
          </a>
          {navAction}
        </nav>
      </header>

      {/* Center Minimal Hero */}
      <div className="mx-auto flex w-full max-w-2xl flex-1 flex-col items-center justify-center px-6 pt-16 pb-12 text-center">
        <motion.p
          initial={{ opacity: 0, y: 8, rotate: -2 }}
          animate={{ opacity: 1, y: 0, rotate: -1.5 }}
          transition={{ duration: 0.35, ease: [0.22, 1, 0.36, 1] }}
          className="font-hand mb-4 text-2xl font-bold tracking-wide text-white/90 sm:text-3xl"
        >
          android ↔ windows, straight over wi-fi
        </motion.p>

        <motion.h1
          initial={{ opacity: 0, y: 12 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ delay: 0.05, duration: 0.4, ease: [0.22, 1, 0.36, 1] }}
          className="text-4xl leading-[1.08] font-extrabold tracking-[-0.035em] text-white sm:text-5xl md:text-6xl"
        >
          Copy on your phone.
          <br />
          Paste on your PC.
        </motion.h1>

        <motion.p
          initial={{ opacity: 0, y: 10 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ delay: 0.1, duration: 0.4, ease: [0.22, 1, 0.36, 1] }}
          className="mt-5 max-w-lg text-sm leading-relaxed font-normal text-white/80 sm:text-base"
        >
          Instant clipboard sync and lossless file drops over your local Wi-Fi. No cloud, no
          accounts, no cables.
        </motion.p>

        {/* Minimal Pill CTAs */}
        <motion.div
          initial={{ opacity: 0, y: 10 }}
          animate={{ opacity: 1, y: 0 }}
          transition={{ delay: 0.15, duration: 0.4, ease: [0.22, 1, 0.36, 1] }}
          className="mt-9 flex flex-wrap items-center justify-center gap-3"
        >
          {actions}
        </motion.div>

        {/* Quiet Metadata */}
        <motion.p
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          transition={{ delay: 0.22, duration: 0.45 }}
          className="mt-7 flex flex-wrap items-center justify-center gap-x-2.5 gap-y-1 text-xs text-white/65"
        >
          <span>Free</span>
          <span aria-hidden="true">·</span>
          <span>No account required</span>
          <span aria-hidden="true">·</span>
          <span>Pinned mTLS</span>
        </motion.p>
      </div>

      {/* Minimalist White Single-Line Horizon Flush With Dark Band */}
      <HorizonIllustration />
    </section>
  );
}
