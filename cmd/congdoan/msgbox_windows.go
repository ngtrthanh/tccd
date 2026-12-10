//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	user32       = syscall.NewLazyDLL("user32.dll")
	procMsgBoxW  = user32.NewProc("MessageBoxW")
	kernel32     = syscall.NewLazyDLL("kernel32.dll")
	procFreeCons = kernel32.NewProc("FreeConsole")
)

// showError displays a native dialog. Used by the windowless build, where
// there is no console to print to.
func showError(title, message string) {
	t, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	m, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		return
	}
	const mbIconError = 0x00000010
	_, _, _ = procMsgBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbIconError)
}

// detachConsole makes sure no console window is attached when the app was
// started from a shell (harmless when there is none).
func detachConsole() {
	if desktopBuild {
		_, _, _ = procFreeCons.Call()
	}
}
