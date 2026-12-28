//go:build windows

// Package win32 provides lightweight Win32 window-style and positioning helpers
// used to keep Wails overlay windows always-on-top, click-through, taskbar-clean,
// and snapped cleanly within visible screen work areas.
package win32

import (
	"sync"
	"syscall"
	"unsafe"
)

var (
	user32                    = syscall.NewLazyDLL("user32.dll")
	procFindWindowW           = user32.NewProc("FindWindowW")
	procIsWindow              = user32.NewProc("IsWindow")
	procGetWindowLongPtrW     = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW     = user32.NewProc("SetWindowLongPtrW")
	procSetWindowPos          = user32.NewProc("SetWindowPos")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procGetWindowRect         = user32.NewProc("GetWindowRect")
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	procMonitorFromPoint      = user32.NewProc("MonitorFromPoint")
)

const (
	gwlExStyle      = ^uintptr(19) // GWL_EXSTYLE (-20)
	hwndTopmost     = ^uintptr(0)  // HWND_TOPMOST (-1)
	wsExTransparent = 0x00000020
	wsExToolWindow  = 0x00000080
	wsExAppWindow   = 0x00040000
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020

	spiGetWorkArea       = 0x0030
	monitorDefaultToNull = 0
)

var (
	hwndMu      sync.Mutex
	cachedHwnds = make(map[string]uintptr)
)

type winPoint struct {
	X int32
	Y int32
}

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

func isValidWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindow.Call(hwnd)
	return r != 0
}

func resolveHwnd(windowTitle string) uintptr {
	hwndMu.Lock()
	defer hwndMu.Unlock()

	if hwnd, ok := cachedHwnds[windowTitle]; ok && isValidWindow(hwnd) {
		return hwnd
	}
	titlePtr, err := syscall.UTF16PtrFromString(windowTitle)
	if err != nil {
		return 0
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd != 0 {
		cachedHwnds[windowTitle] = hwnd
	}
	return hwnd
}

// SetToolWindow marks a secondary HUD window as WS_EX_TOOLWINDOW so it stays
// out of the Windows taskbar and Alt+Tab switcher.
func SetToolWindow(windowTitle string) bool {
	hwnd := resolveHwnd(windowTitle)
	if hwnd == 0 {
		return false
	}
	exStyle, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	exStyle |= wsExToolWindow
	exStyle &^= wsExAppWindow
	procSetWindowLongPtrW.Call(hwnd, gwlExStyle, exStyle)
	procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpFrameChanged)
	return true
}

// SetClickThrough toggles WS_EX_TRANSPARENT and WS_EX_NOACTIVATE on the overlay
// window so mouse clicks pass straight through to the game when locked.
func SetClickThrough(windowTitle string, enabled bool) bool {
	hwnd := resolveHwnd(windowTitle)
	if hwnd == 0 {
		return false
	}
	exStyle, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	if enabled {
		exStyle |= wsExLayered | wsExTransparent | wsExNoActivate
	} else {
		exStyle &^= wsExTransparent | wsExNoActivate
	}
	procSetWindowLongPtrW.Call(hwnd, gwlExStyle, exStyle)
	procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpFrameChanged)
	return true
}

// KeepTopmost re-asserts HWND_TOPMOST without stealing focus from the game.
func KeepTopmost(windowTitle string) {
	hwnd := resolveHwnd(windowTitle)
	if hwnd == 0 {
		return
	}
	procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

// GetWindowSize returns the current pixel width and height of windowTitle.
func GetWindowSize(windowTitle string) (w, h int, ok bool) {
	hwnd := resolveHwnd(windowTitle)
	if hwnd == 0 {
		return 0, 0, false
	}
	var rc winRect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return 0, 0, false
	}
	return int(rc.Right - rc.Left), int(rc.Bottom - rc.Top), true
}

// WorkArea returns the primary monitor usable area excluding the taskbar.
func WorkArea() (left, top, right, bottom int, ok bool) {
	var rc winRect
	r, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&rc)), 0)
	if r == 0 {
		return 0, 0, 0, 0, false
	}
	return int(rc.Left), int(rc.Top), int(rc.Right), int(rc.Bottom), true
}

// IsPointVisible returns true if (x, y) lies inside any currently connected monitor.
func IsPointVisible(x, y int) bool {
	packed := uintptr(uint32(int32(x))) | (uintptr(uint32(int32(y))) << 32)
	hmon, _, _ := procMonitorFromPoint.Call(packed, monitorDefaultToNull)
	return hmon != 0
}

// ComputeSnapCoords calculates target (x, y) coordinates for tl/tr/bl/br/center presets.
func ComputeSnapCoords(preset string, workL, workT, workR, workB, winW, winH, margin int) (x, y int) {
	if winW < 0 {
		winW = 0
	}
	if winH < 0 {
		winH = 0
	}
	maxX := workR - winW - margin
	maxY := workB - winH - margin
	minX := workL + margin
	minY := workT + margin
	if maxX < minX {
		maxX = minX
	}
	if maxY < minY {
		maxY = minY
	}
	switch preset {
	case "tl":
		return minX, minY
	case "tr":
		return maxX, minY
	case "bl":
		return minX, maxY
	case "br":
		return maxX, maxY
	case "center":
		cx := workL + (workR-workL-winW)/2
		cy := workT + (workB-workT-winH)/2
		if cx < minX {
			cx = minX
		}
		if cy < minY {
			cy = minY
		}
		return cx, cy
	default:
		return minX, minY
	}
}

// IsCursorOver returns true if the global mouse cursor is inside windowTitle's
// bounding box on screen (works even when WS_EX_TRANSPARENT is enabled).
func IsCursorOver(windowTitle string) bool {
	hwnd := resolveHwnd(windowTitle)
	if hwnd == 0 {
		return false
	}
	var pt winPoint
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return false
	}
	var rc winRect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return false
	}
	return pt.X >= rc.Left && pt.X <= rc.Right && pt.Y >= rc.Top && pt.Y <= rc.Bottom
}
