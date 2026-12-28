package ws

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"entropic-parser/internal/fsguard"
	"github.com/gorilla/websocket"
)

func TestIsAllowedOrigin(t *testing.T) {
	allowed := []string{
		"",
		"chrome-extension://abcdef",
		"moz-extension://123456",
		"http://127.0.0.1:8080",
		"http://localhost:3000",
		"https://beta.entropic-tracker.com",
		"https://dev.entropic-tracker.com",
		"https://entropic-tracker.com",
	}
	for _, o := range allowed {
		if !isAllowedOrigin(o) {
			t.Errorf("expected origin %q to be allowed", o)
		}
	}
	denied := []string{
		"https://evil.example.com",
		"https://entropic-tracker.com.evil.com",
		"http://beta.entropic-tracker.com",
	}
	for _, o := range denied {
		if isAllowedOrigin(o) {
			t.Errorf("expected origin %q to be denied", o)
		}
	}
}

func TestHubPortConflictAuthAndRoleRouting(t *testing.T) {
	rendered := false
	g := fsguard.New(t.TempDir())
	h := NewHub(0, "secret123", g, Callbacks{
		OnOverlayRender: func(p OverlayRenderPayload) { rendered = true },
	})
	if err := h.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer h.Stop(context.Background())

	port := h.Status().Port
	// Second hub on same port must fail synchronously
	h2 := NewHub(port, "secret123", g, Callbacks{})
	if err := h2.Start(); err == nil {
		h2.Stop(context.Background())
		t.Fatalf("expected second Hub.Start on port %d to fail", port)
	}

	// Wrong token rejected with 401
	badURL := fmt.Sprintf("ws://127.0.0.1:%d/ws?role=tracker&token=wrong", port)
	_, resp, err := websocket.DefaultDialer.Dial(badURL, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token, got resp=%v err=%v", resp, err)
	}

	// Valid bridge cannot trigger overlay_render
	bridgeURL := fmt.Sprintf("ws://127.0.0.1:%d/ws?role=bridge&token=secret123", port)
	bConn, _, err := websocket.DefaultDialer.Dial(bridgeURL, nil)
	if err != nil {
		t.Fatalf("bridge dial failed: %v", err)
	}
	defer bConn.Close()
	payload, _ := json.Marshal(Message{Type: "overlay_render", Payload: json.RawMessage(`{"html":"<b>x</b>"}`)})
	_ = bConn.WriteMessage(websocket.TextMessage, payload)
	time.Sleep(80 * time.Millisecond)
	if rendered {
		t.Fatalf("bridge role must not be allowed to trigger overlay_render")
	}

	// Tracker connects, receives bridge_status and hello with v0.1.3
	trackerURL := fmt.Sprintf("ws://127.0.0.1:%d/ws?role=tracker&token=secret123", port)
	tConn, _, err := websocket.DefaultDialer.Dial(trackerURL, nil)
	if err != nil {
		t.Fatalf("tracker dial failed: %v", err)
	}
	defer tConn.Close()
	gotHello := false
	for i := 0; i < 3; i++ {
		_, raw, err := tConn.ReadMessage()
		if err != nil {
			t.Fatalf("read message failed: %v", err)
		}
		if strings.Contains(string(raw), `"type":"hello"`) {
			if !strings.Contains(string(raw), ProtocolVersion) {
				t.Fatalf("expected hello with version %s, got %q", ProtocolVersion, string(raw))
			}
			gotHello = true
			break
		}
	}
	if !gotHello {
		t.Fatalf("never received hello message")
	}

	// SetToken closes existing peers and accepts only new token
	h.SetToken("rotated456")
	time.Sleep(60 * time.Millisecond)
	if _, _, err := websocket.DefaultDialer.Dial(trackerURL, nil); err == nil {
		t.Fatalf("old token should be rejected after SetToken")
	}
	newURL := fmt.Sprintf("ws://127.0.0.1:%d/ws?role=tracker&token=rotated456", port)
	tConn2, _, err := websocket.DefaultDialer.Dial(newURL, nil)
	if err != nil {
		t.Fatalf("new token should be accepted: %v", err)
	}
	_ = tConn2.Close()
}
