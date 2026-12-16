# Entropic Tracker Parser

> **Language / Langue :** [English](#english) · [Version FR](#version-fr)

Changelog :

## What's New in v0.1.2

- **Multi-HUD Support (up to 3 simultaneous overlays):** HUD #1 remains the primary process (127.0.0.1 WS hub, `chat.log` tailer, whitelisted weapon hotkeys). Slots #2 and #3 are spawned on demand as lightweight satellite windows (`--hud-slot=2` / `--hud-slot=3`) that connect strictly over `127.0.0.1` using the same local token, stay hidden from the Windows taskbar (`WS_EX_TOOLWINDOW`), and save independent `(x, y)` coordinates in `config.json`.
- **Synchronized Lock & Hover Hint:** `Ctrl + Shift + L` toggles click-through across all active HUDs at once. When locked, a lightweight Win32 bounding-box check (`GetCursorPos` + `GetWindowRect`) shows a `"Press CTRL + SHIFT + L to unlock"` hint on hover in the corner where lock was triggered.
- **Dynamic Corner Toolbar & Live Resize:** The floating toolbar automatically snaps to the corner closest to your cursor, a dashed hover frame highlights window edges when unlocked, and resizing the window smoothly rescales the HUD.
- **Audit Feed Parity:** Internal satellite frames are excluded from the WS Live Feed so browser traffic stays 1:1 with DevTools.

---

## English

Open Source local desktop companion for **[Entropic Tracker](https://entropic-tracker.com)** (Entropia Universe), built with Go and Wails v2.

It provides local I/O and a transparent always-on-top HUD overlay while keeping all sensitive data strictly on `127.0.0.1` (zero telemetry, zero remote API calls, zero screen OCR).

### What It Does

- **Strict `[System]` / `[Système]` Log Tailer (`internal/tailer/tailer.go`):** Tails Entropia Universe's `chat.log` starting from EOF (no historical replay) and enforces channel filtering inside the binary before anything leaves over localhost. Only timestamped `[System]` and `[Système]` lines are forwarded; Globals, PMs, Society, Trade, Local, and Team chats are discarded immediately in RAM (only aggregate forwarded/discarded counts are exposed for auditing).
- **Strict Zero-Key Weapon Hotkey Watcher (`internal/keywatcher/keywatcher_windows.go`):** Starts with **0 keys watched** and never persists hotkeys to disk. Passively polls (`GetAsyncKeyState`) only weapon slots explicitly opened in RAM by an authenticated Tracker session (`0-9`, `num0-num9`, `num*`, `num+`, `num-`, `num.`, `num/`, `F1-F12`, optional `ctrl`/`shift`/`alt` modifiers, hard-capped at 12 bindings) and wipes them immediately on disconnect. Alphabetic keys are never accepted or transmitted. `Ctrl + Shift + L` toggles overlay click-through locally and never leaves the binary.
- **Built-In WS Live Feed (`internal/ws/hub.go` & `frontend/dist/index.html`):** Open the **Feed** tab inside the Parser to inspect every raw JSON frame (TX/RX) over `127.0.0.1` in real time (200-frame ring buffer strictly in RAM, never written to disk), alongside live counts of locally discarded `chat.log` lines and read-only visibility of currently armed hotkeys.
- **Transparent Always-on-Top Overlay (`internal/win32/overlay_windows.go`):** Frameless WebView2 HUD rendered locally from the Entropic Tracker web app, with click-through locking over borderless games.
- **Sandboxed Session Backups (`internal/fsguard/fsguard.go`):** Optional local `.json` / `.csv` backups restricted strictly to the folder you select, with path-traversal protection and a 20 MiB per-file limit.
- **Authenticated Localhost Hub (`internal/ws/hub.go`):** Binds strictly to `127.0.0.1` (default port `47391`), requires a locally generated 128-bit random token (stored in your OS config folder with `0600` permissions), and enforces a strict `Origin` allowlist (`chrome-extension://`, `moz-extension://`, `http://127.0.0.1`, `http://localhost`, and `https://*.entropic-tracker.com`).

### Verify That It Only Talks to `127.0.0.1`

1. **Inspect the source:** Check `internal/ws/hub.go` (the HTTP/WebSocket server binds exclusively to `fmt.Sprintf("127.0.0.1:%d", h.port)`) and `internal/tailer/tailer.go` (`allowedChannelPrefixes`). No external HTTP client or telemetry package is imported anywhere in the repository.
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

### Build From Source (Windows)

Prerequisites: **Go 1.22+** and **Wails CLI v2** (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`).

```powershell
git clone [https://github.com/noty-b01/entropic-tracker-parser.git](https://github.com/noty-b01/entropic-tracker-parser.git)
cd entropic-tracker-parser
wails build -clean
```

The compiled executable is generated at `build\bin\Entropic-Parser-Desktop.exe`.

---

## Version FR

Application desktop locale et Open Source pour **[Entropic Tracker](https://entropic-tracker.com)** (Entropia Universe), développé en Go avec Wails v2.

Elle assure les entrées/sorties locales et l'overlay HUD transparent « toujours au-dessus » tout en gardant l'intégralité de tes données sur `127.0.0.1` (zéro télémétrie, zéro appel réseau distant, zéro OCR sur l'écran).

### Ce que fait le Parser

- **Lecture stricte `[System]` / `[Système]` (`internal/tailer/tailer.go`) :** Lit le fichier `chat.log` d'Entropia Universe à partir de la fin (zéro relecture d'anciens logs) et filtre les canaux directement dans le binaire avant tout envoi local. Seules les lignes horodatées `[System]` et `[Système]` passent ; les canaux Globals, MP, Société, Trade, Local et Team sont immédiatement jetés en RAM (seuls les compteurs globaux transmis/rejetés sont exposés pour audit).
- **Écoute passive des raccourcis d'armes, zéro touche au démarrage (`internal/keywatcher/keywatcher_windows.go`) :** Démarre avec **0 touche surveillée** et ne sauvegarde jamais les raccourcis sur disque. Interroge (`GetAsyncKeyState`) uniquement en RAM les emplacements explicitement ouverts par une session Tracker authentifiée (`0-9`, `num0-num9`, `num*`, `num+`, `num-`, `num.`, `num/`, `F1-F12`, modificateurs `ctrl`/`shift`/`alt` optionnels, plafond de 12 touches) et les purge immédiatement à la déconnexion. Aucune lettre alphabétique n'est jamais acceptée ni transmise. Le raccourci `Ctrl + Shift + L` bascule le mode click-through localement et ne quitte jamais le binaire.
- **WS Live Feed intégré (`internal/ws/hub.go` & `frontend/dist/index.html`) :** Ouvre l'onglet **Feed** dans le Parser pour inspecter en temps réel chaque trame JSON brute (TX/RX) sur `127.0.0.1` (buffer circulaire de 200 trames uniquement en RAM, zéro écriture disque), avec le compteur de lignes `chat.log` ignorées localement et la liste en lecture seule des touches actuellement armées.
- **Overlay transparent toujours au premier plan (`internal/win32/overlay_windows.go`) :** Fenêtre WebView2 sans bordure affichant le HUD depuis l'application web Entropic Tracker, avec verrouillage click-through par-dessus le jeu en mode fenêtré sans bordure.
- **Backups de sessions sandboxés (`internal/fsguard/fsguard.go`) :** Sauvegardes locales optionnelles en `.json` / `.csv` strictement confinées au dossier que tu choisis, avec protection anti-traversée de répertoire et limite de 20 Mo par fichier.
- **Hub WebSocket local authentifié (`internal/ws/hub.go`) :** Écoute exclusivement sur `127.0.0.1` (port par défaut `47391`), exige un token aléatoire de 128 bits généré localement (stocké dans le dossier de config utilisateur en permissions `0600`) et applique une liste blanche stricte sur l'en-tête `Origin` (`chrome-extension://`, `moz-extension://`, `http://127.0.0.1`, `http://localhost` et `https://*.entropic-tracker.com`).

### Vérifier qu'il ne communique qu'avec `127.0.0.1`

1. **Auditer le code source :** Vérifie `internal/ws/hub.go` (le serveur écoute uniquement sur `fmt.Sprintf("127.0.0.1:%d", h.port)`) et `internal/tailer/tailer.go` (`allowedChannelPrefixes`). Aucun client HTTP externe ni module de télémétrie n'existe dans le dépôt.
2. **Comparer les trames en direct 1:1 :** Ouvre l'onglet **Feed** dans Entropic Parser et compare chaque trame JSON brute côte à côte avec les DevTools de ton navigateur (`F12` -> **Réseau** -> **WS** -> `127.0.0.1`).
3. **Contrôler les connexions réseau en direct (PowerShell) :**
   ```powershell
   netstat -ano | findstr 47391
   ```
   Toutes les connexions en écoute ou établies doivent pointer exclusivement vers `127.0.0.1`.
4. **Vérifier l'intégrité du binaire compilé (PowerShell) :**
   ```powershell
   Get-FileHash .\Entropic-Parser-Desktop.exe -Algorithm SHA256
   ```
   Compare le résultat avec `SHA256SUMS.txt` sur la [page Releases](https://github.com/noty-b01/entropic-tracker-parser/releases).

### Compiler depuis les sources (Windows)

Prérequis : **Go 1.22+** et **Wails CLI v2** (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`).

```powershell
git clone [https://github.com/noty-b01/entropic-tracker-parser.git](https://github.com/noty-b01/entropic-tracker-parser.git)
cd entropic-tracker-parser
wails build -clean
```

L'exécutable compilé est généré dans `build\bin\Entropic-Parser-Desktop.exe`.