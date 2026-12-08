package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func hasPackageIdentity() bool {
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentPackageFullName")
	var length uint32
	code, _, _ := proc.Call(uintptr(unsafe.Pointer(&length)), 0)
	return code == uintptr(windows.ERROR_INSUFFICIENT_BUFFER)
}
