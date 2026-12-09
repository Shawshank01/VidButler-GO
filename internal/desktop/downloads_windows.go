package desktop

import (
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

var (
	classFileOpenDialog = syscall.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidFileOpenDialog   = syscall.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	// Wails' existing PickFolder role keeps the previously selected directory.
	folderPickerRole = syscall.GUID{Data1: 0x5af87399, Data2: 0xd6a3, Data3: 0x5b65, Data4: [8]byte{0xaf, 0x6e, 0x2b, 0x15, 0x91, 0xfc, 0x52, 0x52}}
)

// Wails forwards the picker title on Windows. Set the button label through IFileDialog.
func showDownloadFolderPicker(w application.Window, title, button string) (string, error) {
	return application.InvokeSyncWithResultAndError(func() (string, error) {
		hwnd := w.NativeWindow()
		if hwnd == nil {
			return "", nil
		}
		if hr := w32.CoInitializeEx(windows.COINIT_APARTMENTTHREADED); int32(hr) < 0 {
			return "", syscall.Errno(uint32(hr))
		}
		defer w32.CoUninitialize()
		return pickWindowsDownloadFolder(hwnd, title, button)
	})
}

func pickWindowsDownloadFolder(hwnd unsafe.Pointer, title, button string) (string, error) {
	const (
		// IFileDialog slots include IUnknown and IModalWindow.
		show             = 3
		setOptions       = 9
		setTitle         = 17
		setOKButtonLabel = 18
		getResult        = 20
		setClientGUID    = 24
		// IShellItem::GetDisplayName and its filesystem-path format.
		getDisplayName  = 5
		fileSystemPath  = 0x80058000
		cancelled       = 0x800704c7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)
		noChangeDir     = 0x0008
		pickFolders     = 0x0020
		forceFileSystem = 0x0040
		pathMustExist   = 0x0800
	)
	dialog, err := createCOMObject(&classFileOpenDialog, &iidFileOpenDialog)
	if err != nil {
		return "", err
	}
	defer dialog.release()
	titleText, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return "", err
	}
	buttonText, err := windows.UTF16PtrFromString(button)
	if err != nil {
		return "", err
	}
	if result, _, _ := syscall.SyscallN(dialog.methods[setOptions], uintptr(unsafe.Pointer(dialog)), noChangeDir|pickFolders|forceFileSystem|pathMustExist); int32(result) < 0 {
		return "", syscall.Errno(uint32(result))
	}
	if result, _, _ := syscall.SyscallN(dialog.methods[setTitle], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(titleText))); int32(result) < 0 {
		return "", syscall.Errno(uint32(result))
	}
	if result, _, _ := syscall.SyscallN(dialog.methods[setOKButtonLabel], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(buttonText))); int32(result) < 0 {
		return "", syscall.Errno(uint32(result))
	}
	syscall.SyscallN(dialog.methods[setClientGUID], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&folderPickerRole)))
	result, _, _ := syscall.SyscallN(dialog.methods[show], uintptr(unsafe.Pointer(dialog)), uintptr(hwnd))
	if uint32(result) == cancelled {
		return "", nil
	}
	if int32(result) < 0 {
		return "", syscall.Errno(uint32(result))
	}
	var item *comObject
	if result, _, _ := syscall.SyscallN(dialog.methods[getResult], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&item))); int32(result) < 0 {
		return "", syscall.Errno(uint32(result))
	}
	defer item.release()
	var path *uint16
	if result, _, _ := syscall.SyscallN(item.methods[getDisplayName], uintptr(unsafe.Pointer(item)), fileSystemPath, uintptr(unsafe.Pointer(&path))); int32(result) < 0 {
		return "", syscall.Errno(uint32(result))
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	return windows.UTF16PtrToString(path), nil
}

func downloadsDirectory(home string) string {
	if path, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_DONT_VERIFY); err == nil && filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(home, "Downloads")
}
