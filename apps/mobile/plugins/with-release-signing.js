const { withAppBuildGradle } = require("expo/config-plugins");

const SIGNING_MARKER = "// @flick/release-signing";
const DEBUG_SUFFIX_MARKER = "// @flick/debug-app-id-suffix";

const SIGNING_HELPERS_BLOCK = `${SIGNING_MARKER}
def flickSigningValue = { String key ->
    def prop = findProperty(key)
    def val = prop != null ? prop.toString() : System.getenv(key)
    return val != null ? val.trim() : ""
}
def flickStoreFilePath = flickSigningValue('FLICK_UPLOAD_STORE_FILE')
def flickStorePassword = flickSigningValue('FLICK_UPLOAD_STORE_PASSWORD')
def flickKeyAlias = flickSigningValue('FLICK_UPLOAD_KEY_ALIAS')
def flickKeyPassword = flickSigningValue('FLICK_UPLOAD_KEY_PASSWORD')

`;

const RELEASE_SIGNING_CONFIG_BLOCK = `        release {
            if (flickStoreFilePath) {
                storeFile file(flickStoreFilePath)
            }
            if (flickStorePassword) {
                storePassword flickStorePassword
            }
            if (flickKeyAlias) {
                keyAlias flickKeyAlias
            }
            if (flickKeyPassword) {
                keyPassword flickKeyPassword
            }
        }
`;

const RELEASE_SIGNING_GUARD_BLOCK = `
${SIGNING_MARKER}-guard
gradle.taskGraph.whenReady { taskGraph ->
    def isReleaseBuild = taskGraph.allTasks.any { task ->
        task.project == project && task.name.toLowerCase().contains("release")
    }
    if (isReleaseBuild) {
        def missing = []
        if (!flickStoreFilePath) missing << 'FLICK_UPLOAD_STORE_FILE'
        if (!flickStorePassword) missing << 'FLICK_UPLOAD_STORE_PASSWORD'
        if (!flickKeyAlias) missing << 'FLICK_UPLOAD_KEY_ALIAS'
        if (!flickKeyPassword) missing << 'FLICK_UPLOAD_KEY_PASSWORD'
        if (!missing.isEmpty()) {
            throw new GradleException(
                "Missing Android release signing configuration: \${missing.join(', ')}. " +
                "Provide these via environment variables or Gradle properties. See docs/release/android-signing.md."
            )
        }
        def resolvedStoreFile = file(flickStoreFilePath)
        if (!resolvedStoreFile.exists()) {
            throw new GradleException(
                "Android release keystore file not found at '\${resolvedStoreFile.absolutePath}' (from FLICK_UPLOAD_STORE_FILE)."
            )
        }
    }
}
`;

/**
 * Pure transform that injects Flick's release signingConfig and fail-fast
 * task-graph guard into Android's app/build.gradle without affecting debug builds.
 *
 * @param {string} contents
 * @returns {string}
 */
function applyReleaseSigning(contents) {
  if (contents.includes(SIGNING_MARKER)) {
    return contents;
  }

  let updated = contents;

  const androidBlockMatch = updated.match(/^android\s*\{/m);
  if (!androidBlockMatch) {
    throw new Error(
      "[with-release-signing] Could not find `android {` block in android/app/build.gradle"
    );
  }
  updated = updated.replace(
    /^android\s*\{/m,
    `${SIGNING_HELPERS_BLOCK}android {`
  );

  const signingDebugBlockRegex =
    /(signingConfigs\s*\{[\s\S]*?debug\s*\{[\s\S]*?\n\s*\}\r?\n)/;
  if (!signingDebugBlockRegex.test(updated)) {
    throw new Error(
      "[with-release-signing] Could not find `signingConfigs { debug { ... } }` block in android/app/build.gradle"
    );
  }
  updated = updated.replace(
    signingDebugBlockRegex,
    `$1${RELEASE_SIGNING_CONFIG_BLOCK}`
  );

  const releaseSigningConfigRegex =
    /(buildTypes\s*\{[\s\S]*?release\s*\{[\s\S]*?)signingConfig\s+signingConfigs\.debug/;
  if (!releaseSigningConfigRegex.test(updated)) {
    throw new Error(
      "[with-release-signing] Could not find `signingConfig signingConfigs.debug` inside `buildTypes.release` in android/app/build.gradle"
    );
  }
  updated = updated.replace(
    releaseSigningConfigRegex,
    "$1signingConfig signingConfigs.release"
  );

  if (!updated.includes(DEBUG_SUFFIX_MARKER)) {
    const debugBuildTypeRegex = /(buildTypes\s*\{[\s\S]*?debug\s*\{)/;
    if (!debugBuildTypeRegex.test(updated)) {
      throw new Error(
        "[with-release-signing] Could not find `buildTypes { debug {` block in android/app/build.gradle"
      );
    }
    updated = updated.replace(
      debugBuildTypeRegex,
      `$1\n            ${DEBUG_SUFFIX_MARKER}\n            applicationIdSuffix ".dev"`
    );
  }

  updated = `${updated.trimEnd()}\n${RELEASE_SIGNING_GUARD_BLOCK}`;

  return updated;
}

/**
 * Expo config plugin that configures Android release signing via env/Gradle properties.
 *
 * @param {import("expo/config").ExpoConfig} config
 */
function withReleaseSigning(config) {
  return withAppBuildGradle(config, (mod) => {
    if (mod.modResults.language !== "groovy") {
      throw new Error(
        `[with-release-signing] Expected Groovy build.gradle, received "${mod.modResults.language}"`
      );
    }
    mod.modResults.contents = applyReleaseSigning(mod.modResults.contents);
    return mod;
  });
}

withReleaseSigning.applyReleaseSigning = applyReleaseSigning;

module.exports = withReleaseSigning;
