package main

import (
	"context"
	"time"

	"entropic-parser/internal/win32"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const snapMarginPx = 16

func normalizeCorner(c string) string {
	switch c {
	case "tl", "tr", "bl", "br":
		return c
	default:
		return ""
	}
}

func defaultPresetForSlot(slot int) string {
	switch slot {
	case 2:
		return "tr"
	case 3:
		return "bl"
	default:
		return "tl"
	}
}

func clampOrFallbackPos(slot, x, y, winW, winH int) (int, int) {
	if x > -10000 && y > -10000 && win32.IsPointVisible(x+20, y+20) {
		return x, y
	}
	wl, wt, wr, wb, ok := win32.WorkArea()
	if !ok {
		offset := (slot - 1) * 70
		return 80 + offset, 80 + offset
	}
	return win32.ComputeSnapCoords(defaultPresetForSlot(slot), wl, wt, wr, wb, winW, winH, snapMarginPx)
}

func (a *App) moveLocalWindowToPreset(preset string) {
	if a.ctx == nil {
		return
	}
	wl, wt, wr, wb, ok := win32.WorkArea()
	if !ok {
		return
	}
	winW, winH, szOk := win32.GetWindowSize(a.windowTitle())
	if !szOk || winW <= 0 || winH <= 0 {
		winW, winH = 460, 220
		if a.slot > 1 {
			winW, winH = 340, 160
		}
	}
	x, y := win32.ComputeSnapCoords(preset, wl, wt, wr, wb, winW, winH, snapMarginPx)
	runtime.WindowSetPosition(a.ctx, x, y)
	if a.slot == 1 {
		if a.cfgStore != nil {
			_ = a.cfgStore.SetHUDPosition(1, x, y)
		}
	} else {
		a.sendSatelliteWS("overlay_pos", map[string]any{"x": x, "y": y})
	}
}

// SnapHUD moves HUD slot 1, 2, or 3 to a corner or center preset inside the primary work area.
func (a *App) SnapHUD(slot int, preset string) error {
	switch preset {
	case "tl", "tr", "bl", "br", "center":
	default:
		preset = "tl"
	}
	if slot <= 1 {
		a.moveLocalWindowToPreset(preset)
		return nil
	}
	if a.hub != nil {
		a.hub.SendToOverlay(slot, "overlay_move", map[string]any{"preset": preset})
	}
	return nil
}

// GatherHUDs returns all active HUD windows to visible non-overlapping corners on the primary monitor.
func (a *App) GatherHUDs() error {
	_ = a.SnapHUD(1, "tl")
	_ = a.SnapHUD(2, "tr")
	_ = a.SnapHUD(3, "bl")
	return nil
}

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
			if x <= -10000 || y <= -10000 || (x == lastX && y == lastY) {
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
		a.sendSatelliteWS("overlay_lock_toggle", map[string]any{"corner": c})
		a.mu.Lock()
		cur := a.clickThrough
		a.mu.Unlock()
		return cur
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
