package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"entropic-parser/internal/config"
	"entropic-parser/internal/fsguard"
	"entropic-parser/internal/keywatcher"
	"entropic-parser/internal/tailer"
	"entropic-parser/internal/win32"
	"entropic-parser/internal/ws"
	"github.com/gorilla/websocket"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// AppWindowTitle is the base Wails window title used by Win32 overlay helpers.
const AppWindowTitle = "Entropic Parser"

// WindowTitleForSlot returns a unique Win32 window title for each HUD slot (1..3).
func WindowTitleForSlot(slot int) string {
	if slot <= 1 {
		return AppWindowTitle
	}
	return fmt.Sprintf("%s HUD %d", AppWindowTitle, slot)
}

func normalizeCorner(c string) string {
	switch c {
	case "tl", "tr", "bl", "br":
		return c
	default:
		return ""
	}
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
		satCmds:      make(map[int]*exec.Cmd),
		satStarting:  make(map[int]time.Time),
		lastPayloads: make(map[int]ws.OverlayRenderPayload),
	}
}

func (a *App) windowTitle() string {
	return WindowTitleForSlot(a.slot)
}

// startup initializes either the full primary stack (slot 1) or the satellite client (slot 2/3).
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

	// Restore saved window position for HUD #1 if available.
	if pos, ok := store.GetHUDPosition(1); ok && pos.X > -10000 && pos.Y > -10000 {
		runtime.WindowSetPosition(a.ctx, pos.X, pos.Y)
	}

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
			a.handlePrimaryOverlayRender(p)
		},
		OnOverlayControl: func(p ws.OverlayControlPayload) {
			if p.ClickThrough != nil {
				a.SetClickThrough(*p.ClickThrough)
			}
			if p.Width >= 180 && p.Height >= 80 {
				if p.Slot <= 1 {
					if a.ctx != nil {
						runtime.WindowSetSize(a.ctx, p.Width, p.Height)
					}
				} else if a.hub != nil {
					a.hub.SendToOverlay(p.Slot, "overlay_resize", map[string]any{
						"width":  p.Width,
						"height": p.Height,
					})
				}
			}
		},
		OnOverlayConnected: func(slot int) {
			a.mu.Lock()
			locked := a.clickThrough
			corner := a.lockCorner
			a.mu.Unlock()
			if corner == "" {
				corner = "tr"
			}
			if a.hub != nil {
				a.hub.SendToOverlay(slot, "overlay_lock", map[string]any{
					"locked": locked,
					"corner": corner,
				})
			}

			a.satMu.Lock()
			cached, ok := a.lastPayloads[slot]
			a.satMu.Unlock()
			if ok && a.hub != nil {
				a.hub.SendToOverlay(slot, "overlay_render", cached)
			}
		},
		OnOverlayPos: func(slot int, x int, y int) {
			if a.cfgStore != nil && x > -10000 && y > -10000 {
				_ = a.cfgStore.SetHUDPosition(slot, x, y)
			}
		},
		OnOverlayLockToggle: func(corner string) {
			a.ToggleClickThroughAt(corner)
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
	go a.runTopmostLoop(runCtx)
	go a.runPositionWatcher(runCtx)
	go a.runLockedHoverLoop(runCtx)
}

func (a *App) handlePrimaryOverlayRender(p ws.OverlayRenderPayload) {
	slot := p.Slot
	if slot <= 0 {
		slot = 1
	}
	visible := true
	if p.Visible != nil {
		visible = *p.Visible
	}

	if slot == 1 {
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "overlay:render", p)
		}
		return
	}

	if slot < 2 || slot > 3 {
		return
	}

	if !visible || strings.TrimSpace(p.HTML) == "" {
		a.stopSatellite(slot)
		return
	}

	a.satMu.Lock()
	a.lastPayloads[slot] = p
	a.satMu.Unlock()

	if a.hub != nil && a.hub.SendToOverlay(slot, "overlay_render", p) {
		return
	}
	a.ensureSatellite(slot)
}

