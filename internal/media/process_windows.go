package media

import (
	"golang.org/x/sys/windows"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

func contain(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	c.Cancel = func() error {
		dir, e := windows.GetSystemDirectory()
		if e != nil {
			return e
		}
		kill := exec.Command(filepath.Join(dir, "taskkill.exe"), "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid))
		kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return kill.Run()
	}
}
