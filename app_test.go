package main

import (
	"strings"
	"testing"

	"entropic-parser/internal/win32"
)

func TestBuildWebappPairingURL(t *testing.T) {
	got := BuildWebappPairingURL("ab+cd/ef=12", 47392)
	want := "https://beta.entropic-tracker.com/#pair=ab%2Bcd%2Fef%3D12&port=47392"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if !strings.Contains(BuildWebappPairingURL("tok", 0), "&port=47391") {
		t.Fatalf("expected default port 47391 when invalid")
	}
}

func TestWindowTitleForSlot(t *testing.T) {
	if WindowTitleForSlot(1) != "Entropic Parser" {
		t.Fatalf("unexpected slot 1 title")
	}
	if WindowTitleForSlot(2) != "Entropic Parser HUD 2" {
		t.Fatalf("unexpected slot 2 title")
	}
	if WindowTitleForSlot(3) != "Entropic Parser HUD 3" {
		t.Fatalf("unexpected slot 3 title")
	}
}

func TestComputeSnapCoords(t *testing.T) {
	x, y := win32.ComputeSnapCoords("tl", 0, 0, 1920, 1040, 400, 200, 16)
	if x != 16 || y != 16 {
		t.Fatalf("tl = (%d,%d), want (16,16)", x, y)
	}
	x, y = win32.ComputeSnapCoords("tr", 0, 0, 1920, 1040, 400, 200, 16)
	if x != 1504 || y != 16 {
		t.Fatalf("tr = (%d,%d), want (1504,16)", x, y)
	}
	x, y = win32.ComputeSnapCoords("br", 0, 0, 1920, 1040, 400, 200, 16)
	if x != 1504 || y != 824 {
		t.Fatalf("br = (%d,%d), want (1504,824)", x, y)
	}
	x, y = win32.ComputeSnapCoords("center", 0, 0, 1920, 1040, 400, 200, 16)
	if x != 760 || y != 420 {
		t.Fatalf("center = (%d,%d), want (760,420)", x, y)
	}
}