func (a *App) ensureSatellite(slot int) {
	a.satMu.Lock()
	if cmd, running := a.satCmds[slot]; running && cmd != nil && cmd.Process != nil {
		a.satMu.Unlock()
		return
	}
	if startedAt, ok := a.satStarting[slot]; ok && time.Since(startedAt) < 4*time.Second {
		a.satMu.Unlock()
		return
	}
	a.satStarting[slot] = time.Now()
	a.satMu.Unlock()

	exe, err := os.Executable()
	if err != nil {
		return
	}

	cmd := exec.Command(exe, fmt.Sprintf("--hud-slot=%d", slot))
	if err := cmd.Start(); err != nil {
		a.satMu.Lock()
		delete(a.satStarting, slot)
		a.satMu.Unlock()
		return
	}

	a.satMu.Lock()
	a.satCmds[slot] = cmd
	a.satMu.Unlock()

	go func(s int, c *exec.Cmd) {
		_ = c.Wait()
		a.satMu.Lock()
		if a.satCmds[s] == c {
			delete(a.satCmds, s)
		}
		delete(a.satStarting, s)
		a.satMu.Unlock()
	}(slot, cmd)
}

func (a *App) stopSatellite(slot int) {
	a.satMu.Lock()
	delete(a.lastPayloads, slot)
	delete(a.satStarting, slot)
	cmd := a.satCmds[slot]
	delete(a.satCmds, slot)
	a.satMu.Unlock()

	if a.hub != nil {
		a.hub.SendToOverlay(slot, "overlay_close", map[string]any{})
	}
	if cmd != nil && cmd.Process != nil {
		go func(c *exec.Cmd) {
			time.Sleep(250 * time.Millisecond)
			_ = c.Process.Kill()
		}(cmd)
	}
}

func (a *App) stopAllSatellites() {
	if a.hub != nil {
		a.hub.BroadcastOverlays("overlay_close", map[string]any{})
	}

	a.satMu.Lock()
	cmds := make([]*exec.Cmd, 0, len(a.satCmds))
	for s, c := range a.satCmds {
		if c != nil && c.Process != nil {
			cmds = append(cmds, c)
		}
		delete(a.satCmds, s)
	}
	a.lastPayloads = make(map[int]ws.OverlayRenderPayload)
	a.satStarting = make(map[int]time.Time)
	a.satMu.Unlock()

	if len(cmds) == 0 {
		return
	}
	time.Sleep(150 * time.Millisecond)
	for _, c := range cmds {
		_ = c.Process.Kill()
	}
}

// --- Satellite Mode (slots 2 & 3) ---

func readLocalConfigReadOnly() config.Config {
	cfg := config.Config{WSPort: 47391}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	path := filepath.Join(base, "EntropicTracker", "config.json")
	raw, err := os.ReadFile(path)
	if err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	if cfg.WSPort <= 0 || cfg.WSPort > 65535 {
		cfg.WSPort = 47391
	}
	return cfg
}

func (a *App) startupSatellite(runCtx context.Context) {
	cfg := readLocalConfigReadOnly()

	if pos, ok := cfg.HUDPositions[fmt.Sprintf("%d", a.slot)]; ok && pos.X > -10000 && pos.Y > -10000 {
		runtime.WindowSetPosition(a.ctx, pos.X, pos.Y)
	} else {
		offset := (a.slot - 1) * 70
		runtime.WindowSetPosition(a.ctx, 80+offset, 80+offset)
	}

	// Hide secondary HUDs from the Windows taskbar and Alt+Tab.
	win32.SetToolWindow(a.windowTitle())
	go func() {
		time.Sleep(250 * time.Millisecond)
		win32.SetToolWindow(a.windowTitle())
	}()

	go a.runTopmostLoop(runCtx)
	go a.runPositionWatcher(runCtx)
	go a.runLockedHoverLoop(runCtx)
	go a.runSatelliteWSLoop(runCtx, cfg.WSPort, cfg.WSToken)
}

