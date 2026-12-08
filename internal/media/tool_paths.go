package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var extraToolPaths = sync.OnceValue(func() []string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		var paths []string
		for _, candidate := range [][2]string{
			{os.Getenv("LOCALAPPDATA"), "Microsoft/WinGet/Links"}, {home, "scoop/shims"},
			{os.Getenv("ProgramData"), "chocolatey/bin"}, {os.Getenv("ProgramFiles"), "ffmpeg/bin"},
			{os.Getenv("ProgramFiles(x86)"), "ffmpeg/bin"},
		} {
			if candidate[0] != "" {
				paths = append(paths, filepath.Join(candidate[0], candidate[1]))
			}
		}
		return paths
	}
	paths := loginShellPaths()
	if home != "" {
		for _, dir := range []string{".local/bin", "bin", ".cargo/bin", ".nix-profile/bin", ".local/share/flatpak/exports/bin"} {
			paths = append(paths, filepath.Join(home, dir))
		}
	}
	paths = append(paths, "/usr/local/bin", "/usr/local/sbin", "/usr/bin", "/bin", "/usr/sbin", "/sbin")
	if runtime.GOOS == "darwin" {
		paths = append(paths, "/opt/local/bin", "/opt/local/sbin", "/opt/homebrew/bin", "/opt/homebrew/sbin", "/Library/Apple/usr/bin",
			"/opt/homebrew/opt/ffmpeg-full/bin", "/opt/homebrew/opt/ffmpeg/bin", "/usr/local/opt/ffmpeg-full/bin", "/usr/local/opt/ffmpeg/bin")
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
	} else {
		paths = append(paths, "/snap/bin", "/var/lib/flatpak/exports/bin", "/nix/var/nix/profiles/default/bin", "/run/current-system/sw/bin")
	}
	return paths
})

func loginShellPaths() []string {
	shell := os.Getenv("SHELL")
	if !filepath.IsAbs(shell) {
		shell = "/bin/sh"
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	const marker = "vidbutler-path="
	cmd := exec.CommandContext(ctx, shell, "-l", "-c", `printf '\nvidbutler-path=%s\n' "$PATH"`)
	contain(cmd)
	cmd.WaitDelay = 200 * time.Millisecond
	var output limitedOutput
	cmd.Stdout = &output
	if cmd.Run() != nil {
		return nil
	}
	for line := range strings.SplitSeq(string(output.data), "\n") {
		if paths, ok := strings.CutPrefix(line, marker); ok {
			return filepath.SplitList(paths)
		}
	}
	return nil
}

func (r *Runner) toolSearchPaths() []string {
	paths := append([]string{r.ToolsDir}, filepath.SplitList(os.Getenv("PATH"))...)
	paths = append(paths, extraToolPaths()...)
	var dirs []string
	seen := map[string]bool{}
	for _, dir := range paths {
		dir = strings.TrimSpace(dir)
		if filepath.IsAbs(dir) && !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, dir)
		}
	}
	return dirs
}
