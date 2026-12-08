//go:build !darwin && !windows && !linux

package desktop

import (
	"context"
	"errors"
)

func clearNativeWebData(context.Context) error {
	return errors.New("WebView cleanup is unavailable on this platform")
}
