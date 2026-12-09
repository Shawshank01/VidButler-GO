package desktop

import (
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

var coCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

type comObject struct{ methods *[25]uintptr }

func createCOMObject(class, iid *syscall.GUID) (*comObject, error) {
	var object *comObject
	result, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(class)), 0, w32.CLSCTX_INPROC_SERVER,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&object)))
	if int32(result) < 0 {
		return nil, syscall.Errno(uint32(result))
	}
	return object, nil
}

func (o *comObject) release() {
	const release = 2 // IUnknown::Release
	syscall.SyscallN(o.methods[release], uintptr(unsafe.Pointer(o)))
}
