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
			{os.Getenv("ALLUSERSPROFILE"), "chocolatey/bin"}, {os.Getenv("ProgramData"), "chocolatey/bin"},
			{os.Getenv("ProgramFiles"), "ffmpeg/bin"},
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
	return append(paths, platformToolPaths()...)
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
