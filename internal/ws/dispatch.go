package ws

import "encoding/json"

func (h *Hub) sendToClient(c *client, msg Message) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err := c.writeRaw(raw); err != nil {
		return err
	}
	h.recordLog("TX", c.role, msg, raw)
	return nil
}

func (h *Hub) notifyStatus() {
	st := h.Status()
	if h.cb.OnStatusChange != nil {
		h.cb.OnStatusChange(st)
	}
	h.SendToRole("tracker", "bridge_status", map[string]any{
		"connected": st.BridgeConnected,
	})
}

// dispatch enforces role-based message routing between local clients.
func (h *Hub) dispatch(sender *client, msg Message) {
	switch sender.role {
	case "bridge":
		// Browser extension may only forward inventory snapshots/errors and pongs to the tracker.
		switch msg.Type {
		case "inventory_snapshot", "inventory_error", "bridge_pong":
			h.forwardRaw("tracker", msg)
		}

	case "overlay":
		// Secondary HUD satellites forward interactive clicks, saved coordinates, and lock toggles.
		switch msg.Type {
		case "overlay_click":
			var p struct {
				Action string `json:"action"`
			}
			if json.Unmarshal(msg.Payload, &p) == nil && p.Action != "" {
				h.SendToRole("tracker", "overlay_click", map[string]any{
					"slot":   sender.slot,
					"action": p.Action,
				})
			}
		case "overlay_pos":
			var p struct {
				X int `json:"x"`
				Y int `json:"y"`
			}
			if json.Unmarshal(msg.Payload, &p) == nil && h.cb.OnOverlayPos != nil {
				h.cb.OnOverlayPos(sender.slot, p.X, p.Y)
			}
		case "overlay_lock_toggle":
			var p struct {
				Corner string `json:"corner"`
			}
			_ = json.Unmarshal(msg.Payload, &p)
			if h.cb.OnOverlayLockToggle != nil {
				h.cb.OnOverlayLockToggle(p.Corner)
			}
		}

	case "tracker":
		switch msg.Type {
		case "overlay_render":
			var p OverlayRenderPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.cb.OnOverlayRender != nil {
				if p.Slot <= 0 {
					p.Slot = 1
				}
				h.cb.OnOverlayRender(p)
			}
		case "overlay_control":
			var p OverlayControlPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.cb.OnOverlayControl != nil {
				if p.Slot <= 0 {
					p.Slot = 1
				}
				h.cb.OnOverlayControl(p)
			}
		case "bridge_command":
			h.forwardRaw("bridge", msg)
		case "fs_write", "fs_read", "fs_list", "fs_delete":
			h.handleFS(sender, msg)
		case "set_watch_keys":
			var p struct {
				Keys []string `json:"keys"`
			}
			if json.Unmarshal(msg.Payload, &p) == nil && h.cb.OnSetWatchKeys != nil {
				active := h.cb.OnSetWatchKeys(p.Keys)
				_ = h.sendToClient(sender, mustMessage("watch_keys", msg.ReqID, map[string]any{
					"keys": active,
				}))
			}
		}
	}
}

// handleFS executes sandboxed backup read/write/list/delete operations via fsguard.
func (h *Hub) handleFS(c *client, msg Message) {
	reply := func(ok bool, data any, err error) {
		body := map[string]any{"ok": ok}
		if data != nil {
			body["data"] = data
		}
		if err != nil {
			body["error"] = err.Error()
		}
		_ = h.sendToClient(c, mustMessage("fs_response", msg.ReqID, body))
	}

	switch msg.Type {
	case "fs_write":
		var p struct {
			Name    string `json:"name"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(msg.Payload, &p); err != nil {
			reply(false, nil, err)
			return
		}
		err := h.fs.Write(p.Name, p.Content)
		reply(err == nil, nil, err)

	case "fs_read":
		var p struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(msg.Payload, &p); err != nil {
			reply(false, nil, err)
			return
		}
		data, err := h.fs.Read(p.Name)
		reply(err == nil, data, err)

	case "fs_list":
		files, err := h.fs.List()
		reply(err == nil, files, err)

	case "fs_delete":
		var p struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(msg.Payload, &p); err != nil {
			reply(false, nil, err)
			return
		}
		err := h.fs.Delete(p.Name)
		reply(err == nil, nil, err)
	}
}

// SendToRole marshals payload and broadcasts it to every client matching role.
func (h *Hub) SendToRole(role string, msgType string, payload any) {
	h.forwardRaw(role, mustMessage(msgType, "", payload))
}

// SendToOverlay sends a message to the secondary HUD satellite(s) matching slot.
func (h *Hub) SendToOverlay(slot int, msgType string, payload any) bool {
	msg := mustMessage(msgType, "", payload)
	raw, err := json.Marshal(msg)
	if err != nil {
		return false
	}

	h.mu.RLock()
	targets := make([]*client, 0, 2)
	for c := range h.clients {
		if c.role == "overlay" && c.slot == slot {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()

	sent := false
	for _, c := range targets {
		if err := c.writeRaw(raw); err == nil {
			sent = true
		}
	}
	return sent
}

// BroadcastOverlays sends a message to all connected secondary HUD satellites.
func (h *Hub) BroadcastOverlays(msgType string, payload any) {
	msg := mustMessage(msgType, "", payload)
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}

	h.mu.RLock()
	targets := make([]*client, 0, 4)
	for c := range h.clients {
		if c.role == "overlay" {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()

	for _, c := range targets {
		_ = c.writeRaw(raw)
	}
}

func (h *Hub) forwardRaw(role string, msg Message) {
	h.mu.RLock()
	targets := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		if c.role == role {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()

	if len(targets) == 0 {
		return
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	for _, c := range targets {
		if err := c.writeRaw(raw); err == nil {
			h.recordLog("TX", c.role, msg, raw)
		}
	}
}

func mustMessage(msgType string, reqID string, payload any) Message {
	raw, _ := json.Marshal(payload)
	return Message{
		Type:    msgType,
		ReqID:   reqID,
		Payload: raw,
	}
}
