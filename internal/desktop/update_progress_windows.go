package desktop

import (
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

func nativeUpdateProgress(w *application.WebviewWindow) func(float64) {
	return func(fraction float64) {
		const (
			hrInit           = 3  // ITaskbarList::HrInit
			setProgressValue = 9  // ITaskbarList3::SetProgressValue
			setProgressState = 10 // ITaskbarList3::SetProgressState
			noProgress       = 0  // TBPF_NOPROGRESS
			progressSteps    = 10000
		)
		hwnd := w.NativeWindow()
		if hwnd == nil {
			return
		}
		if hr := w32.CoInitializeEx(windows.COINIT_APARTMENTTHREADED); int32(hr) < 0 {
			return
		}
		defer w32.CoUninitialize()
		taskbar, err := createCOMObject(&w32.CLSID_TaskbarList, &w32.IID_ITaskbarList3)
		if err != nil {
			return
		}
		defer taskbar.release()
		if result, _, _ := syscall.SyscallN(taskbar.methods[hrInit], uintptr(unsafe.Pointer(taskbar))); int32(result) < 0 {
			return
		}
		if fraction < 0 {
			syscall.SyscallN(taskbar.methods[setProgressState], uintptr(unsafe.Pointer(taskbar)), uintptr(hwnd), noProgress)
			return
		}
		completed := uintptr(fraction * progressSteps)
		if unsafe.Sizeof(uintptr(0)) == 4 {
			// The two progress arguments are ULONGLONGs, including on 32-bit Windows.
			syscall.SyscallN(taskbar.methods[setProgressValue], uintptr(unsafe.Pointer(taskbar)), uintptr(hwnd), completed, 0, progressSteps, 0)
		} else {
			syscall.SyscallN(taskbar.methods[setProgressValue], uintptr(unsafe.Pointer(taskbar)), uintptr(hwnd), completed, progressSteps)
		}
	}
}
