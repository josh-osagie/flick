/**
 * Build-time site configuration.
 *
 * `VITE_SITE_MODE=marketing` (set by `.env.marketing`, i.e. `vite build --mode marketing`)
 * produces the static marketing site: no loopback daemon calls, download CTAs instead of
 * dashboard/pairing controls. Any other value keeps the local dev / embedded flick.exe app.
 */
export const IS_MARKETING_SITE = import.meta.env.VITE_SITE_MODE === "marketing";

export const GITHUB_REPO_URL = "https://github.com/josh-osagie/flick";

function resolveSiteUrl(): string {
  const override = import.meta.env.VITE_SITE_URL?.trim();
  if (override) {
    return override.replace(/\/+$/, "");
  }
  if (typeof window !== "undefined" && window.location?.origin && window.location.origin !== "null") {
    return window.location.origin.replace(/\/+$/, "");
  }
  return GITHUB_REPO_URL;
}

/** Public site origin (derived dynamically from VITE_SITE_URL or window.location.origin). */
export const SITE_URL = resolveSiteUrl();

const DEFAULT_RELEASES_BASE_URL = `${GITHUB_REPO_URL}/releases/latest/download`;

function resolveReleasesBaseUrl(): string {
  const override = import.meta.env.VITE_RELEASES_BASE_URL?.trim();
  return (override || DEFAULT_RELEASES_BASE_URL).replace(/\/+$/, "");
}

export const RELEASES_BASE_URL = resolveReleasesBaseUrl();

/** Stable release asset names published by the release workflow. */
export const WINDOWS_INSTALLER_URL = `${RELEASES_BASE_URL}/Flick-Setup.exe`;
export const ANDROID_APK_URL = `${RELEASES_BASE_URL}/flick.apk`;

export function isAndroidBrowser(): boolean {
  return typeof navigator !== "undefined" && /android/i.test(navigator.userAgent);
}
