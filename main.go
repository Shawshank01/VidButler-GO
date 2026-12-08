package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/desktop"
	"github.com/wailsapp/wails/v3/pkg/application"
	"gopkg.in/yaml.v3"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/config.yml
var buildConfig []byte

func loadBuildInfo() (desktop.BuildInfo, error) {
	var config struct {
		Info    desktop.BuildInfo
		Updates struct {
			PublicKey string `yaml:"publicKey"`
		}
	}
	err := yaml.Unmarshal(buildConfig, &config)
	config.Info.UpdatePublicKey = config.Updates.PublicKey
	return config.Info, err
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