func (a *App) sendSatelliteWS(msgType string, payload any) {
	rawPayload, _ := json.Marshal(payload)
	raw, err := json.Marshal(ws.Message{
		Type:    msgType,
		Payload: rawPayload,
	})
	if err != nil {
		return
	}

	a.satWsMu.Lock()
	conn := a.satWsConn
	if conn != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_ = conn.WriteMessage(websocket.TextMessage, raw)
	}
	a.satWsMu.Unlock()
}

func (a *App) runSatelliteWSLoop(runCtx context.Context, port int, token string) {
	qs := url.Values{}
	qs.Set("role", "overlay")
	qs.Set("slot", fmt.Sprintf("%d", a.slot))
	qs.Set("token", token)
	wsURL := fmt.Sprintf("ws://127.0.0.1:%d/ws?%s", port, qs.Encode())

	var conn *websocket.Conn
	var err error
	for attempt := 0; attempt < 15; attempt++ {
		if runCtx.Err() != nil {
			return
		}
		conn, _, err = websocket.DefaultDialer.DialContext(runCtx, wsURL, nil)
		if err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err != nil || conn == nil {
		if a.ctx != nil {
			runtime.Quit(a.ctx)
		}
		return
	}

	a.satWsMu.Lock()
	a.satWsConn = conn
	a.satWsMu.Unlock()

	defer func() {
		a.satWsMu.Lock()
		if a.satWsConn == conn {
			a.satWsConn = nil
		}
		a.satWsMu.Unlock()
		_ = conn.Close()
		// Primary disconnected or closed -> quit satellite cleanly.
		if a.ctx != nil && runCtx.Err() == nil {
			runtime.Quit(a.ctx)
		}
	}()

	for {
		msgType, raw, readErr := conn.ReadMessage()
		if readErr != nil {
			return
		}
		if msgType != websocket.TextMessage {
			continue
		}
		var msg ws.Message
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}

		switch msg.Type {
		case "overlay_render":
			var p ws.OverlayRenderPayload
			if json.Unmarshal(msg.Payload, &p) == nil && a.ctx != nil {
				runtime.EventsEmit(a.ctx, "overlay:render", p)
			}
		case "overlay_lock":
			var p struct {
				Locked bool   `json:"locked"`
				Corner string `json:"corner"`
			}
			if json.Unmarshal(msg.Payload, &p) == nil {
				a.applyLocalClickThrough(p.Locked, p.Corner)
			}
		case "overlay_resize":
			var p struct {
				Width  int `json:"width"`
				Height int `json:"height"`
			}
			if json.Unmarshal(msg.Payload, &p) == nil {
				a.ResizeOverlay(p.Width, p.Height)
			}
		case "overlay_close":
			if a.ctx != nil {
				runtime.Quit(a.ctx)
			}
			return
		}
	}
}

// --- Shared background helpers ---

func (a *App) runTopmostLoop(runCtx context.Context) {
	ticker := time.NewTicker(750 * time.Millisecond)
	defer ticker.Stop()
	title := a.windowTitle()
	for {
		select {
		case <-runCtx.Done():
			return
		case <-ticker.C:
			win32.KeepTopmost(title)
		}
	}
}

func (a *App) runPositionWatcher(runCtx context.Context) {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()

	lastX, lastY := -99999, -99999
	for {
		select {
		case <-runCtx.Done():
			return
		case <-ticker.C:
			if a.ctx == nil {
				continue
			}
			x, y := runtime.WindowGetPosition(a.ctx)
			if x <= -10000 || y <= -10000 {
				continue
			}
			if x == lastX && y == lastY {
				continue
			}
			lastX, lastY = x, y
			if a.slot == 1 {
				if a.cfgStore != nil {
					_ = a.cfgStore.SetHUDPosition(1, x, y)
				}
			} else {
				a.sendSatelliteWS("overlay_pos", map[string]any{"x": x, "y": y})
			}
		}
	}
}

