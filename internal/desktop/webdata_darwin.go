package desktop

import (
	"context"
	"errors"

	"github.com/ebitengine/purego/objc"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func clearNativeWebData(ctx context.Context) error {
	done := make(chan struct{})
	if err := application.InvokeSyncWithError(func() error {
		class := objc.ID(objc.GetClass("WKWebsiteDataStore"))
		store := class.Send(objc.RegisterName("defaultDataStore"))
		if store == 0 {
			return errors.New("WebKit data store unavailable")
		}
		types := class.Send(objc.RegisterName("allWebsiteDataTypes"))
		start := objc.ID(objc.GetClass("NSDate")).Send(objc.RegisterName("distantPast"))
		callback := objc.NewBlock(func(objc.Block) { close(done) })
		defer callback.Release()
		store.Send(objc.RegisterName("removeDataOfTypes:modifiedSince:completionHandler:"), types, start, callback)
		return nil
	}); err != nil {
		return err
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
