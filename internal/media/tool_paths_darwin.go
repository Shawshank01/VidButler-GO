package media

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

func platformToolPaths() []string {
	translated := false
	if runtime.GOARCH == "amd64" {
		// Rosetta reports amd64 to Go. The sysctl describes this process.
		value, _ := unix.SysctlUint32("sysctl.proc_translated")
		translated = value == 1
	}
	paths := macPackageManagerPaths(runtime.GOARCH, translated)
	paths = append(paths, "/usr/bin", "/bin", "/usr/sbin", "/sbin", "/Library/Apple/usr/bin")
	files := []string{"/etc/paths"}
	if entries, err := os.ReadDir("/etc/paths.d"); err == nil {
		for _, entry := range entries {
			if entry.Type().IsRegular() {
				files = append(files, filepath.Join("/etc/paths.d", entry.Name()))
			}
		}
	}
	for _, file := range files {
		if data, err := os.ReadFile(file); err == nil {
			paths = append(paths, strings.Split(string(data), "\n")...)
		}
	}
	return paths
}

func macPackageManagerPaths(arch string, translated bool) []string {
	macPorts := []string{"/opt/local/bin", "/opt/local/sbin"}
	appleSiliconBrew := []string{
		"/opt/homebrew/bin", "/opt/homebrew/sbin",
		"/opt/homebrew/opt/ffmpeg-full/bin", "/opt/homebrew/opt/ffmpeg/bin",
	}
	intelBrew := []string{
		"/usr/local/bin", "/usr/local/sbin",
		"/usr/local/opt/ffmpeg-full/bin", "/usr/local/opt/ffmpeg/bin",
	}
	if arch == "arm64" || translated {
		return slices.Concat(appleSiliconBrew, macPorts, intelBrew)
	}
	return slices.Concat(macPorts, intelBrew, appleSiliconBrew)
}
