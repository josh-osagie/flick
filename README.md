# Flick

**Direct, private, bidirectional LAN clipboard and file transfer between Android and Windows.**

Copy text or a screenshot on one device, and press `Ctrl+V` on the other. Beam files up to 500 MB at full local Wi-Fi speed with zero cloud servers, zero accounts, and end-to-end TLS 1.3 mutual authentication.

---

## Visual Preview

| Desktop Landing | Live Dashboard & Drop-Zone |
| --- | --- |
| ![Flick desktop landing page](docs/assets/desktop-hero.png) | ![Flick desktop live dashboard and drop-zone](docs/assets/desktop-session.png) |

---

## Download

Get the latest prebuilt release for Windows and Android — no developer tools required:

- **Windows 10/11 (x64):** [Download `Flick-Setup.exe`](https://github.com/josh-osagie/flick/releases/latest/download/Flick-Setup.exe)
- **Android 10+:** [Download `flick.apk`](https://github.com/josh-osagie/flick/releases/latest/download/flick.apk)
- **All releases & SHA-256 checksums:** [GitHub Releases](https://github.com/josh-osagie/flick/releases)

### Install in 3 steps

1. **Install on Windows:** Run `Flick-Setup.exe`. The installer places Flick in your system tray, configures Windows Firewall rules for Private networks (TCP/UDP `41731`), and can optionally start Flick on login.
2. **Install on Android:** Download `flick.apk` on your phone and tap to install (enable **Install unknown apps** for your browser if prompted).
3. **Scan QR to pair:** Make sure both devices are on the same Wi-Fi network, click **Pair Device** in Flick on Windows, and scan the QR code from the Android app.

---

## Why Flick?

Apple ships this experience built-in between Mac and iPhone (Universal Clipboard + AirDrop), but Windows and Android have no universal built-in equivalent. Existing Windows/Android alternatives typically require Microsoft or Google accounts, restrict clipboard sync to select OEM phones, route data through cloud servers, or split clipboard and file transfers across clunky separate tools.

Flick brings that seamless local workflow to any Android phone and Windows PC directly over Wi-Fi:

- **Zero cloud, zero accounts:** Every byte stays on your LAN.
- **Instant clipboard sync:** Text and screenshots (`<= 2 MB`) beam over a persistent WebSocket Control Lane and load straight into the receiving clipboard (`PNG` + `CF_DIB` on Windows, `MediaStore` + `ClipboardManager` on Android).
- **Native Android toolbar action:** Select text in any Android app and tap **Flick** right next to `Copy | Share | Flick` to send it silently without opening the app.
- **Full Wi-Fi speed file streaming:** Stream files up to 500 MB in either direction over an encrypted Bulk Data Lane with flat memory usage (~256 KB buffers), incremental SHA-256 verification, and instant `Ctrl+V` (`CF_HDROP`) on Windows.
- **Strict privacy by default:** Password-manager / sensitive clipboard items are ignored, and log files never record clipboard contents, pairing tokens, or private keys.

---

## Developer / Build from Source

### Prerequisites

- **Windows 10/11** (for the desktop daemon `flickd` and clipboard integration)
- **Node.js 22+** and **pnpm 10+** (`corepack enable`)
- **Go 1.24+** (for `apps/desktop/backend`)
- **Android device (Android 10+)** on the same Wi-Fi network as your PC
- *(Optional, for local Android builds)* **JDK 17** and **Android SDK** — or build the APK in GitHub Actions with zero local Android setup

### 1. Install dependencies

```bash
git clone https://github.com/josh-osagie/flick.git
cd flick
pnpm install
```

### 2. Start the Windows backend (`flickd`)

```bash
pnpm dev:backend
```

`flickd` starts the mTLS LAN server (`:41731`), the local UI API (`127.0.0.1:41732`), mDNS/UDP discovery, and the Windows clipboard watcher.

### 3. Start the desktop UI

In a second terminal:

```bash
pnpm dev:desktop
```

Open `http://localhost:1420` in your browser. Live clipboard updates, file transfers, and connection status stream in real time over Server-Sent Events (`GET /api/events`).

### 4. Install and run the Android app

Flick uses a custom native Kotlin module (`FlickNative`) for Android Keystore mTLS, mDNS/UDP discovery, Share Sheet streaming, and the `PROCESS_TEXT` toolbar action, so it requires a custom APK rather than Expo Go.

- **Option A — Build APK with GitHub Actions (recommended, no local Android SDK needed):**
  1. Open **Actions → Android APK Build** in your repository.
  2. Click **Run workflow** and choose `preview` (standalone APK) or `development` (connects to Metro via `pnpm dev:mobile`).
  3. Download and unzip the artifact, then install the `.apk` on your Android device.
- **Option B — Build locally with Android SDK + USB:**
  ```bash
  pnpm --filter @flick/mobile android
  ```

### 5. Pair your phone and PC

1. Make sure both devices are on the **same Wi-Fi network** (or a shared mobile hotspot).
2. On the desktop UI, click **Pair Device** to display a single-use QR code (valid for 5 minutes).
3. On the Android app, tap **Scan QR Code** and point the camera at the desktop screen.

Once paired, both devices reconnect automatically whenever they are back on the same Wi-Fi—even if the PC's local IP changes.

---

## Learn: How Flick Works

Concepts are ordered so each builds only on the ones before it.

### 1. Local-Only Peer Architecture

Flick runs two cooperating processes:

- **`flickd` (Windows Go daemon):** Hosts the mTLS LAN server, advertises itself on the LAN, watches the Windows clipboard, and serves the localhost UI API.
- **Android App (`FlickNative` + React Native):** Acts as an authenticated mTLS client that discovers `flickd`, maintains a persistent Control Lane socket, and handles native Android share and text-selection intents.

```mermaid
flowchart LR
  subgraph Windows["Windows PC"]
    UI["Desktop Web UI<br/>localhost:1420"]
    Daemon["flickd (Go)<br/>UI API :41732 / SSE<br/>mTLS LAN :41731"]
    Clip["Win32 Clipboard<br/>Text · PNG/CF_DIB · CF_HDROP"]
    UI <-->|"HTTP + SSE"| Daemon
    Daemon <--> Clip
  end

  subgraph Android["Android Phone (Same Wi-Fi)"]
    MobileUI["Expo / React Native UI"]
    Native["FlickNative (Kotlin)<br/>mTLS · Discovery · Share · PROCESS_TEXT"]
    Store["MediaStore & Downloads/Flick"]
    MobileUI <--> Native
    Native <--> Store
  end

  Native <-->|"mTLS 1.3 Control Lane (/ws)<br/>Text · Images <= 2 MB · Signals"| Daemon
  Native <-->|"mTLS 1.3 Bulk Data Lane<br/>PUT /upload · GET /download"| Daemon
  Native -.->|"mDNS _flick._tcp / UDP :41731"| Daemon
```

### 2. QR Pairing & Pinned-Key mTLS

Both devices generate a persistent ECDSA P-256 keypair and self-signed X.509 certificate on first launch:

- **Windows:** Persisted in the OS user config directory (`%APPDATA%/flick/`).
- **Android:** Generated and stored inside `AndroidKeyStore`.

During pairing, the desktop QR code carries its LAN IP, port, SHA-256 certificate fingerprint, and a single-use 5-minute pairing token:

```mermaid
sequenceDiagram
  participant PC as flickd (Windows)
  participant Phone as Flick (Android)

  PC->>Phone: QR Code (IP, port, PC cert SHA-256, 1-time token)
  Phone->>PC: POST /pair over TLS 1.3 (verifies PC SHA-256 pin)
  Note over Phone,PC: Sends 1-time token + Android cert PEM
  PC->>PC: Consumes token & pins Android cert in trust store
  PC-->>Phone: 200 OK (PC metadata + fingerprint)
  Phone->>PC: WSS /ws with mTLS 1.3 client certificate
  PC-->>Phone: Authenticated Control Lane open
```

After pairing, every `/ws`, `/upload`, and `/download` request requires a valid pinned client certificate verified during the TLS 1.3 handshake.

### 3. Discovery & Auto-Reconnect

When Android reconnects:

1. It tries the PC's last-known LAN IP first for sub-second reconnects.
2. If that IP fails or changed, it falls back to **mDNS** (`_flick._tcp.local.`) and a **UDP broadcast beacon** (`udp://:41731`) for routers that block multicast.
3. Reconnect attempts use capped exponential backoff (`1s → 2s → 4s → 8s → 15s`) and reset immediately on Wi-Fi change events.

### 4. Control Lane vs. Bulk Data Lane

Flick splits traffic into two lanes so large files never stall clipboard latency:

| Lane | Endpoint | Payload | Behavior |
| --- | --- | --- | --- |
| **Control Lane** | `wss://<lan>:41731/ws` | Text, images `<= 2 MB`, heartbeats, `file_offer`, transfer status | Persistent mTLS WebSocket with 15s RTT ping/pong |
| **Bulk Data Lane** | `PUT /upload/{fileName}` & `GET /download/{id}` | Files and images `> 2 MB` (up to `500 MB`) | Streaming HTTP over mTLS with 256 KB buffers and SHA-256 verification |

### 5. Echo Suppression & Sensitive-Data Protection

- **Echo Guard:** Before writing an incoming text or image item to the local clipboard, Flick records its SHA-256 hash for 3 seconds so the OS clipboard change event does not bounce the same item back to the sender.
- **Sensitive Clipboard Filtering:** Clipboard entries flagged as sensitive by Windows password managers (`ExcludeClipboardContentFromMonitorProcessing` / `CanIncludeInClipboardHistory`) or Android `EXTRA_IS_SENSITIVE` are never synced.

---

## Guides

### Send selected text from any Android app without opening Flick

1. Highlight text in any Android app.
2. Tap **Flick** in Android's native selection toolbar (`Copy | Share | Flick`).
3. Flick beams the selection over the mTLS Control Lane and shows a confirmation toast without leaving your current app.

### Beam files from Android to Windows

1. Open the Android **Share Sheet** on one or more files (photos, videos, PDFs, documents up to 500 MB).
2. Choose **Flick**.
3. Images `<= 2 MB` beam inline and load straight into your Windows clipboard (`PNG` + `CF_DIB`). Larger images and all other files stream over the Bulk Data Lane into `~/Downloads/Flick/`, verify SHA-256, and load as `CF_HDROP` so you can press `Ctrl+V` anywhere on Windows.

### Beam files from Windows to Android

1. Drag and drop a file onto the desktop UI drop-zone (or pick a file).
2. `flickd` stages the file, computes SHA-256, and sends a `file_offer` over the Control Lane.
3. Android streams the file over mTLS into public `Downloads/Flick` (indexing media with `MediaStore`), verifies SHA-256, and posts a notification with 1-tap **Open** and **Share** actions.

### Inspect local backend logs

When running `pnpm dev:backend`, `flickd` outputs colorized structured logs to your terminal and writes rotating JSON Lines logs (5 MiB max per file, 5 backups) to `logs/flickd.log`.

Control verbosity with `FLICK_LOG_LEVEL`:

```bash
# PowerShell
$env:FLICK_LOG_LEVEL="debug"; pnpm dev:backend
```

Sensitive keys (`token`, `secret`, `password`, `key`, `pem`, `text`, `clipboard`, `authorization`, `cookie`) are redacted automatically in both console and file logs.

---

## Reference

### Repository Structure

```text
flick/
├── apps/
│   ├── desktop/
│   │   ├── backend/                # Go daemon (flickd)
│   │   │   ├── cmd/flickd/         # Entrypoint & LAN interface detection
│   │   │   └── internal/
│   │   │       ├── clipboard/      # Win32 clipboard watcher + PNG/CF_DIB/CF_HDROP
│   │   │       ├── crypto/         # Persistent identity, trust store, mTLS 1.3 config
│   │   │       ├── discovery/      # mDNS (_flick._tcp) + UDP discovery beacon
│   │   │       ├── logging/        # Dual-sink slog (colorized console + rotating JSON)
│   │   │       ├── protocol/       # Shared Go frame/snapshot structs & EchoGuard
│   │   │       └── transport/      # LAN mTLS server & localhost UI/SSE server
│   │   ├── scripts/                # Dev runner for flickd
│   │   └── src/                    # React + Vite desktop companion UI
│   └── mobile/
│       ├── App.tsx                 # Expo / React Native mobile UI
│       └── modules/flick-native/   # Custom Android Kotlin module (mTLS, Share, PROCESS_TEXT)
└── packages/
    ├── protocol/                   # Shared TypeScript & Zod protocol schemas
    └── ui-kit/                     # Shared UI tokens and components
```

### Workspace Commands

| Command | Description |
| --- | --- |
| `pnpm dev:backend` | Run the Go `flickd` daemon with colorized logs and local `logs/flickd.log` |
| `pnpm dev:desktop` | Start the Vite desktop companion UI on `http://localhost:1420` |
| `pnpm dev:mobile` | Start Expo Metro bundler for development-profile APKs |
| `pnpm typecheck` | Run TypeScript typechecking across all workspace packages |
| `pnpm build` | Build all TypeScript/Vite workspace packages |
| `pnpm build:site` | Build the static marketing/download site (`VITE_SITE_MODE=marketing`) |
| `pnpm build:windows` | Embed the desktop UI and compile standalone `apps/desktop/backend/bin/flick.exe` |
| `pnpm build:installer` | Build `flick.exe` and compile `apps/desktop/backend/bin/Flick-Setup.exe` via Inno Setup 6 |
| `go test ./...` | Run the Go backend test suite (run inside `apps/desktop/backend`) |

### Release & Packaging Docs

- [Windows Installer (`Flick-Setup.exe`)](docs/release/windows-installer.md) — local and CI Inno Setup 6 builds, firewall rules, and upgrade/uninstall behavior.
- [Android Release APK Signing](docs/release/android-signing.md) — release keystore generation, GitHub Actions secrets, and `apksigner` verification.
- Public releases are automated by [`.github/workflows/release.yml`](.github/workflows/release.yml) whenever a `v*` tag is pushed, publishing `Flick-Setup.exe`, `flick.apk`, and `SHA256SUMS.txt` to GitHub Releases.

### Network Ports & Endpoints

| Listener | Default Address | Auth | Endpoints |
| --- | --- | --- | --- |
| **LAN mTLS Server** | `https://0.0.0.0:41731` | 1-time token (`/pair`), Pinned mTLS (`/ws`, `/upload`, `/download`) | `POST /pair`, `GET /ws`, `PUT /upload/{fileName}`, `GET /download/{id}` |
| **UDP Discovery Beacon** | `udp://0.0.0.0:41731` | None (non-sensitive metadata only) | Responds to `FLICK_DISCOVER_V1` probes |
| **mDNS Service** | `_flick._tcp.local.` | None (non-sensitive TXT records) | Advertises LAN IP, port, device ID, cert fingerprint |
| **Local UI API** | `http://127.0.0.1:41732` | Loopback only | `GET /api/snapshot`, `GET /api/events` (SSE), `POST /api/pairing-qr`, `POST /api/pause`, `POST /api/send-text`, `POST /api/send-file`, `POST /api/copy`, `POST /api/reveal` |

### Runtime Logging Options

| Variable | Default | Purpose |
| --- | --- | --- |
| `FLICK_LOG_LEVEL` | `info` | Log threshold (`debug`, `info`, `warn`, `error`) |
| `FLICK_LOG_DIR` | `logs/` in dev, OS config dir otherwise | Directory for rotating `flickd.log` JSON Lines files |
| `NO_COLOR` / `FLICK_LOG_COLOR` | Auto-detected | Disable or force ANSI colors in console output |

---

## Troubleshooting

- **Phone says "Looking for PC" after pairing:** Confirm both devices are on the same Wi-Fi subnet (not guest Wi-Fi with AP isolation) and Windows Firewall allows inbound TCP/UDP port `41731` on Private networks.
- **Desktop UI shows demo/offline data:** Ensure `pnpm dev:backend` is running on `127.0.0.1:41732`.
- **VPN interference:** `flickd` skips virtual and VPN adapters (WSL, Hyper-V, Docker, WireGuard, Tailscale, WARP) when selecting your LAN IP. If your Wi-Fi interface is not detected, check `logs/flickd.log` on startup to verify the bound `lan` address.
