package desktop

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const repositoryURL = "https://github.com/" + repository

type BuildInfo struct {
	Name            string            `yaml:"productName"`
	Version         string            `yaml:"version"`
	Developer       string            `yaml:"companyName"`
	UpdatePublicKey string            `yaml:"-"`
	BundledTools    map[string]string `yaml:"-"`
}

type AppInfo struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Developer    string            `json:"developer"`
	Platform     string            `json:"platform"`
	IsPackaged   bool              `json:"isPackaged"`
	IsStoreBuild bool              `json:"isStoreBuild"`
	Repository   string            `json:"repository"`
	BundledTools map[string]string `json:"bundledTools"`
}

type packaging struct {
	installed bool
	store     bool
	artifact  string
}

func detectPackaging(executable string, production bool) packaging {
	switch runtime.GOOS {
	case "darwin":
		dir := filepath.Dir(executable)
		contents := filepath.Dir(dir)
		bundle := filepath.Dir(contents)
		if filepath.Base(dir) == "MacOS" && filepath.Base(contents) == "Contents" &&
			strings.HasSuffix(bundle, ".app") && !strings.HasSuffix(bundle, ".dev.app") {
			if _, err := os.Stat(filepath.Join(contents, "Info.plist")); err == nil {
				return packaging{installed: true, artifact: ".dmg"}
			}
		}
	case "linux":
		image, mount := os.Getenv("APPIMAGE"), os.Getenv("APPDIR")
		if filepath.IsAbs(image) && filepath.IsAbs(mount) &&
			strings.HasPrefix(executable, filepath.Clean(mount)+string(filepath.Separator)) {
			if file, err := os.Stat(image); err == nil && file.Mode().IsRegular() {
				return packaging{installed: true, artifact: ".appimage"}
			}
		}
		return packaging{installed: production}
	case "windows":
		if hasPackageIdentity() {
			return packaging{installed: true, store: true}
		}
		return packaging{installed: production, artifact: ".exe"}
	}
	return packaging{}
}

func (d *Desktop) CurrentVersion() string { return d.build.Version }

func (d *Desktop) GetAppInfo(ctx context.Context) AppInfo {
	tools := maps.Clone(d.build.BundledTools)
	if len(tools) == 0 {
		tools = bundledToolVersions(ctx, d.core.Media.ToolsDir)
	}
	return AppInfo{
		Name: d.build.Name, Version: d.build.Version, Developer: d.build.Developer,
		Platform: runtime.GOOS, IsPackaged: d.packaging.installed, IsStoreBuild: d.packaging.store,
		Repository: repositoryURL, BundledTools: tools,
	}
}

var mediaTools = []string{"yt-dlp", "ffmpeg", "ffprobe", "deno"}

func bundledToolVersions(ctx context.Context, dir string) map[string]string {
	versions := make(map[string]string)
	if !filepath.IsAbs(dir) {
		return versions
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var mu sync.Mutex
	var checks sync.WaitGroup
	for _, tool := range mediaTools {
		path, err := exec.LookPath(filepath.Join(dir, tool))
		if err != nil {
			continue
		}
		checks.Go(func() {
			version, err := toolVersion(ctx, tool, path)
			if err != nil || version == "" {
				return
			}
			if tool == "ffmpeg" || tool == "ffprobe" || tool == "deno" {
				fields := strings.Fields(strings.TrimPrefix(version, tool+" "))
				if len(fields) > 0 && fields[0] == "version" {
					fields = fields[1:]
				}
				if len(fields) > 0 {
					version = fields[0]
				}
			}
			mu.Lock()
			versions[tool] = version
			mu.Unlock()
		})
	}
	checks.Wait()
	return versions
}

func toolVersion(ctx context.Context, tool, path string) (string, error) {
	flag := "--version"
	switch tool {
	case "ffmpeg", "ffprobe":
		flag = "-version"
	case "port":
		flag = "version"
	}
	cmd := exec.CommandContext(ctx, path, flag)
	cmd.WaitDelay = time.Second
	data, err := cmd.Output()
	line, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimSpace(line), err
}
