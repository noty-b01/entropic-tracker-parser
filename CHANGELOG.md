# Changelog

All notable changes to **Entropic Tracker Parser** are documented in this file.

## [0.1.3] - 2026-12-28

### Added
- **One-Click Webapp Auto-Pairing (`Open Webapp`):** Opens `https://beta.entropic-tracker.com/#pair=<token>&port=<port>` directly in your default browser. The URL hash fragment stays strictly inside the browser (never sent to any HTTP server), eliminating manual token copy/paste into the Webapp.
- **Configurable Non-Alphabetic Lock Shortcut:** Replaced `Ctrl + Shift + L` (which conflicted with Entropia Universe's UI editor) with **`Ctrl + Shift + F12`** by default, selectable among 4 non-alphabetic presets (`F9`–`F12`) in **Settings**. Alphabetic keys are now 100% absent from `keywatcher`.
- **Auto-Positioning HUDs & Multi-Monitor Safety:** Added 1-click corner/center snap buttons (`↖`, `↗`, `↙`, `↘`, `⌖`) for HUD #1, #2, and #3 plus **Gather all HUDs** using the usable Win32 work area (`SPI_GETWORKAREA`). Off-screen saved coordinates (e.g. after unplugging a second monitor) are automatically recovered on startup.
- **OneDrive `chat.log` Auto-Detection & Live Status:** Automatically checks standard and OneDrive-redirected `Documents\Entropia Universe\chat.log` paths on first launch and displays a live `✓ Found` / `✕ Not found` badge in **Settings**.
- **Streamer-Safe Token UX:** Local WS token is now masked by default in both Standby and Settings views, with `👁` reveal toggle, 1-click `Copy`, reminder to paste in the **Entropic Bridge** extension, and hot-reload **`↻ Regenerate`** button (immediately invalidates old token connections).
- **Port Conflict Detection:** `ws.Hub.Start()` now binds `127.0.0.1:<port>` synchronously and surfaces a clear error banner in Standby if the port is already occupied.
- **Open Backup Folder Button:** Added a quick `📂` button beside the session backup folder path to open it directly in Windows Explorer.
- **Go Unit Test Suite (`go test ./...`):** Added tests covering `tailer`, `fsguard`, `keywatcher`, `config`, `ws`, pairing URL encoding, and HUD corner snapping.

### Changed
- **Full Codebase Modularization:** Split monolithic `app.go` (`842L`), `internal/ws/hub.go` (`634L`), and `frontend/dist/index.html` (`1012L`) into clean focused modules (`app.go`, `app_satellites.go`, `app_window.go`, `internal/ws/{hub,dispatch,auditlog}.go`, `frontend/dist/{index.html,styles.css,app.js,feed.js}`).
- **Incremental WS Live Feed:** Prepending new frames no longer redraws all 200 buffered DOM rows on every incoming message.
- **Version Alignment:** Unified `AppVersion`, `ProtocolVersion`, `wails.json`, and embedded UI to **`0.1.3`**.

### Fixed
- Fixed mutex protection when reading `clickThrough` state in satellite mode (`ToggleClickThroughAt`).
- Removed unused duplicate `frontend/dist/index - parser.html` from the embedded binary assets.
- Fixed malformed `git clone` markdown links inside `README.md`.

## [0.1.2]

- Multi-HUD support (up to 3 simultaneous overlays with on-demand `--hud-slot=2/3` satellites).
- Synchronized click-through lock and hover unlock hint.
- Dynamic corner floating toolbar and live window resize scaling.
- Audit feed parity excluding internal satellite frames.
