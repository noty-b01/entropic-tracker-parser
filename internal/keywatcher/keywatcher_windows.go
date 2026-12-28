//go:build windows

// Package keywatcher passively monitors a strictly whitelisted set of weapon
// hotkeys on Windows using GetAsyncKeyState.
//
// Security design:
//   - Zero keys watched at startup: keys are only registered in RAM when an
//     authenticated tracker session explicitly opens them via SetKeys, and are
//     immediately cleared when the tracker disconnects.
//   - Hard-coded whitelist: ONLY top-row digits [0-9], numpad keys [num0-num9,
//     num*, num+, num-, num., num/], and function keys [f1-f12] (with optional
//     ctrl/shift/alt modifiers) can ever be watched.
//   - Hard cap of MaxWatchedKeys (12) simultaneous slots.
//   - Alphabetic keys are NEVER accepted, monitored, or transmitted.
//   - The local overlay lock toggle defaults to Ctrl+Shift+F12 (configurable
//     among non-alphabetic F9-F12 presets) and never leaves the binary.
package keywatcher

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// MaxWatchedKeys caps the number of active weapon hotkey bindings.
const MaxWatchedKeys = 12

// DefaultLockShortcut is the default non-alphabetic click-through toggle.
const DefaultLockShortcut = "ctrl+shift+f12"

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
)

const (
	vkShift   = 0x10
	vkControl = 0x11
	vkAlt     = 0x12
)

var allowedLockShortcuts = map[string]int{
	"ctrl+shift+f9":  0x78, // VK_F9
	"ctrl+shift+f10": 0x79, // VK_F10
	"ctrl+shift+f11": 0x7A, // VK_F11
	"ctrl+shift+f12": 0x7B, // VK_F12
}

// NormalizeLockShortcut validates and normalizes a lock toggle preset.
func NormalizeLockShortcut(raw string) string {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := allowedLockShortcuts[clean]; ok {
		return clean
	}
	return DefaultLockShortcut
}

// FormatLockShortcut formats a normalized preset for UI display (e.g. "CTRL + SHIFT + F12").
func FormatLockShortcut(raw string) string {
	norm := NormalizeLockShortcut(raw)
	parts := strings.Split(norm, "+")
	for i, p := range parts {
		parts[i] = strings.ToUpper(p)
	}
	return strings.Join(parts, " + ")
}

var allowedKeys = buildAllowedKeys()

func buildAllowedKeys() map[string]int {
	m := map[string]int{
		"num*": 0x6A,
		"num+": 0x6B,
		"num-": 0x6D,
		"num.": 0x6E,
		"num/": 0x6F,
	}
	for i := 0; i <= 9; i++ {
		d := strconv.Itoa(i)
		m[d] = 0x30 + i
		m["num"+d] = 0x60 + i
	}
	for i := 1; i <= 12; i++ {
		m["f"+strconv.Itoa(i)] = 0x6F + i
	}
	return m
}

type watchedKey struct {
	name  string
	vk    int
	ctrl  bool
	shift bool
	alt   bool
	down  bool
}

// parseKeySpec normalizes a user hotkey string and validates it against allowedKeys.
func parseKeySpec(raw string) (watchedKey, bool) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return watchedKey{}, false
	}

	const plusToken = "__NUMPLUS__"
	clean = strings.ReplaceAll(clean, "num+", plusToken)
	parts := strings.Split(clean, "+")

	var ctrl, shift, alt bool
	var base string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == plusToken {
			p = "num+"
		}
		switch p {
		case "":
			continue
		case "ctrl", "control":
			ctrl = true
		case "shift":
			shift = true
		case "alt":
			alt = true
		default:
			if base != "" {
				return watchedKey{}, false
			}
			base = p
		}
	}

	vk, ok := allowedKeys[base]
	if !ok {
		return watchedKey{}, false
	}

	norm := make([]string, 0, 4)
	if ctrl {
		norm = append(norm, "ctrl")
	}
	if shift {
		norm = append(norm, "shift")
	}
	if alt {
		norm = append(norm, "alt")
	}
	norm = append(norm, base)

	return watchedKey{
		name:  strings.Join(norm, "+"),
		vk:    vk,
		ctrl:  ctrl,
		shift: shift,
		alt:   alt,
	}, true
}

