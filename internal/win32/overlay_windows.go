//go:build windows

// Package win32 provides lightweight Win32 window-style helpers used to keep
// Wails overlay windows always-on-top, click-through, and taskbar-clean over
// borderless/windowed games.
package win32

import (
	"sync"
	"syscall"
	"unsafe"
)

var (
	user32                = syscall.NewLazyDLL("user32.dll")
	procFindWindowW       = user32.NewProc("FindWindowW")
	procIsWindow          = user32.NewProc("IsWindow")
	procGetWindowLongPtrW = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
	procSetWindowPos      = user32.NewProc("SetWindowPos")
	procGetCursorPos      = user32.NewProc("GetCursorPos")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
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
)

var (
	hwndMu      sync.Mutex
	cachedHwnds = make(map[string]uintptr)
)

func isValidWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindow.Call(hwnd)
	return r != 0
}

// resolveHwnd returns a cached HWND for windowTitle, re-querying FindWindowW
// only if the handle has not been resolved yet or is no longer valid.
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