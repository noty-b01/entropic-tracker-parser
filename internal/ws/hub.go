// Package ws implements the localhost-only (127.0.0.1) WebSocket hub that links
// the local components: entropic-parser (primary + optional HUD slot 2/3
// satellites), entropic-bridge (browser extension), and the Entropic Tracker web app.
//
// Security model:
//   - Binds strictly to 127.0.0.1 (never reachable from the LAN or Internet).
//   - Requires the locally generated secret token on every WebSocket upgrade
//     (verified in constant time).
//   - Enforces an explicit Origin allowlist for browser extensions, localhost,
//     and *.entropic-tracker.com.
//   - Enforces strict role separation between "bridge", "tracker", and internal "overlay" clients.
package ws

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"entropic-parser/internal/fsguard"
	"github.com/gorilla/websocket"
)

// ProtocolVersion identifies the local WebSocket protocol version reported in "hello".
const ProtocolVersion = "0.1.3"

// Message is the standard JSON envelope exchanged over the local WebSocket bus.
type Message struct {
	Type    string          `json:"type"`
	ReqID   string          `json:"reqId,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// OverlayRenderPayload carries pre-rendered HUD HTML and CSS from the web app.
type OverlayRenderPayload struct {
	Slot    int    `json:"slot,omitempty"`
	Visible *bool  `json:"visible,omitempty"`
	HTML    string `json:"html"`
	CSS     string `json:"css"`
}

// OverlayControlPayload allows the web app to toggle click-through or resize a HUD window.
type OverlayControlPayload struct {
	Slot         int   `json:"slot,omitempty"`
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
	slot int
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
	OnOverlayRender     func(p OverlayRenderPayload)
	OnOverlayControl    func(p OverlayControlPayload)
	OnOverlayConnected  func(slot int)
	OnOverlayPos        func(slot int, x int, y int)
	OnOverlayLockToggle func(corner string)
	OnStatusChange      func(s Status)
	OnWSLog             func(entry LogEntry)
	GetWatchKeys        func() []string
	OnSetWatchKeys      func(keys []string) []string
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
	ln      net.Listener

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

// Start synchronously binds 127.0.0.1:<port> so port conflicts are reported immediately.
func (h *Hub) Start() error {
	addr := fmt.Sprintf("127.0.0.1:%d", h.port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", h.handleWS)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(h.Status())
	})

	h.mu.Lock()
	h.ln = ln
	h.port = ln.Addr().(*net.TCPAddr).Port
	h.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	srv := h.srv
	h.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

// SetToken hot-swaps the required WS token and disconnects external peers so they re-auth.
func (h *Hub) SetToken(next string) {
	if strings.TrimSpace(next) == "" {
		return
	}
	var toClose []*client
	h.mu.Lock()
	h.token = next
	for c := range h.clients {
		if c.role == "bridge" || c.role == "tracker" {
			toClose = append(toClose, c)
		}
	}
	h.mu.Unlock()

	for _, c := range toClose {
		_ = c.conn.Close()
	}
	h.notifyStatus()
}

// Stop gracefully shuts down the local server and closes all active WebSocket clients.
func (h *Hub) Stop(ctx context.Context) {
	h.mu.RLock()
	srv := h.srv
	h.mu.RUnlock()
	if srv != nil {
		_ = srv.Shutdown(ctx)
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

// HasOverlay reports whether a secondary HUD satellite is connected for slot.
func (h *Hub) HasOverlay(slot int) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		if c.role == "overlay" && c.slot == slot {
			return true
		}
	}
	return false
}

// ActiveOverlaySlots returns the sorted slot numbers of connected satellites.
func (h *Hub) ActiveOverlaySlots() []int {
	h.mu.RLock()
	seen := map[int]struct{}{}
	for c := range h.clients {
		if c.role == "overlay" {
			seen[c.slot] = struct{}{}
		}
	}
	h.mu.RUnlock()
	out := make([]int, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Ints(out)
	return out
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
	h.mu.RLock()
	expectedToken := h.token
	h.mu.RUnlock()

	if subtle.ConstantTimeCompare([]byte(providedToken), []byte(expectedToken)) != 1 {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}

	role := q.Get("role")
	slot := 0
	switch role {
	case "bridge", "tracker":
	case "overlay":
		n, err := strconv.Atoi(q.Get("slot"))
		if err != nil || n < 2 || n > 3 {
			http.Error(w, "invalid overlay slot (expected 2 or 3)", http.StatusBadRequest)
			return
		}
		slot = n
	default:
		http.Error(w, "invalid role (expected bridge, tracker or overlay)", http.StatusBadRequest)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(fsguard.MaxFileBytes + 65536)

	c := &client{role: role, slot: slot, conn: conn}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()

	if role == "overlay" {
		if h.cb.OnOverlayConnected != nil {
			h.cb.OnOverlayConnected(slot)
		}
	} else {
		h.notifyStatus()
	}

	if role == "tracker" {
		watchKeys := []string{}
		if h.cb.GetWatchKeys != nil {
			watchKeys = h.cb.GetWatchKeys()
		}
		_ = h.sendToClient(c, mustMessage("hello", "", map[string]any{
			"version":         ProtocolVersion,
			"bridgeConnected": h.Status().BridgeConnected,
			"watchKeys":       watchKeys,
			"multiHud":        true,
			"maxHudSlots":     3,
		}))
	}

	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
		_ = conn.Close()
		if role != "overlay" {
			h.notifyStatus()
		}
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
