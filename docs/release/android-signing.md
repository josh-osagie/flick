# Android Release APK Signing

Flick signs release APKs (`flick.apk`) with a persistent production keystore so users installing newer GitHub Releases can upgrade in-place without uninstalling or losing their pinned mTLS pairing.

Debug builds (`assembleDebug` / `expo run:android`) continue using Android's local debug keystore and do **not** require release signing secrets.

## 1. Generate the keystore (one-time)

Run outside the repository (never commit the `.keystore` file):

```bash
keytool -genkeypair -v \
  -storetype PKCS12 \
  -keystore flick-release.keystore \
  -alias flick-upload \
  -keyalg RSA \
  -keysize 4096 \
  -validity 10000
```

Back up `flick-release.keystore` and its passwords in a password manager. Losing this key permanently prevents in-place upgrades for existing installs.

## 2. Base64-encode the keystore

**PowerShell (Windows):**

```powershell
[Convert]::ToBase64String([IO.File]::ReadAllBytes("flick-release.keystore")) | Set-Clipboard
```

**macOS / Linux:**

```bash
base64 -w 0 flick-release.keystore
```

## 3. Configure GitHub Actions secrets

Add these repository secrets under **Settings → Secrets and variables → Actions**:

| GitHub Secret | Purpose | Maps to Gradle / Env var |
| --- | --- | --- |
| `ANDROID_KEYSTORE_BASE64` | Base64-encoded `flick-release.keystore` | Decoded to `FLICK_UPLOAD_STORE_FILE` |
| `ANDROID_KEYSTORE_PASSWORD` | Keystore password | `FLICK_UPLOAD_STORE_PASSWORD` |
| `ANDROID_KEY_ALIAS` | Key alias (e.g. `flick-upload`) | `FLICK_UPLOAD_KEY_ALIAS` |
| `ANDROID_KEY_PASSWORD` | Key password (same as store password for PKCS12) | `FLICK_UPLOAD_KEY_PASSWORD` |

## 4. Release version metadata

`apps/mobile/app.config.js` reads optional environment variables during `expo prebuild`:

- `FLICK_VERSION_NAME` — semantic version (e.g. `0.2.0` or `v0.2.0`; default `0.1.0`)
- `FLICK_VERSION_CODE` — strictly increasing positive integer (e.g. `2`; default `1`)

## 5. Local release build & signature verification

Set the four `FLICK_UPLOAD_*` environment variables (or pass `-PFLICK_UPLOAD_*` Gradle properties), then run:

```bash
cd apps/mobile
FLICK_VERSION_NAME=0.2.0 FLICK_VERSION_CODE=2 pnpm exec expo prebuild --platform android --clean --no-install
cd android
./gradlew assembleRelease --no-daemon
```

Verify the resulting APK is signed with the release certificate (not `CN=Android Debug`):

```bash
apksigner verify --verbose --print-certs app/build/outputs/apk/release/app-release.apk
```
