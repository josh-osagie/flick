const MAX_ANDROID_VERSION_CODE = 2100000000;

function resolveVersionName(fallback) {
  const raw = process.env.FLICK_VERSION_NAME?.trim();
  if (!raw) {
    return fallback;
  }
  const normalized = raw.replace(/^v(?=\d)/i, "");
  if (!/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/.test(normalized)) {
    throw new Error(
      `Invalid FLICK_VERSION_NAME "${raw}". Expected a semantic version like "0.2.0" or "v0.2.0".`
    );
  }
  return normalized;
}

function resolveVersionCode(fallback) {
  const raw = process.env.FLICK_VERSION_CODE?.trim();
  if (!raw) {
    return fallback;
  }
  if (!/^\d+$/.test(raw)) {
    throw new Error(
      `Invalid FLICK_VERSION_CODE "${raw}". Expected a positive integer (1..${MAX_ANDROID_VERSION_CODE}).`
    );
  }
  const parsed = Number.parseInt(raw, 10);
  if (!Number.isSafeInteger(parsed) || parsed < 1 || parsed > MAX_ANDROID_VERSION_CODE) {
    throw new Error(
      `Invalid FLICK_VERSION_CODE "${raw}". Must be between 1 and ${MAX_ANDROID_VERSION_CODE}.`
    );
  }
  return parsed;
}

/**
 * Dynamic Expo config layered on top of app.json.
 * Supports overriding version metadata via FLICK_VERSION_NAME and FLICK_VERSION_CODE.
 *
 * @param {{ config: import("expo/config").ExpoConfig }} ctx
 * @returns {import("expo/config").ExpoConfig}
 */
module.exports = ({ config }) => {
  const version = resolveVersionName(config.version ?? "0.1.0");
  const versionCode = resolveVersionCode(config.android?.versionCode ?? 1);

  return {
    ...config,
    version,
    android: {
      ...config.android,
      versionCode,
    },
  };
};
