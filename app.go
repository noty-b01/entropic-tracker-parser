package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"entropic-parser/internal/config"
	"entropic-parser/internal/fsguard"
	"entropic-parser/internal/keywatcher"
	"entropic-parser/internal/tailer"
	"entropic-parser/internal/win32"
	"entropic-parser/internal/ws"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// AppWindowTitle must match the Wails window title used by Win32 overlay helpers.
const AppWindowTitle = "Entropic Parser"

// App coordinates the local config store, filesystem sandbox, chat.log tailer,
// passive weapon hotkey watcher, and localhost WebSocket hub.
type App struct {
	ctx          context.Context
	cancel       context.CancelFunc
	cfgStore     *config.Store
	fsGuard      *fsguard.Guard
	tailer       *tailer.Tailer
	keyWatcher   *keywatcher.Watcher
	hub          *ws.Hub
	mu           sync.Mutex
	clickThrough bool
}

// NewApp creates a new Wails application controller.
func NewApp() *App {
	return &App{}
}

// startup initializes all local subsystems before starting the WebSocket server
// so incoming connections never observe partially initialized components.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	runCtx, cancel := context.WithCancel(ctx)
	a.cancel = cancel

	store, err := config.Load()
	if err != nil {
		return
	}
	a.cfgStore = store
	cfg := store.Get()

	a.fsGuard = fsguard.New(cfg.SavedSessionsDir)

	a.tailer = tailer.New(
		cfg.ChatLogPath,
		func(line string) {
			if a.hub != nil {
				a.hub.SendToRole("tracker", "chat_line", map[string]any{
					"ts":   time.Now().UnixMilli(),
					"line": line,
				})
			}
		},
		func(st tailer.Stats) {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "tailer:stats", st)
			}
		},
	)

	// Option B: 0 weapon hotkeys at startup, unarmed until the web app connects
	// and explicitly declares its active weapon slots via set_watch_keys.
	a.keyWatcher = keywatcher.New(
		nil,
		func(key string) {
			if a.hub != nil {
				a.hub.SendToRole("tracker", "hotkey", map[string]any{
					"ts":  time.Now().UnixMilli(),
					"key": key,
				})
			}
		},
		func() {
			a.ToggleClickThrough()
		},
	)

	a.hub = ws.NewHub(cfg.WSPort, cfg.WSToken, a.fsGuard, ws.Callbacks{
		OnOverlayRender: func(p ws.OverlayRenderPayload) {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "overlay:render", p)
			}
		},
		OnOverlayControl: func(p ws.OverlayControlPayload) {
			if p.ClickThrough != nil {
				a.SetClickThrough(*p.ClickThrough)
			}
			if p.Width >= 300 && p.Height >= 150 && a.ctx != nil {
				runtime.WindowSetSize(a.ctx, p.Width, p.Height)
			}
		},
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

	_ = a.hub.Start()
	go a.tailer.Run(runCtx)
	go a.keyWatcher.Run(runCtx)

	// Periodically re-assert topmost Z-order so the HUD stays above borderless games.
	go func() {
		ticker := time.NewTicker(750 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				win32.KeepTopmost(AppWindowTitle)
			}
		}
	}()
}

// shutdown stops background goroutines and closes the localhost WebSocket server.
func (a *App) shutdown(ctx context.Context) {
	if a.cancel != nil {
		a.cancel()
	}
	if a.hub != nil {
		a.hub.Stop(ctx)
	}
}

// --- Methods exposed to the embedded Wails frontend ---

// GetConfig returns the current local configuration along with the live
// in-memory weapon hotkeys currently opened by the tracker web app.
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

// GetStatus returns the current local WebSocket connection status.
func (a *App) GetStatus() ws.Status {
	if a.hub == nil {
		return ws.Status{}
	}
	return a.hub.Status()
}

// GetActiveWatchKeys returns the weapon hotkeys currently opened in RAM.
func (a *App) GetActiveWatchKeys() []string {
	if a.keyWatcher == nil {
		return []string{}
	}
	return a.keyWatcher.ActiveKeys()
}

// GetTailerStats returns cumulative forwarded and discarded chat.log line counts.
func (a *App) GetTailerStats() tailer.Stats {
	if a.tailer == nil {
		return tailer.Stats{}
	}
	return a.tailer.Stats()
}

// GetWSLogs returns the in-memory ring buffer of local WebSocket frames.
func (a *App) GetWSLogs() []ws.LogEntry {
	if a.hub == nil {
		return []ws.LogEntry{}
	}
	return a.hub.Logs()
}

// GetWSLogStats returns cumulative TX/RX frame and byte counters.
func (a *App) GetWSLogStats() ws.LogStats {
	if a.hub == nil {
		return ws.LogStats{}
	}
	return a.hub.LogStats()
}

// ClearWSLogs clears the in-memory WebSocket log buffer.
func (a *App) ClearWSLogs() {
	if a.hub != nil {
		a.hub.ClearLogs()
	}
}

// SaveConfig validates, persists, and hot-reloads user settings.
// Weapon hotkeys are strictly managed by the connected web app and never saved here.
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
	return saved, nil
}

// PickChatLog opens a native file picker to select Entropia Universe's chat.log.
func (a *App) PickChatLog() string {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select Entropia Universe chat.log",
		Filters: []runtime.FileFilter{
			{DisplayName: "Log files (*.log)", Pattern: "*.log"},
		},
	})
	if err != nil {
		return ""
	}
	return path
}

// PickBackupDir opens a native folder picker for local JSON/CSV session backups.
func (a *App) PickBackupDir() string {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select Session Backups Folder",
	})
	if err != nil {
		return ""
	}
	return dir
}

// SendOverlayClick forwards an interactive HUD click action to the connected tracker web app.
func (a *App) SendOverlayClick(action string) {
	if a.hub == nil || action == "" {
		return
	}
	a.hub.SendToRole("tracker", "overlay_click", map[string]any{
		"action": action,
	})
}

// SetClickThrough enables or disables mouse click-through on the overlay window.
func (a *App) SetClickThrough(enabled bool) bool {
	a.mu.Lock()
	a.clickThrough = enabled
	a.mu.Unlock()
	win32.SetClickThrough(AppWindowTitle, enabled)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "parser:lock", enabled)
	}
	return enabled
}

// ToggleClickThrough flips the current overlay click-through state.
func (a *App) ToggleClickThrough() bool {
	a.mu.Lock()
	next := !a.clickThrough
	a.mu.Unlock()
	return a.SetClickThrough(next)
}

// ResizeOverlay resizes the overlay window while enforcing minimum dimensions.
func (a *App) ResizeOverlay(width int, height int) {
	if width < 320 {
		width = 320
	}
	if height < 140 {
		height = 140
	}
	if a.ctx != nil {
		runtime.WindowSetSize(a.ctx, width, height)
	}
}

// QuitApp terminates the Wails application cleanly.
func (a *App) QuitApp() {
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}