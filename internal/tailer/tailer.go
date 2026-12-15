// Package tailer incrementally reads newly appended lines from Entropia
// Universe's chat.log file without replaying historical logs on startup.
//
// Privacy design:
//   - Channel filtering is enforced directly inside this package before any
//     line leaves the binary over 127.0.0.1.
//   - Only timestamped [System] / [Système] lines are forwarded; Globals,
//     private messages, Society, Trade, Local, and Team chats are discarded
//     immediately in RAM (only aggregate counters are exposed for auditing).
package tailer

import (
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	pollInterval      = 100 * time.Millisecond
	maxReadChunkBytes = 4 * 1024 * 1024 // Cap per-tick read to 4 MiB for memory safety.
	maxRemainderBytes = 64 * 1024       // Cap incomplete trailing line buffer to 64 KiB.
	timestampPrefixLn = 20              // Length of "YYYY-MM-DD HH:MM:SS "
)

// allowedChannelPrefixes lists the exact chat.log channel tags forwarded to
// the local tracker (English and French Entropia Universe clients).
var allowedChannelPrefixes = [...]string{
	"[System] ",
	"[Système] ",
}

// Stats exposes aggregate in-memory line filtering counters for transparency.
type Stats struct {
	Forwarded uint64 `json:"forwarded"`
	Discarded uint64 `json:"discarded"`
}

// Tailer watches a single file path and streams allowed newly appended lines to onLine.
type Tailer struct {
	mu          sync.Mutex
	path        string
	offset      int64
	initialized bool
	remainder   string
	onLine      func(line string)
	onStats     func(stats Stats)
	forwarded   atomic.Uint64
	discarded   atomic.Uint64
}

// New creates a Tailer for path. Existing content is skipped on the first poll.
func New(path string, onLine func(line string), onStats func(stats Stats)) *Tailer {
	return &Tailer{
		path:    strings.TrimSpace(path),
		onLine:  onLine,
		onStats: onStats,
	}
}

// Stats returns the current cumulative forwarded/discarded line counters.
func (t *Tailer) Stats() Stats {
	return Stats{
		Forwarded: t.forwarded.Load(),
		Discarded: t.discarded.Load(),
	}
}

// SetPath switches the watched file path and resets the read offset.
func (t *Tailer) SetPath(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	clean := strings.TrimSpace(path)
	if clean == t.path {
		return
	}
	t.path = clean
	t.offset = 0
	t.initialized = false
	t.remainder = ""
}

// Run polls the file for new lines until ctx is cancelled.
func (t *Tailer) Run(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.pollOnce()
		}
	}
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

// hasTimestampPrefix validates the fixed "YYYY-MM-DD HH:MM:SS " header written
// by Entropia Universe so channel tags cannot be spoofed inside player messages.
func hasTimestampPrefix(line string) bool {
	if len(line) < timestampPrefixLn {
		return false
	}
	return isDigit(line[0]) && isDigit(line[1]) && isDigit(line[2]) && isDigit(line[3]) &&
		line[4] == '-' &&
		isDigit(line[5]) && isDigit(line[6]) &&
		line[7] == '-' &&
		isDigit(line[8]) && isDigit(line[9]) &&
		line[10] == ' ' &&
		isDigit(line[11]) && isDigit(line[12]) &&
		line[13] == ':' &&
		isDigit(line[14]) && isDigit(line[15]) &&
		line[16] == ':' &&
		isDigit(line[17]) && isDigit(line[18]) &&
		line[19] == ' '
}

// isAllowedLine returns true only for timestamped EN/FR System entries.
func isAllowedLine(line string) bool {
	line = strings.TrimPrefix(line, "\uFEFF")
	if !hasTimestampPrefix(line) {
		return false
	}
	channelPart := line[timestampPrefixLn:]
	for _, prefix := range allowedChannelPrefixes {
		if strings.HasPrefix(channelPart, prefix) {
			return true
		}
	}
	return false
}

// decodeChatChunk returns b as UTF-8. If the game client emits legacy
// Windows-1252/Latin-1 bytes (e.g., 0xE8 for 'è' in "[Système]"), invalid
// UTF-8 bytes are mapped to their Unicode code point rather than stripped.
func decodeChatChunk(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size == 1 {
			sb.WriteRune(rune(b[0]))
		} else {
			sb.WriteRune(r)
		}
		b = b[size:]
	}
	return sb.String()
}

func (t *Tailer) pollOnce() {
	t.mu.Lock()
	path := t.path
	initialized := t.initialized
	offset := t.offset
	t.mu.Unlock()

	if path == "" {
		return
	}

	// Fast path: stat before opening to avoid file handle churn on Windows when idle.
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	size := info.Size()

	if !initialized {
		// Jump directly to EOF on startup so historical log lines are never replayed.
		t.mu.Lock()
		if t.path == path && !t.initialized {
			t.offset = size
			t.initialized = true
		}
		t.mu.Unlock()
		return
	}

	if size == offset {
		return
	}

	readFrom := offset
	truncated := size < offset
	if truncated {
		// File was truncated or recreated by the game client.
		readFrom = 0
	}

	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	if _, err := f.Seek(readFrom, io.SeekStart); err != nil {
		return
	}

	chunk, err := io.ReadAll(io.LimitReader(f, maxReadChunkBytes))
	if err != nil || len(chunk) == 0 {
		if truncated {
			t.mu.Lock()
			if t.path == path {
				t.offset = 0
				t.remainder = ""
			}
			t.mu.Unlock()
		}
		return
	}

	t.mu.Lock()
	if t.path != path {
		// Path changed concurrently while reading; discard stale chunk.
		t.mu.Unlock()
		return
	}
	if truncated {
		t.remainder = ""
	}
	t.offset = readFrom + int64(len(chunk))

	text := t.remainder + decodeChatChunk(chunk)
	lines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		t.remainder = ""
		lines = lines[:len(lines)-1]
	} else {
		rem := lines[len(lines)-1]
		if len(rem) > maxRemainderBytes {
			rem = ""
		}
		t.remainder = rem
		lines = lines[:len(lines)-1]
	}
	t.mu.Unlock()

	var tickFwd, tickDrop uint64
	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		if isAllowedLine(line) {
			tickFwd++
			if t.onLine != nil {
				t.onLine(line)
			}
		} else {
			tickDrop++
		}
	}

	if tickFwd > 0 {
		t.forwarded.Add(tickFwd)
	}
	if tickDrop > 0 {
		t.discarded.Add(tickDrop)
	}
	if (tickFwd > 0 || tickDrop > 0) && t.onStats != nil {
		t.onStats(t.Stats())
	}
}