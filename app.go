package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"entropic-parser/internal/config"
	"entropic-parser/internal/fsguard"
	"entropic-parser/internal/keywatcher"
	"entropic-parser/internal/tailer"
	"entropic-parser/internal/ws"
	"github.com/gorilla/websocket"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// AppWindowTitle is the base Wails window title used by Win32 overlay helpers.
const AppWindowTitle = "Entropic Parser"

// WebappBaseURL is the official Entropic Tracker Beta web app opened by "Open Webapp".
const WebappBaseURL = "https://beta.entropic-tracker.com"

// WindowTitleForSlot returns a unique Win32 window title for each HUD slot (1..3).
func WindowTitleForSlot(slot int) string {
	if slot <= 1 {
		return AppWindowTitle
	}
	return fmt.Sprintf("%s HUD %d", AppWindowTitle, slot)
}

// BuildWebappPairingURL builds a fragment-based pairing URL so the local WS token
// is never sent to any HTTP server (hash fragments stay strictly inside the browser).
func BuildWebappPairingURL(token string, port int) string {
	if port <= 0 || port > 65535 {
		port = 47391
	}
	return fmt.Sprintf("%s/#pair=%s&port=%d", WebappBaseURL, url.QueryEscape(strings.TrimSpace(token)), port)
}

// AppInfo describes runtime metadata shown inside the Parser UI.
type AppInfo struct {
	Version        string `json:"version"`
	Port           int    `json:"port"`
	HubError       string `json:"hubError,omitempty"`
	LockShortcut   string `json:"lockShortcut"`
	LockLabel      string `json:"lockLabel"`
	WebappURL      string `json:"webappUrl"`
	ActiveSatSlots []int  `json:"activeSatSlots"`
}

// ChatLogStatus reports whether a configured chat.log file exists on disk.
type ChatLogStatus struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
	Size   int64  `json:"size"`
}

// App coordinates either the primary parser (slot 1) or a lightweight
// secondary HUD satellite window (slot 2 or 3).
type App struct {
	slot       int
	ctx        context.Context
	cancel     context.CancelFunc
	cfgStore   *config.Store
	fsGuard    *fsguard.Guard
	tailer     *tailer.Tailer
	keyWatcher *keywatcher.Watcher
	hub        *ws.Hub

	mu           sync.Mutex
	clickThrough bool
	lockCorner   string
	lockShortcut string
	hubErr       string

	// Primary-only satellite process management (slots 2 and 3)
	satMu        sync.Mutex
	satCmds      map[int]*exec.Cmd
	satStarting  map[int]time.Time
	lastPayloads map[int]ws.OverlayRenderPayload

	// Satellite-only local WS client connection back to primary
	satWsMu   sync.Mutex
	satWsConn *websocket.Conn
}

// NewApp creates a new Wails application controller for the given HUD slot.
func NewApp(slot int) *App {
	if slot < 1 || slot > 3 {
		slot = 1
	}
	return &App{
		slot:         slot,
		lockCorner:   "tr",
		lockShortcut: keywatcher.DefaultLockShortcut,
		satCmds:      make(map[int]*exec.Cmd),
		satStarting:  make(map[int]time.Time),
		lastPayloads: make(map[int]ws.OverlayRenderPayload),
	}
}

func (a *App) windowTitle() string { return WindowTitleForSlot(a.slot) }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	runCtx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	if a.slot > 1 {
		a.startupSatellite(runCtx)
		return
	}
	a.startupPrimary(runCtx)
}