func (a *App) runLockedHoverLoop(runCtx context.Context) {
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	title := a.windowTitle()
	wasHovered := false
	for {
		select {
		case <-runCtx.Done():
			return
		case <-ticker.C:
			a.mu.Lock()
			locked := a.clickThrough
			a.mu.Unlock()
			if !locked {
				if wasHovered {
					wasHovered = false
					if a.ctx != nil {
						runtime.EventsEmit(a.ctx, "parser:locked_hover", false)
					}
				}
				continue
			}
			hovered := win32.IsCursorOver(title)
			if hovered != wasHovered {
				wasHovered = hovered
				if a.ctx != nil {
					runtime.EventsEmit(a.ctx, "parser:locked_hover", hovered)
				}
			}
		}
	}
}

// shutdown stops background goroutines, closes satellites, and stops the local WS server.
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

// --- Methods exposed to the embedded Wails frontend ---

// GetSlot returns the HUD slot number hosted by this window (1=primary, 2-3=satellite).
func (a *App) GetSlot() int {
	return a.slot
}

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
	if action == "" {
		return
	}
	if a.slot > 1 {
		a.sendSatelliteWS("overlay_click", map[string]any{
			"action": action,
		})
		return
	}
	if a.hub == nil {
		return
	}
	a.hub.SendToRole("tracker", "overlay_click", map[string]any{
		"slot":   1,
		"action": action,
	})
}

func (a *App) applyLocalClickThrough(enabled bool, corner string) bool {
	c := normalizeCorner(corner)
	a.mu.Lock()
	a.clickThrough = enabled
	if c != "" {
		a.lockCorner = c
	}
	if a.lockCorner == "" {
		a.lockCorner = "tr"
	}
	effCorner := a.lockCorner
	a.mu.Unlock()

	win32.SetClickThrough(a.windowTitle(), enabled)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "parser:lock", map[string]any{
			"locked": enabled,
			"corner": effCorner,
		})
		if !enabled {
			runtime.EventsEmit(a.ctx, "parser:locked_hover", false)
		}
	}
	return enabled
}

func (a *App) setClickThroughWithCorner(enabled bool, corner string) bool {
	a.applyLocalClickThrough(enabled, corner)
	if a.slot == 1 && a.hub != nil {
		a.mu.Lock()
		effCorner := a.lockCorner
		a.mu.Unlock()
		a.hub.BroadcastOverlays("overlay_lock", map[string]any{
			"locked": enabled,
			"corner": effCorner,
		})
	}
	return enabled
}

// SetClickThrough enables or disables mouse click-through on all active HUD windows.
func (a *App) SetClickThrough(enabled bool) bool {
	return a.setClickThroughWithCorner(enabled, "")
}

// ToggleClickThrough flips the click-through lock state across all active HUD windows.
func (a *App) ToggleClickThrough() bool {
	return a.ToggleClickThroughAt("")
}

// ToggleClickThroughAt flips click-through and remembers the corner where lock was triggered.
func (a *App) ToggleClickThroughAt(corner string) bool {
	c := normalizeCorner(corner)
	if a.slot > 1 {
		a.sendSatelliteWS("overlay_lock_toggle", map[string]any{
			"corner": c,
		})
		return a.clickThrough
	}
	a.mu.Lock()
	next := !a.clickThrough
	if c != "" {
		a.lockCorner = c
	}
	effCorner := a.lockCorner
	a.mu.Unlock()
	return a.setClickThroughWithCorner(next, effCorner)
}

// ResizeOverlay resizes the overlay window while enforcing minimum dimensions.
func (a *App) ResizeOverlay(width int, height int) {
	if width < 180 {
		width = 180
	}
	if height < 80 {
		height = 80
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