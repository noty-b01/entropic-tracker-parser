package ws

import (
	"time"
	"unicode/utf8"
)

const (
	maxLogEntries      = 200
	maxLogPayloadBytes = 4096
)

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
	if peer == "overlay" {
		return
	}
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