func (a *App) startupPrimary(runCtx context.Context) {
	store, err := config.Load()
	if err != nil {
		return
	}
	a.cfgStore = store
	cfg := store.Get()
	a.lockShortcut = keywatcher.NormalizeLockShortcut(cfg.LockShortcut)

	if pos, ok := store.GetHUDPosition(1); ok {
		x, y := clampOrFallbackPos(1, pos.X, pos.Y, 460, 260)
		runtime.WindowSetPosition(a.ctx, x, y)
	}

	a.fsGuard = fsguard.New(cfg.SavedSessionsDir)
	a.tailer = tailer.New(
		cfg.ChatLogPath,
		func(line string) {
			if a.hub != nil {
				a.hub.SendToRole("tracker", "chat_line", map[string]any{"ts": time.Now().UnixMilli(), "line": line})
			}
		},
		func(st tailer.Stats) {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "tailer:stats", st)
			}
		},
	)

	// Zero weapon hotkeys at startup; armed strictly in RAM by an authenticated Tracker.
	a.keyWatcher = keywatcher.New(nil, func(key string) {
		if a.hub != nil {
			a.hub.SendToRole("tracker", "hotkey", map[string]any{"ts": time.Now().UnixMilli(), "key": key})
		}
	}, func() { a.ToggleClickThrough() })
	a.keyWatcher.SetLockShortcut(a.lockShortcut)

	a.hub = ws.NewHub(cfg.WSPort, cfg.WSToken, a.fsGuard, ws.Callbacks{
		OnOverlayRender:  a.handlePrimaryOverlayRender,
		OnOverlayControl: a.handlePrimaryOverlayControl,
		OnOverlayConnected: func(slot int) {
			a.mu.Lock()
			locked, corner, sc := a.clickThrough, a.lockCorner, a.lockShortcut
			a.mu.Unlock()
			if corner == "" {
				corner = "tr"
			}
			if a.hub != nil {
				a.hub.SendToOverlay(slot, "overlay_lock", map[string]any{"locked": locked, "corner": corner})
				a.hub.SendToOverlay(slot, "overlay_lock_shortcut", map[string]any{"shortcut": sc, "label": keywatcher.FormatLockShortcut(sc)})
			}
			a.satMu.Lock()
			cached, ok := a.lastPayloads[slot]
			a.satMu.Unlock()
			if ok && a.hub != nil {
				a.hub.SendToOverlay(slot, "overlay_render", cached)
			}
		},
		OnOverlayPos: func(slot, x, y int) {
			if a.cfgStore != nil && x > -10000 && y > -10000 {
				_ = a.cfgStore.SetHUDPosition(slot, x, y)
			}
		},
		OnOverlayLockToggle: func(corner string) { a.ToggleClickThroughAt(corner) },
		OnStatusChange: func(s ws.Status) {
			if a.keyWatcher != nil {
				if s.TrackerConnected {
					a.keyWatcher.SetListening(true)
				} else {
					a.keyWatcher.Clear()
					if a.ctx != nil {
						runtime.EventsEmit(a.ctx, "parser:watch_keys", []string{})
					}
				}
			}
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "parser:status", s)
			}
		},
		OnWSLog: func(entry ws.LogEntry) {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "ws:log", entry)
			}
		},
		GetWatchKeys: func() []string {
			if a.keyWatcher == nil {
				return []string{}
			}
			return a.keyWatcher.ActiveKeys()
		},
		OnSetWatchKeys: func(keys []string) []string {
			if a.keyWatcher == nil {
				return []string{}
			}
			active := a.keyWatcher.SetKeys(keys)
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "parser:watch_keys", active)
			}
			return active
		},
	})

	if err := a.hub.Start(); err != nil {
		a.mu.Lock()
		a.hubErr = fmt.Sprintf("Port %d is already in use (%s). Close any other Entropic Parser instance and restart.", cfg.WSPort, err.Error())
		a.mu.Unlock()
	}

	go a.tailer.Run(runCtx)
	go a.keyWatcher.Run(runCtx)
	go a.runTopmostLoop(runCtx)
	go a.runPositionWatcher(runCtx)
	go a.runLockedHoverLoop(runCtx)
}

func (a *App) handlePrimaryOverlayControl(p ws.OverlayControlPayload) {
	if p.ClickThrough != nil {
		a.SetClickThrough(*p.ClickThrough)
	}
	if p.Width >= 180 && p.Height >= 80 {
		if p.Slot <= 1 && a.ctx != nil {
			runtime.WindowSetSize(a.ctx, p.Width, p.Height)
		} else if p.Slot > 1 && a.hub != nil {
			a.hub.SendToOverlay(p.Slot, "overlay_resize", map[string]any{"width": p.Width, "height": p.Height})
		}
	}
}

func (a *App) shutdown(ctx context.Context) {
	if a.cancel != nil {
		a.cancel()
	}
	if a.slot == 1 {
		a.stopAllSatellites()
		if a.hub != nil {
			a.hub.Stop(ctx)
		}
		return
	}
	a.satWsMu.Lock()
	if a.satWsConn != nil {
		_ = a.satWsConn.Close()
		a.satWsConn = nil
	}
	a.satWsMu.Unlock()
}

// --- RPC methods exposed to the embedded Wails frontend ---

func (a *App) GetSlot() int { return a.slot }

func (a *App) GetAppInfo() AppInfo {
	a.mu.Lock()
	errMsg, sc := a.hubErr, a.lockShortcut
	a.mu.Unlock()
	port := 47391
	if a.cfgStore != nil {
		port = a.cfgStore.Get().WSPort
	}
	var satSlots []int
	if a.hub != nil {
		satSlots = a.hub.ActiveOverlaySlots()
	}
	return AppInfo{
		Version: AppVersion, Port: port, HubError: errMsg,
		LockShortcut: sc, LockLabel: keywatcher.FormatLockShortcut(sc),
		WebappURL: WebappBaseURL, ActiveSatSlots: satSlots,
	}
}

