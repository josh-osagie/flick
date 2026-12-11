import { useState } from "react";
import { AnimatePresence, MotionConfig } from "framer-motion";
import { ApkDownloadModal } from "./components/ApkDownloadModal";
import { isAndroidBrowser } from "./lib/siteConfig";
import { LandingPage } from "./pages/LandingPage";

/**
 * Static marketing site shell. Deliberately imports nothing from `lib/bridge` so the marketing
 * bundle never talks to the loopback daemon; every path renders the landing page.
 */
export function MarketingApp() {
  const [isAndroid] = useState(isAndroidBrowser);
  const [showApkModal, setShowApkModal] = useState(false);

  return (
    <MotionConfig reducedMotion="user">
      <div className="relative min-h-screen">
        <LandingPage
          variant="marketing"
          isAndroid={isAndroid}
          onOpenApkModal={() => setShowApkModal(true)}
        />

        <AnimatePresence>
          {showApkModal && <ApkDownloadModal onClose={() => setShowApkModal(false)} />}
        </AnimatePresence>
      </div>
    </MotionConfig>
  );
}
