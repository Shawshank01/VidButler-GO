package main

import (
	"embed"
	"github.com/Shawshank01/VidButler-GO/internal/backend"
	"github.com/Shawshank01/VidButler-GO/internal/desktop"
	"github.com/wailsapp/wails/v3/pkg/application"
	"log"

	"os"
	"path/filepath"
	"runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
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
	app, _ := desktop.NewApp(backend.New(profile, tools), profile, application.AssetFileServerFS(assets))
	if e := app.Run(); e != nil {
		log.Fatal(e)
	}
}
