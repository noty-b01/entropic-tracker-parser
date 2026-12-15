// Package ws implements the localhost-only (127.0.0.1) WebSocket hub that links
// the three local components: entropic-parser, entropic-bridge (browser
// extension), and the Entropic Tracker web app.
//
// Security model:
//   - Binds strictly to 127.0.0.1 (never reachable from the LAN or Internet).
//   - Requires the locally generated secret token on every WebSocket upgrade
//     (verified in constant time).
//   - Enforces an explicit Origin allowlist for browser extensions, localhost,
//     and *.entropic-tracker.com.
//   - Enforces strict role separation between "bridge" and "tracker" clients.
//   - Keeps an in-memory audit ring buffer of every JSON frame sent/received
//     so users can cross-check live traffic 1:1 against browser DevTools.
package ws

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"entropic-parser/internal/fsguard"
	"github.com/gorilla/websocket"
)

// ProtocolVersion identifies the local WebSocket protocol version reported in "hello".
const ProtocolVersion = "0.1.1"

const (
	maxLogEntries      = 200
	maxLogPayloadBytes = 4096
)

// Message is the standard JSON envelope exchanged over the local WebSocket bus.
type Message struct {
	Type    string          `json:"type"`
	ReqID   string          `json:"reqId,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// LogEntry captures a single JSON frame transmitted over 127.0.0.1.
// Entries live strictly in RAM and are never written to disk.
type LogEntry struct {
	ID        uint64 `json:"id"`
	Timestamp int64  `json:"ts"`
	Direction string `json:"dir"`  // "TX" (parser -> peer) or "RX" (peer -> parser)
	Peer      string `json:"peer"` // "tracker" or "bridge"
	Type      string `json:"type"`
	ReqID     string `json:"reqId,omitempty"`
	Bytes     int    `json:"bytes"`
	Payload   string `json:"payload"`
	Truncated bool   `json:"truncated,omitempty"`
}

// LogStats summarizes cumulative local WebSocket frame and byte counters in RAM.
type LogStats struct {
	TotalTX uint64 `json:"totalTx"`
	TotalRX uint64 `json:"totalRx"`
	BytesTX uint64 `json:"bytesTx"`
	BytesRX uint64 `json:"bytesRx"`
}

// OverlayRenderPayload carries pre-rendered HUD HTML and CSS from the web app.
type OverlayRenderPayload struct {
	HTML string `json:"html"`
	CSS  string `json:"css"`
}

// OverlayControlPayload allows the web app to toggle click-through or resize the HUD window.
type OverlayControlPayload struct {
	ClickThrough *bool `json:"clickThrough,omitempty"`
	Width        int   `json:"width,omitempty"`
	Height       int   `json:"height,omitempty"`
}

// Status reports the active port and current connection state of each local role.
type Status struct {
	Port             int  `json:"port"`
	BridgeConnected  bool `json:"bridgeConnected"`
	TrackerConnected bool `json:"trackerConnected"`
}

type client struct {
	role string
	conn *websocket.Conn
	mu   sync.Mutex
}

func (c *client) writeRaw(raw []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return c.conn.WriteMessage(websocket.TextMessage, raw)
}

// Callbacks bridges WebSocket events back into the Wails application layer.
type Callbacks struct {
	OnOverlayRender  func(p OverlayRenderPayload)
	OnOverlayControl func(p OverlayControlPayload)
	OnStatusChange   func(s Status)
	OnWSLog          func(entry LogEntry)
	GetWatchKeys     func() []string
	OnSetWatchKeys   func(keys []string) []string
}

// Hub manages localhost WebSocket connections and message routing.
type Hub struct {
	port    int
	token   string
	fs      *fsguard.Guard
	cb      Callbacks
	mu      sync.RWMutex
	clients map[*client]struct{}
	srv     *http.Server

	logMu  sync.RWMutex
	logSeq uint64
	logs   []LogEntry
	stats  LogStats
}

// NewHub initializes a localhost WebSocket hub.
func NewHub(port int, token string, fs *fsguard.Guard, cb Callbacks) *Hub {
	return &Hub{
		port:    port,
		token:   token,
		fs:      fs,
		cb:      cb,
		clients: make(map[*client]struct{}),
		logs:    make([]LogEntry, 0, maxLogEntries),
	}
}

// Start launches the localhost HTTP/WebSocket listener in a background goroutine.
func (h *Hub) Start() error {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", h.handleWS)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h.Status())
	})

	h.srv = &http.Server{
		Addr:              fmt.Sprintf("127.0.0.1:%d", h.port),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = h.srv.ListenAndServe()
	}()
	return nil
}

// Stop gracefully shuts down the local server and closes all active WebSocket clients.
func (h *Hub) Stop(ctx context.Context) {
	if h.srv != nil {
		_ = h.srv.Shutdown(ctx)
	}
	h.mu.Lock()
	for c := range h.clients {
		_ = c.conn.Close()
	}
	h.clients = make(map[*client]struct{})
	h.mu.Unlock()
}

// Status returns whether a bridge and/or tracker client is currently connected.
func (h *Hub) Status() Status {
	h.mu.RLock()
	defer h.mu.RUnlock()
	st := Status{Port: h.port}
	for c := range h.clients {
		if c.role == "bridge" {
			st.BridgeConnected = true
		} else if c.role == "tracker" {
			st.TrackerConnected = true
		}
	}
	return st
}

// Logs returns a chronological copy of the in-memory WS audit buffer.
func (h *Hub) Logs() []LogEntry {
	h.logMu.RLock()
	defer h.logMu.RUnlock()
	out := make([]LogEntry, len(h.logs))
	copy(out, h.logs)
	return out
}

// LogStats returns cumulative TX/RX frame and byte counters.
func (h *Hub) LogStats() LogStats {
	h.logMu.RLock()
	defer h.logMu.RUnlock()
	return h.stats
}

// ClearLogs empties the in-memory WS audit buffer (counters remain for the session).
func (h *Hub) ClearLogs() {
	h.logMu.Lock()
	h.logs = h.logs[:0]
	h.logMu.Unlock()
}

func truncateUTF8(b []byte, limit int) (string, bool) {
	if len(b) <= limit {
		return string(b), false
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(b[cut]) {
		cut--
	}
	return string(b[:cut]), true
}

func (h *Hub) recordLog(dir, peer string, msg Message, raw []byte) {
	payload, truncated := truncateUTF8(raw, maxLogPayloadBytes)

	h.logMu.Lock()
	h.logSeq++
	if dir == "TX" {
		h.stats.TotalTX++
		h.stats.BytesTX += uint64(len(raw))
	} else {
		h.stats.TotalRX++
		h.stats.BytesRX += uint64(len(raw))
	}
	entry := LogEntry{
		ID:        h.logSeq,
		Timestamp: time.Now().UnixMilli(),
		Direction: dir,
		Peer:      peer,
		Type:      msg.Type,
		ReqID:     msg.ReqID,
		Bytes:     len(raw),
		Payload:   payload,
		Truncated: truncated,
	}
	if len(h.logs) >= maxLogEntries {
		copy(h.logs, h.logs[1:])
		h.logs[len(h.logs)-1] = entry
	} else {
		h.logs = append(h.logs, entry)
	}
	h.logMu.Unlock()

	if h.cb.OnWSLog != nil {
		h.cb.OnWSLog(entry)
	}
}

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

// isAllowedOrigin restricts browser WebSocket upgrades to trusted origins.
func isAllowedOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	if strings.HasPrefix(origin, "chrome-extension://") ||
		strings.HasPrefix(origin, "moz-extension://") {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "http" && (host == "127.0.0.1" || host == "localhost") {
		return true
	}
	if u.Scheme == "https" && (host == "entropic-tracker.com" || strings.HasSuffix(host, ".entropic-tracker.com")) {
		return true
	}
	return false
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  8192,
	WriteBufferSize: 65536,
	CheckOrigin: func(r *http.Request) bool {
		return isAllowedOrigin(r.Header.Get("Origin"))
	},
}

func (h *Hub) handleWS(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	providedToken := q.Get("token")
	if subtle.ConstantTimeCompare([]byte(providedToken), []byte(h.token)) != 1 {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}

	role := q.Get("role")
	if role != "bridge" && role != "tracker" {
		http.Error(w, "invalid role (expected bridge or tracker)", http.StatusBadRequest)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(fsguard.MaxFileBytes + 65536)

	c := &client{role: role, conn: conn}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	h.notifyStatus()

	if role == "tracker" {
		watchKeys := []string{}
		if h.cb.GetWatchKeys != nil {
			watchKeys = h.cb.GetWatchKeys()
		}
		_ = h.sendToClient(c, mustMessage("hello", "", map[string]any{
			"version":         ProtocolVersion,
			"bridgeConnected": h.Status().BridgeConnected,
			"watchKeys":       watchKeys,
		}))
	}

	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
		_ = conn.Close()
		h.notifyStatus()
	}()

	for {
		msgType, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if msgType != websocket.TextMessage {
			continue
		}
		var msg Message
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		h.recordLog("RX", c.role, msg, raw)
		h.dispatch(c, msg)
	}
}

// dispatch enforces role-based message routing between local clients.
func (h *Hub) dispatch(sender *client, msg Message) {
	switch sender.role {
	case "bridge":
		// The browser extension is only allowed to forward inventory snapshots/errors and pongs to the tracker.
		switch msg.Type {
		case "inventory_snapshot", "inventory_error", "bridge_pong":
			h.forwardRaw("tracker", msg)
		}

	case "tracker":
		switch msg.Type {
		case "overlay_render":
			var p OverlayRenderPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.cb.OnOverlayRender != nil {
				h.cb.OnOverlayRender(p)
			}
		case "overlay_control":
			var p OverlayControlPayload
			if json.Unmarshal(msg.Payload, &p) == nil && h.cb.OnOverlayControl != nil {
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