package config

import (
	"path/filepath"
	"testing"
)

func TestConfigLoadSaveAndRegenerate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "EntropicTracker", "config.json")
	store, err := LoadFromPath(path)
	if err != nil {
		t.Fatalf("LoadFromPath failed: %v", err)
	}
	cfg := store.Get()
	if cfg.WSPort != defaultWSPort || len(cfg.WSToken) != 32 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.LockShortcut != DefaultLockShortcut {
		t.Fatalf("expected default lock shortcut %q, got %q", DefaultLockShortcut, cfg.LockShortcut)
	}

	// Alphabetic or invalid shortcut normalizes back to default
	cfg.LockShortcut = "ctrl+shift+l"
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if store.Get().LockShortcut != DefaultLockShortcut {
		t.Fatalf("expected normalized default lock shortcut")
	}

	cfg.LockShortcut = "ctrl+shift+f10"
	_ = store.Save(cfg)
	if store.Get().LockShortcut != "ctrl+shift+f10" {
		t.Fatalf("expected ctrl+shift+f10 to persist")
	}

	if err := store.SetHUDPosition(2, 120, 45); err != nil {
		t.Fatalf("SetHUDPosition failed: %v", err)
	}
	pos, ok := store.GetHUDPosition(2)
	if !ok || pos.X != 120 || pos.Y != 45 {
		t.Fatalf("unexpected HUD pos: %+v ok=%v", pos, ok)
	}

	oldTok := store.Get().WSToken
	next, err := store.RegenerateToken()
	if err != nil || next.WSToken == "" || next.WSToken == oldTok {
		t.Fatalf("RegenerateToken failed: old=%q new=%q err=%v", oldTok, next.WSToken, err)
	}
}
