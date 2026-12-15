//go:build windows

// Package win32 provides lightweight Win32 window-style helpers used to keep
// the Wails overlay window always-on-top and optionally click-through over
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
)

const (
	gwlExStyle      = ^uintptr(19) // GWL_EXSTYLE (-20)
	hwndTopmost     = ^uintptr(0)  // HWND_TOPMOST (-1)
	wsExTransparent = 0x00000020
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
)

var (
	hwndMu      sync.Mutex
	cachedTitle string
	cachedHwnd  uintptr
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

	if cachedHwnd != 0 && cachedTitle == windowTitle && isValidWindow(cachedHwnd) {
		return cachedHwnd
	}

	titlePtr, err := syscall.UTF16PtrFromString(windowTitle)
	if err != nil {
		return 0
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd != 0 {
		cachedTitle = windowTitle
		cachedHwnd = hwnd
	}
	return hwnd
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