func (a *App) GetConfig() config.Config {
	if a.cfgStore == nil {
		return config.Config{}
	}
	cfg := a.cfgStore.Get()
	if a.keyWatcher != nil {
		cfg.WatchKeys = a.keyWatcher.ActiveKeys()
	}
	return cfg
}

func (a *App) GetStatus() ws.Status {
	if a.hub == nil {
		return ws.Status{}
	}
	return a.hub.Status()
}

func (a *App) GetActiveWatchKeys() []string {
	if a.keyWatcher == nil {
		return []string{}
	}
	return a.keyWatcher.ActiveKeys()
}

func (a *App) GetTailerStats() tailer.Stats {
	if a.tailer == nil {
		return tailer.Stats{}
	}
	return a.tailer.Stats()
}

func (a *App) GetWSLogs() []ws.LogEntry {
	if a.hub == nil {
		return []ws.LogEntry{}
	}
	return a.hub.Logs()
}

func (a *App) GetWSLogStats() ws.LogStats {
	if a.hub == nil {
		return ws.LogStats{}
	}
	return a.hub.LogStats()
}

func (a *App) ClearWSLogs() {
	if a.hub != nil {
		a.hub.ClearLogs()
	}
}

func (a *App) CheckChatLog(path string) ChatLogStatus {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return ChatLogStatus{}
	}
	info, err := os.Stat(clean)
	if err != nil || info.IsDir() {
		return ChatLogStatus{Path: clean, Exists: false}
	}
	return ChatLogStatus{Path: clean, Exists: true, Size: info.Size()}
}

func (a *App) OpenWebapp() error {
	if a.cfgStore == nil || a.ctx == nil {
		return errors.New("app not initialized")
	}
	cfg := a.cfgStore.Get()
	runtime.BrowserOpenURL(a.ctx, BuildWebappPairingURL(cfg.WSToken, cfg.WSPort))
	return nil
}

func (a *App) RegenerateWSToken() (config.Config, error) {
	if a.cfgStore == nil {
		return config.Config{}, errors.New("config store not initialized")
	}
	next, err := a.cfgStore.RegenerateToken()
	if err != nil {
		return a.GetConfig(), err
	}
	if a.hub != nil {
		a.hub.SetToken(next.WSToken)
	}
	return a.GetConfig(), nil
}

func (a *App) SaveConfig(next config.Config) (config.Config, error) {
	if a.cfgStore == nil {
		return config.Config{}, errors.New("config store not initialized")
	}
	next.WatchKeys = nil
	if err := a.cfgStore.Save(next); err != nil {
		return a.GetConfig(), err
	}
	saved := a.GetConfig()
	if a.fsGuard != nil {
		a.fsGuard.SetBaseDir(saved.SavedSessionsDir)
	}
	if a.tailer != nil {
		a.tailer.SetPath(saved.ChatLogPath)
	}
	sc := keywatcher.NormalizeLockShortcut(saved.LockShortcut)
	a.mu.Lock()
	a.lockShortcut = sc
	a.mu.Unlock()
	if a.keyWatcher != nil {
		a.keyWatcher.SetLockShortcut(sc)
	}
	lbl := keywatcher.FormatLockShortcut(sc)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "parser:lock_shortcut", map[string]any{"shortcut": sc, "label": lbl})
	}
	if a.hub != nil {
		a.hub.BroadcastOverlays("overlay_lock_shortcut", map[string]any{"shortcut": sc, "label": lbl})
	}
	return saved, nil
}

func (a *App) PickChatLog() string {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Select Entropia Universe chat.log",
		Filters: []runtime.FileFilter{{DisplayName: "Log files (*.log)", Pattern: "*.log"}},
	})
	if err != nil {
		return ""
	}
	return path
}

func (a *App) PickBackupDir() string {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "Select Session Backups Folder"})
	if err != nil {
		return ""
	}
	return dir
}

func (a *App) OpenBackupDir(dir string) error {
	clean := strings.TrimSpace(dir)
	if clean == "" && a.cfgStore != nil {
		clean = a.cfgStore.Get().SavedSessionsDir
	}
	if clean == "" {
		return errors.New("no backup folder configured")
	}
	if err := os.MkdirAll(clean, 0o755); err != nil {
		return err
	}
	return exec.Command("explorer.exe", clean).Start()
}

func (a *App) SendOverlayClick(action string) {
	if action == "" {
		return
	}
	if a.slot > 1 {
		a.sendSatelliteWS("overlay_click", map[string]any{"action": action})
		return
	}
	if a.hub != nil {
		a.hub.SendToRole("tracker", "overlay_click", map[string]any{"slot": 1, "action": action})
	}
}

func (a *App) QuitApp() {
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}
