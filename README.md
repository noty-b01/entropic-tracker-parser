# Entropic Tracker Parser

> **Language / Langue :** [English](#english) · [Version FR](#version-fr)

See full history in [CHANGELOG.md](CHANGELOG.md).

## What's New in v0.1.3

- **Non-Alphabetic Lock Shortcut (`Ctrl + Shift + F12`):** Replaced `Ctrl + Shift + L` (which opened Entropia Universe's UI editor) with **`Ctrl + Shift + F12`** by default, configurable among `Ctrl + Shift + F9 / F10 / F11 / F12`. Zero alphabetic keys exist anywhere in the key watcher.
- **One-Click `Open Webapp` Auto-Pairing:** Launches `https://beta.entropic-tracker.com/#pair=<token>&port=<port>` in your default browser. The `#pair=` fragment never leaves your browser (zero server upload).
- **Auto-Position HUDs & Multi-Monitor Recovery:** 1-click corner/center snap buttons (`↖ ↗ ↙ ↘ ⌖`) per HUD (`#1`, `#2`, `#3`) + **Gather all HUDs**, using the Windows taskbar-aware work area (`SPI_GETWORKAREA`). Automatically pulls off-screen HUDs back on-screen after monitor changes.
- **OneDrive `chat.log` Auto-Detection & Live Status:** Automatically checks standard and OneDrive `Documents\Entropia Universe\chat.log` paths with a live `✓ Found` / `✕ Not found` badge.
- **Streamer-Safe Token Controls:** Token masked by default (`👁` reveal toggle, 1-click `Copy`, and hot-reload `↻ Regenerate`), plus a `📂` button to open the backups folder and immediate port-conflict warnings.
- **Modular Architecture & Unit Tests:** Refactored Go backend (`app*.go`, `internal/ws/*`) and embedded frontend (`index.html`, `styles.css`, `app.js`, `feed.js` with incremental Live Feed updates) with a full `go test ./...` suite.

---

## English

Open Source local desktop companion for **[Entropic Tracker](https://entropic-tracker.com)** (Entropia Universe), built with Go and Wails v2.

It provides local I/O and a transparent always-on-top HUD overlay while keeping all sensitive data strictly on `127.0.0.1` (zero telemetry, zero remote API calls, zero screen OCR).

### What It Does

- **Strict `[System]` / `[Système]` Log Tailer (`internal/tailer/tailer.go`):** Tails Entropia Universe's `chat.log` starting from EOF (no historical replay) and enforces channel filtering inside the binary before anything leaves over localhost. Only timestamped `[System]` and `[Système]` lines are forwarded; Globals, PMs, Society, Trade, Local, and Team chats are discarded immediately in RAM (only aggregate forwarded/discarded counts are exposed for auditing). Automatically detects OneDrive-redirected `chat.log` paths on Windows.
- **Strict Zero-Key Weapon Hotkey Watcher (`internal/keywatcher/keywatcher_windows.go`):** Starts with **0 keys watched** and never persists hotkeys to disk. Passively polls (`GetAsyncKeyState`) only weapon slots explicitly opened in RAM by an authenticated Tracker session (`0-9`, `num0-num9`, `num*`, `num+`, `num-`, `num.`, `num/`, `F1-F12`, optional `ctrl`/`shift`/`alt` modifiers, hard-capped at 12 bindings) and wipes them immediately on disconnect. Alphabetic keys are never accepted, monitored, or transmitted. The local overlay lock toggle defaults to **`Ctrl + Shift + F12`** (configurable `F9`–`F12`) and never leaves the binary.
- **Built-In WS Live Feed (`internal/ws/` & `frontend/dist/feed.js`):** Open the **Feed** tab inside the Parser to inspect every raw JSON frame (TX/RX) over `127.0.0.1` in real time (200-frame ring buffer strictly in RAM, never written to disk), alongside live counts of locally discarded `chat.log` lines and read-only visibility of currently armed hotkeys.
- **Transparent Always-on-Top Multi-HUD Overlay (`internal/win32/overlay_windows.go`):** Up to 3 frameless WebView2 HUD windows (`#1` primary + `#2`/`#3` satellites hidden from taskbar/Alt+Tab) with synchronized click-through locking, live resize scaling, 1-click corner/center snapping, and automatic off-screen recovery.
- **Sandboxed Session Backups (`internal/fsguard/fsguard.go`):** Optional local `.json` / `.csv` backups restricted strictly to the folder you select, with path-traversal protection and a 20 MiB per-file limit.
- **Authenticated Localhost Hub (`internal/ws/hub.go`):** Binds strictly to `127.0.0.1` (default port `47391`), detects port conflicts immediately, requires a locally generated 128-bit random token (stored in your OS config folder with `0600` permissions, masked in UI by default, hot-regeneratable), and enforces a strict `Origin` allowlist (`chrome-extension://`, `moz-extension://`, `http://127.0.0.1`, `http://localhost`, and `https://*.entropic-tracker.com`).

### Verify That It Only Talks to `127.0.0.1`

1. **Inspect the source:** Check `internal/ws/hub.go` (binds exclusively to `127.0.0.1:<port>`) and `internal/tailer/tailer.go` (`allowedChannelPrefixes`). No external HTTP client or telemetry package is imported anywhere in the repository.
2. **Cross-check live frames 1:1:** Open the **Feed** tab in Entropic Parser and compare every raw JSON frame side-by-side with your browser's DevTools (`F12` -> **Network** -> **WS** -> `127.0.0.1`).
3. **Check live sockets while running (PowerShell):**
   ```powershell
   netstat -ano | findstr 47391
   ```
   Every listening and established connection must be bound exclusively to `127.0.0.1`.
4. **Verify release binary integrity (PowerShell):**
   ```powershell
   Get-FileHash .\Entropic-Parser-Desktop.exe -Algorithm SHA256
   ```
   Compare the output against `SHA256SUMS.txt` on the [Releases page](https://github.com/noty-b01/entropic-tracker-parser/releases).

### Test & Build From Source (Windows)

Prerequisites: **Go 1.26+** and **Wails CLI v2** (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`).

```powershell
git clone https://github.com/noty-b01/entropic-tracker-parser.git
cd entropic-tracker-parser
go test ./...
wails build -clean
```

The compiled executable is generated at `build\bin\Entropic-Parser-Desktop.exe`.

---

## Version FR

Application desktop locale et Open Source pour **[Entropic Tracker](https://entropic-tracker.com)** (Entropia Universe), développée en Go avec Wails v2.

Elle assure les entrées/sorties locales et l'overlay HUD transparent « toujours au-dessus » tout en gardant l'intégralité de tes données sur `127.0.0.1` (zéro télémétrie, zéro appel réseau distant, zéro OCR sur l'écran).

### Nouveautés v0.1.3

- **Raccourci Lock sans lettre (`Ctrl + Shift + F12`) :** Remplace `Ctrl + Shift + L` (qui ouvrait l'éditeur d'UI d'Entropia Universe), configurable parmi `Ctrl + Shift + F9 / F10 / F11 / F12`. Zéro touche alphabétique surveillée.
- **Bouton `Open Webapp` (appairage auto) :** Ouvre `https://beta.entropic-tracker.com/#pair=<token>&port=<port>` dans le navigateur par défaut. Le fragment `#pair=` n'est jamais envoyé au serveur HTTP.
- **Positionnement auto des HUDs & multi-écrans :** Boutons 1-clic coins/centre (`↖ ↗ ↙ ↘ ⌖`) pour HUD `#1`, `#2`, `#3` + **Gather all** (zone utile Windows hors barre des tâches) et récupération automatique si un HUD était resté hors écran.
- **Auto-détection OneDrive pour `chat.log` :** Vérifie aussi les chemins OneDrive avec indicateur en direct `✓ Found` / `✕ Not found`.
- **Token WS protégé (streamers) :** Masqué par défaut (`👁` pour révéler, `Copy` 1-clic, `↻ Regenerate` à chaud), bouton `📂` pour ouvrir le dossier de backups et détection immédiate de port déjà occupé.
- **Refactor modulaire & tests Go :** Découpage propre du code Go et du frontend embarqué (`feed.js` incrémental) + suite de tests `go test ./...`.

### Vérifier qu'il ne communique qu'avec `127.0.0.1`

1. **Auditer le code source :** Vérifie `internal/ws/hub.go` (écoute uniquement sur `127.0.0.1:<port>`) et `internal/tailer/tailer.go` (`allowedChannelPrefixes`). Aucun client HTTP externe ni module de télémétrie n'existe dans le dépôt.
2. **Comparer les trames en direct 1:1 :** Ouvre l'onglet **Feed** dans Entropic Parser et compare chaque trame JSON brute avec les DevTools du navigateur (`F12` -> **Réseau** -> **WS** -> `127.0.0.1`).
3. **Contrôler les connexions réseau en direct (PowerShell) :**
   ```powershell
   netstat -ano | findstr 47391
   ```
4. **Vérifier l'intégrité du binaire compilé (PowerShell) :**
   ```powershell
   Get-FileHash .\Entropic-Parser-Desktop.exe -Algorithm SHA256
   ```
   Compare avec `SHA256SUMS.txt` sur la [page Releases](https://github.com/noty-b01/entropic-tracker-parser/releases).

### Tester & compiler depuis les sources (Windows)

Prérequis : **Go 1.26+** et **Wails CLI v2** (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`).

```powershell
git clone https://github.com/noty-b01/entropic-tracker-parser.git
cd entropic-tracker-parser
go test ./...
wails build -clean
```

L'exécutable compilé est généré dans `build\bin\Entropic-Parser-Desktop.exe`.
