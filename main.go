package main

import (
	"embed"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/desktop"
	"github.com/wailsapp/wails/v3/pkg/application"
	"gopkg.in/yaml.v3"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/config.yml
var buildConfig []byte

//go:embed build/release/tool-versions.json
var toolVersionsConfig []byte

func loadBuildInfo() (desktop.BuildInfo, error) {
	var config struct {
		Info    desktop.BuildInfo
		Updates struct {
			PublicKey string `yaml:"publicKey"`
		}
	}
	if err := yaml.Unmarshal(buildConfig, &config); err != nil {
		return desktop.BuildInfo{}, err
	}
	config.Info.UpdatePublicKey = config.Updates.PublicKey

	var pins struct {
		YtDlp  string `json:"yt-dlp"`
		FFmpeg string `json:"ffmpeg"`
		Deno   string `json:"deno"`
	}
	if err := json.Unmarshal(toolVersionsConfig, &pins); err != nil {
		return desktop.BuildInfo{}, err
	}
	ytDlp := strings.TrimSpace(pins.YtDlp)
	ffmpeg := strings.TrimSpace(pins.FFmpeg)
	deno := strings.TrimSpace(pins.Deno)
	if ytDlp == "" || ffmpeg == "" || deno == "" {
		return desktop.BuildInfo{}, errors.New("build/release/tool-versions.json is missing required tool versions")
	}
	config.Info.BundledTools = map[string]string{
		"yt-dlp":  ytDlp,
		"ffmpeg":  ffmpeg,
		"ffprobe": ffmpeg,
		"deno":    deno,
	}
	return config.Info, nil
}

func main() {
	build, e := loadBuildInfo()
	if e != nil {
		log.Fatal(e)
	}
	conf, e := os.UserConfigDir()
	if e != nil {
		log.Fatal(e)
	}
	profile := filepath.Join(conf, "VidButler-Go")
	exe, e := os.Executable()
	if e != nil {
		log.Fatal(e)
	}
	tools := filepath.Join(filepath.Dir(exe), "tools")
	if runtime.GOOS == "darwin" {
		tools = filepath.Join(filepath.Dir(exe), "..", "Resources", "tools")
	}
	app, _ := desktop.NewApp(backend.New(profile, tools), profile, application.AssetFileServerFS(assets), build)
	if e := app.Run(); e != nil {
		log.Fatal(e)
	}
}
