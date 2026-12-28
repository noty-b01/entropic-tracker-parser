package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"entropic-parser/internal/config"
	"entropic-parser/internal/keywatcher"
	"entropic-parser/internal/win32"
	"entropic-parser/internal/ws"
	"github.com/gorilla/websocket"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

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

func (a *App) startupSatellite(runCtx context.Context) {
	cfg := config.LoadReadOnly()
	a.mu.Lock()
	a.lockShortcut = keywatcher.NormalizeLockShortcut(cfg.LockShortcut)
	a.mu.Unlock()

	if pos, ok := cfg.HUDPositions[fmt.Sprintf("%d", a.slot)]; ok {
		x, y := clampOrFallbackPos(a.slot, pos.X, pos.Y, 340, 160)
		runtime.WindowSetPosition(a.ctx, x, y)
	} else {
		offset := (a.slot - 1) * 70
		runtime.WindowSetPosition(a.ctx, 80+offset, 80+offset)
	}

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
	raw, err := json.Marshal(ws.Message{Type: msgType, Payload: rawPayload})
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
		a.handleSatelliteMessage(msg)
	}
}

func (a *App) handleSatelliteMessage(msg ws.Message) {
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
	case "overlay_lock_shortcut":
		var p struct {
			Shortcut string `json:"shortcut"`
			Label    string `json:"label"`
		}
		if json.Unmarshal(msg.Payload, &p) == nil {
			sc := keywatcher.NormalizeLockShortcut(p.Shortcut)
			a.mu.Lock()
			a.lockShortcut = sc
			a.mu.Unlock()
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "parser:lock_shortcut", map[string]any{
					"shortcut": sc,
					"label":    keywatcher.FormatLockShortcut(sc),
				})
			}
		}
	case "overlay_move":
		var p struct {
			Preset string `json:"preset"`
		}
		if json.Unmarshal(msg.Payload, &p) == nil {
			a.moveLocalWindowToPreset(p.Preset)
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
	}
}
