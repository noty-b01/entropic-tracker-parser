package tailer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsAllowedLine(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"2026-12-28 14:22:01 [System] You inflicted 42.5 points of damage", true},
		{"\uFEFF2026-12-28 14:22:01 [Système] Vous avez infligé 42.5 points", true},
		{"2026-12-28 14:22:01 [Globals] Player killed Argonaut", false},
		{"2026-12-28 14:22:01 [Local] [System] spoofed message", false},
		{"2026-12-28 14:22:01 [Team] hi", false},
		{"not timestamped [System] spoofed", false},
	}
	for _, tc := range cases {
		if got := isAllowedLine(tc.line); got != tc.want {
			t.Errorf("isAllowedLine(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

func TestDecodeChatChunkWindows1252(t *testing.T) {
	raw := []byte{'[', 'S', 'y', 's', 't', 0xE8, 'm', 'e', ']', ' '}
	got := decodeChatChunk(raw)
	if got != "[Système] " {
		t.Fatalf("got %q, want %q", got, "[Système] ")
	}
}

func TestTailerSkipsHistoryAndHandlesTruncation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chat.log")
	if err := os.WriteFile(path, []byte("2026-12-28 00:00:00 [System] old line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var got []string
	tl := New(path, func(line string) { got = append(got, line) }, nil)
	tl.pollOnce() // Init at EOF
	if len(got) != 0 {
		t.Fatalf("expected 0 lines on init, got %v", got)
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("2026-12-28 14:00:01 [Local] ignored\n2026-12-28 14:00:02 [System] new hit\n")
	_ = f.Close()
	tl.pollOnce()

	if len(got) != 1 || got[0] != "2026-12-28 14:00:02 [System] new hit" {
		t.Fatalf("unexpected forwarded lines: %v", got)
	}
	st := tl.Stats()
	if st.Forwarded != 1 || st.Discarded != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}

	// Simulate truncation
	if err := os.WriteFile(path, []byte("2026-12-28 14:05:00 [System] after reset\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tl.pollOnce()
	if len(got) != 2 || got[1] != "2026-12-28 14:05:00 [System] after reset" {
		t.Fatalf("truncation recovery failed: %v", got)
	}
}
