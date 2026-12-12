//go:build !linux || !cgo || gtk3 || purego

package desktop

import "github.com/wailsapp/wails/v3/pkg/application"

func configureWindow(*application.WebviewWindow) {}
