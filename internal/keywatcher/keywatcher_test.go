//go:build windows

package keywatcher

import (
	"fmt"
	"testing"
)

func TestParseKeySpecAndWhitelist(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"1", "1"},
		{"F4", "f4"},
		{"num+", "num+"},
		{"shift+num+", "shift+num+"},
		{"control+alt+9", "ctrl+alt+9"},
		{"num*", "num*"},
	}
	for _, tc := range valid {
		wk, ok := parseKeySpec(tc.in)
		if !ok || wk.name != tc.want {
			t.Errorf("parseKeySpec(%q) = (%+v, %v), want %q", tc.in, wk, ok, tc.want)
		}
	}

	// Alphabetic and arbitrary keys must ALWAYS be rejected
	for _, bad := range []string{"", "a", "l", "ctrl+shift+l", "enter", "space", "mouse1", "f13"} {
		if _, ok := parseKeySpec(bad); ok {
			t.Errorf("expected parseKeySpec(%q) to be rejected", bad)
		}
	}
}

func TestSetKeysDedupeAndCap(t *testing.T) {
	w := New(nil, nil, nil)
	var req []string
	req = append(req, "a", "b", "1", "1")
	for i := 1; i <= 12; i++ {
		req = append(req, fmt.Sprintf("f%d", i))
	}
	accepted := w.SetKeys(req)
	if len(accepted) != MaxWatchedKeys {
		t.Fatalf("expected cap %d, got %d (%v)", MaxWatchedKeys, len(accepted), accepted)
	}
	w.Clear()
	if len(w.ActiveKeys()) != 0 {
		t.Fatalf("expected 0 active keys after Clear")
	}
}

func TestLockShortcutPresets(t *testing.T) {
	if got := NormalizeLockShortcut("ctrl+shift+l"); got != DefaultLockShortcut {
		t.Fatalf("alpha lock shortcut should fall back to default, got %q", got)
	}
	if got := NormalizeLockShortcut("CTRL+SHIFT+F10"); got != "ctrl+shift+f10" {
		t.Fatalf("unexpected normalized preset: %q", got)
	}
	if got := FormatLockShortcut("ctrl+shift+f11"); got != "CTRL + SHIFT + F11" {
		t.Fatalf("unexpected formatted label: %q", got)
	}
}
