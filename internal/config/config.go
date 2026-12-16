// Package config manages persistent local settings for Entropic Parser.
// Configuration is stored exclusively in the current user's OS config directory
// with owner-only permissions (0600) and never transmitted to external servers.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const (
	defaultWSPort        = 47391
	defaultOverlayWidth  = 1100
	defaultOverlayHeight = 460
	minOverlayWidth      = 320
	minOverlayHeight     = 180
)

// WindowPos stores the last on-screen coordinates of an overlay HUD slot.
type WindowPos struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Config holds all user-editable settings and the locally generated WebSocket token.
// Weapon hotkeys are intentionally NOT persisted on disk: they are declared
// dynamically in RAM by the connected tracker web app and cleared on disconnect.
type Config struct {
	WSPort           int                  `json:"ws_port"`
	WSToken          string               `json:"ws_token"`
	ChatLogPath      string               `json:"chat_log_path"`
	SavedSessionsDir string               `json:"saved_sessions_dir"`
	WatchKeys        []string             `json:"watch_keys,omitempty"`
	OverlayWidth     int                  `json:"overlay_width"`
	OverlayHeight    int                  `json:"overlay_height"`
	HUDPositions     map[string]WindowPos `json:"hud_positions,omitempty"`
}

// Store provides thread-safe read/write access to the on-disk JSON configuration.
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

func defaultChatLogPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Documents", "Entropia Universe", "chat.log")
}

func generateToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("failed to generate local WS token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func clonePositions(src map[string]WindowPos) map[string]WindowPos {
	if len(src) == 0 {
		return map[string]WindowPos{}
	}
	out := make(map[string]WindowPos, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func defaultConfig() (Config, error) {
	tok, err := generateToken()
	if err != nil {
		return Config{}, err
	}
	return Config{
		WSPort:           defaultWSPort,
		WSToken:          tok,
		ChatLogPath:      defaultChatLogPath(),
		SavedSessionsDir: "",
		WatchKeys:        []string{},
		OverlayWidth:     defaultOverlayWidth,
		OverlayHeight:    defaultOverlayHeight,
		HUDPositions:     map[string]WindowPos{},
	}, nil
}

// Load reads config.json from the user's config directory, creating and
// normalizing missing or out-of-range fields with safe defaults.
func Load() (*Store, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	dir := filepath.Join(base, "EntropicTracker")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	cfgPath := filepath.Join(dir, "config.json")
	cfg, err := defaultConfig()
	if err != nil {
		return nil, err
	}

	if data, readErr := os.ReadFile(cfgPath); readErr == nil {
		_ = json.Unmarshal(data, &cfg)
	}

	if cfg.WSPort <= 0 || cfg.WSPort > 65535 {
		cfg.WSPort = defaultWSPort
	}
	if cfg.WSToken == "" {
		tok, tokErr := generateToken()
		if tokErr != nil {
			return nil, tokErr
		}
		cfg.WSToken = tok
	}
	cfg.WatchKeys = []string{}

	if cfg.OverlayWidth < minOverlayWidth {
		cfg.OverlayWidth = defaultOverlayWidth
	}
	if cfg.OverlayHeight < minOverlayHeight {
		cfg.OverlayHeight = defaultOverlayHeight
	}
	cfg.HUDPositions = clonePositions(cfg.HUDPositions)

	s := &Store{path: cfgPath, cfg: cfg}
	_ = s.Save(cfg)
	return s, nil
}

// Get returns a defensive copy of the current configuration.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	cp.WatchKeys = []string{}
	cp.HUDPositions = clonePositions(s.cfg.HUDPositions)
	return cp
}

// GetHUDPosition returns the saved (x, y) coordinates for the given slot if present.
func (s *Store) GetHUDPosition(slot int) (WindowPos, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pos, ok := s.cfg.HUDPositions[fmt.Sprintf("%d", slot)]
	return pos, ok
}

// SetHUDPosition updates and persists the coordinates of a single HUD slot.
func (s *Store) SetHUDPosition(slot int, x, y int) error {
	if slot < 1 || slot > 3 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cfg.HUDPositions == nil {
		s.cfg.HUDPositions = map[string]WindowPos{}
	}
	key := fmt.Sprintf("%d", slot)
	if cur, ok := s.cfg.HUDPositions[key]; ok && cur.X == x && cur.Y == y {
		return nil
	}
	s.cfg.HUDPositions[key] = WindowPos{X: x, Y: y}
	return s.writeLocked()
}

// Save updates the in-memory configuration and persists it atomically to disk.
func (s *Store) Save(next Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if next.WSPort <= 0 || next.WSPort > 65535 {
		next.WSPort = s.cfg.WSPort
	}
	if next.WSToken == "" {
		next.WSToken = s.cfg.WSToken
	}
	if len(next.HUDPositions) == 0 && len(s.cfg.HUDPositions) > 0 {
		next.HUDPositions = clonePositions(s.cfg.HUDPositions)
	} else {
		next.HUDPositions = clonePositions(next.HUDPositions)
	}
	next.WatchKeys = nil
	s.cfg = next

	return s.writeLocked()
}

func (s *Store) writeLocked() error {
	toWrite := s.cfg
	toWrite.WatchKeys = nil

	raw, err := json.MarshalIndent(toWrite, "", "  ")
	if err != nil {
		return err
	}

	dir := filepath.Dir(s.path)
	tmpFile, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()

	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	_ = os.Chmod(tmpName, 0o600)

	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}

	s.cfg.WatchKeys = []string{}
	return nil
}