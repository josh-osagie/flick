# Windows Installer (`Flick-Setup.exe`)

Flick packages `apps/desktop/backend/bin/flick.exe` into `apps/desktop/backend/bin/Flick-Setup.exe` using [Inno Setup 6](https://jrsoftware.org/isinfo.php) (`apps/desktop/installer/flick.iss`).

## Prerequisites

- Go toolchain + Node.js / `pnpm` (for `build:windows`)
- Inno Setup 6 (`ISCC.exe`):
  - Local Windows: `winget install JRSoftware.InnoSetup` (or `choco install innosetup`)
  - GitHub Actions `windows-latest`: pre-installed (or install via `choco install innosetup`)

## Build commands

```bash
# Build flick.exe and compile Flick-Setup.exe (uses root package.json version)
pnpm build:installer

# Reuse an existing apps/desktop/backend/bin/flick.exe with an explicit version
node ./scripts/build-installer.mjs --skip-binary --version 0.2.0
```

Environment overrides:
- `FLICK_VERSION` — installer version (leading `v` is stripped automatically)
- `ISCC_PATH` — explicit path to `ISCC.exe`

## What the installer configures

- **Install location:** `{autopf}\Flick` (`C:\Program Files\Flick\flick.exe`), x64, admin-elevated.
- **Shortcuts:** Start Menu (`Flick`) and optional Desktop shortcut.
- **Autostart (optional task):** Writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\Flick = "<app>\flick.exe" --background`, matching `apps/desktop/backend/internal/tray/autostart_windows.go` so the tray menu toggle stays in sync.
- **Windows Firewall (Private profile only):** Adds inbound rules `Flick LAN Sync (TCP 41731)` and `Flick LAN Discovery (UDP 41731)` scoped to `profile=private` and `program="{app}\flick.exe"`, replacing any stale rules on upgrade.
- **Upgrades:** Stops any running `flick.exe` (waiting on `Local\Flick.Daemon.SingleInstance`) before replacing the binary. Paired device identity, trust store, and history in `%APPDATA%\flick` are preserved.
- **Uninstall:** Stops `flick.exe`, deletes both firewall rules, removes the `HKCU\...\Run\Flick` entry, shortcuts, and installed files.
