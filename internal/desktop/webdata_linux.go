package desktop

import (
	"context"
	"errors"

	"github.com/ebitengine/purego"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// GList nodes are owned by GLib. Filter the WebView's records before deleting
// because the default Linux WebKit data manager can share directories.
type websiteDataList struct {
	data uintptr
	next *websiteDataList
	_    *websiteDataList
}

func clearNativeWebData(ctx context.Context) error {
	done := make(chan error, 1)
	if err := application.InvokeSyncWithError(func() error {
		var session func() uintptr
		var managerForSession func(uintptr) uintptr
		var fetch func(uintptr, uint32, uintptr, uintptr, uintptr)
		var fetchFinish func(uintptr, uintptr, *uintptr) *websiteDataList
		var remove func(uintptr, uint32, *websiteDataList, uintptr, uintptr, uintptr)
		var removeFinish func(uintptr, uintptr, *uintptr) int32
		var name func(uintptr) string
		var prepend func(*websiteDataList, uintptr) *websiteDataList
		var freeList func(*websiteDataList)
		var unref, freeError func(uintptr)
		bind := func(symbol string, fn any) bool {
			address, err := purego.Dlsym(purego.RTLD_DEFAULT, symbol)
			if err != nil {
				return false
			}
			purego.RegisterFunc(fn, address)
			return true
		}
		var store uintptr
		switch {
		case bind("webkit_network_session_get_default", &session) && bind("webkit_network_session_get_website_data_manager", &managerForSession):
			store = managerForSession(session())
		case bind("webkit_web_context_get_default", &session) && bind("webkit_web_context_get_website_data_manager", &managerForSession):
			store = managerForSession(session())
		default:
			return errors.New("WebKitGTK data manager unavailable")
		}
		if store == 0 {
			return errors.New("WebKitGTK data store unavailable")
		}
		for symbol, fn := range map[string]any{
			"webkit_website_data_manager_fetch": &fetch, "webkit_website_data_manager_fetch_finish": &fetchFinish,
			"webkit_website_data_manager_remove": &remove, "webkit_website_data_manager_remove_finish": &removeFinish,
			"webkit_website_data_get_name": &name, "webkit_website_data_unref": &unref,
			"g_list_prepend": &prepend, "g_list_free": &freeList, "g_error_free": &freeError,
		} {
			if !bind(symbol, fn) {
				return errors.New("WebKitGTK data cleanup unavailable")
			}
		}
		const allWebsiteData = (1 << 14) - 1
		fetchCallback := purego.NewCallback(func(source, result, _ uintptr) {
			var failure uintptr
			data := fetchFinish(source, result, &failure)
			if failure != 0 {
				freeError(failure)
				done <- errors.New("could not enumerate WebKitGTK website data")
				return
			}
			var selected *websiteDataList
			for node := data; node != nil; node = node.next {
				switch name(node.data) {
				case "wails", "wails.localhost", "wails://wails":
					selected = prepend(selected, node.data)
				}
			}
			freeData := func() {
				for node := data; node != nil; node = node.next {
					unref(node.data)
				}
				freeList(data)
			}
			if selected == nil || ctx.Err() != nil {
				freeList(selected)
				freeData()
				done <- ctx.Err()
				return
			}
			removeCallback := purego.NewCallback(func(source, result, _ uintptr) {
				defer freeList(selected)
				defer freeData()
				var failure uintptr
				ok := removeFinish(source, result, &failure)
				if failure != 0 {
					freeError(failure)
				}
				if ok == 0 {
					done <- errors.New("could not clear WebKitGTK website data")
				} else {
					done <- nil
				}
			})
			remove(source, allWebsiteData, selected, 0, removeCallback, 0)
		})
		fetch(store, allWebsiteData, 0, fetchCallback, 0)
		return nil
	}); err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