// Watcher polls configured weapon hotkeys and invokes callbacks on rising edges.
type Watcher struct {
	mu           sync.Mutex
	keys         []watchedKey
	listening    bool
	lockShortcut string
	lockVK       int
	lockComboDn  bool
	onKey        func(key string)
	onToggleLock func()
}

// New constructs a Watcher with listening disabled and zero initial keys.
func New(keys []string, onKey func(key string), onToggleLock func()) *Watcher {
	w := &Watcher{
		lockShortcut: DefaultLockShortcut,
		lockVK:       allowedLockShortcuts[DefaultLockShortcut],
		onKey:        onKey,
		onToggleLock: onToggleLock,
	}
	if len(keys) > 0 {
		w.SetKeys(keys)
	}
	return w
}

// SetLockShortcut switches the local click-through shortcut among F9-F12 presets.
func (w *Watcher) SetLockShortcut(raw string) string {
	norm := NormalizeLockShortcut(raw)
	w.mu.Lock()
	if w.lockShortcut != norm {
		w.lockShortcut = norm
		w.lockVK = allowedLockShortcuts[norm]
		w.lockComboDn = false
	}
	w.mu.Unlock()
	return norm
}

// LockShortcut returns the active normalized lock toggle preset.
func (w *Watcher) LockShortcut() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lockShortcut
}

// SetListening enables or disables polling of weapon hotkeys.
func (w *Watcher) SetListening(enabled bool) {
	w.mu.Lock()
	w.listening = enabled
	if !enabled {
		for i := range w.keys {
			w.keys[i].down = false
		}
	}
	w.mu.Unlock()
}

// IsListening reports whether weapon hotkey polling is currently armed.
func (w *Watcher) IsListening() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.listening
}

// SetKeys filters requested key specs against the hard-coded whitelist,
// deduplicates them, caps the list at MaxWatchedKeys, and returns accepted specs.
func (w *Watcher) SetKeys(names []string) []string {
	seen := make(map[string]struct{}, MaxWatchedKeys)
	next := make([]watchedKey, 0, MaxWatchedKeys)
	accepted := make([]string, 0, MaxWatchedKeys)

	for _, raw := range names {
		if len(next) >= MaxWatchedKeys {
			break
		}
		wk, ok := parseKeySpec(raw)
		if !ok {
			continue
		}
		if _, dup := seen[wk.name]; dup {
			continue
		}
		seen[wk.name] = struct{}{}
		next = append(next, wk)
		accepted = append(accepted, wk.name)
	}

	w.mu.Lock()
	w.keys = next
	w.mu.Unlock()
	return accepted
}

// Clear removes all active weapon hotkeys from RAM and disarms listening.
func (w *Watcher) Clear() {
	w.mu.Lock()
	w.keys = nil
	w.listening = false
	w.mu.Unlock()
}

// ActiveKeys returns a snapshot of the currently watched canonical key specs.
func (w *Watcher) ActiveKeys() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, len(w.keys))
	for i, k := range w.keys {
		out[i] = k.name
	}
	return out
}

func isKeyDown(vk int) bool {
	r, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return (r & 0x8000) != 0
}

// Run polls the keyboard state every 35 ms until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) {
	ticker := time.NewTicker(35 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.poll()
		}
	}
}

func (w *Watcher) poll() {
	ctrlDown := isKeyDown(vkControl)
	shiftDown := isKeyDown(vkShift)
	altDown := isKeyDown(vkAlt)

	w.mu.Lock()
	comboDown := ctrlDown && shiftDown && !altDown && isKeyDown(w.lockVK)
	fireLock := comboDown && !w.lockComboDn
	w.lockComboDn = comboDown

	var triggered []string
	if w.listening && len(w.keys) > 0 {
		for i := range w.keys {
			k := &w.keys[i]
			down := isKeyDown(k.vk) &&
				ctrlDown == k.ctrl &&
				shiftDown == k.shift &&
				altDown == k.alt
			if down && !k.down {
				triggered = append(triggered, k.name)
			}
			k.down = down
		}
	}
	w.mu.Unlock()

	if fireLock && w.onToggleLock != nil {
		w.onToggleLock()
	}
	for _, k := range triggered {
		if w.onKey != nil {
			w.onKey(k)
		}
	}
}
