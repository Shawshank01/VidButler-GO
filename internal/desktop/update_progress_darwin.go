package desktop

import (
	"github.com/ebitengine/purego/objc"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type dockSize struct{ width, height float64 }
type dockRect struct {
	x, y float64
	size dockSize
}

func nativeUpdateProgress(_ *application.WebviewWindow) func(float64) {
	var indicator, previousView objc.ID
	return func(fraction float64) {
		app := objc.ID(objc.GetClass("NSApplication")).Send(objc.RegisterName("sharedApplication"))
		tile := app.Send(objc.RegisterName("dockTile"))
		if tile == 0 {
			return
		}
		if fraction < 0 {
			if indicator != 0 {
				tile.Send(objc.RegisterName("setContentView:"), previousView)
				previousView.Send(objc.RegisterName("release"))
				indicator, previousView = 0, 0
				tile.Send(objc.RegisterName("display"))
			}
			return
		}
		if indicator == 0 {
			size := objc.Send[dockSize](tile, objc.RegisterName("size"))
			icon := objc.ID(objc.GetClass("NSImageView")).Send(objc.RegisterName("alloc"))
			icon = icon.Send(objc.RegisterName("initWithFrame:"), dockRect{size: size})
			icon.Send(objc.RegisterName("setImage:"), app.Send(objc.RegisterName("applicationIconImage")))
			indicator = objc.ID(objc.GetClass("NSProgressIndicator")).Send(objc.RegisterName("alloc"))
			indicator = indicator.Send(objc.RegisterName("initWithFrame:"), dockRect{
				x: size.width * 0.10, y: size.height * 0.10, size: dockSize{size.width * 0.80, 14},
			})
			indicator.Send(objc.RegisterName("setIndeterminate:"), false)
			indicator.Send(objc.RegisterName("setMaxValue:"), float64(1))
			icon.Send(objc.RegisterName("addSubview:"), indicator)
			previousView = tile.Send(objc.RegisterName("contentView")).Send(objc.RegisterName("retain"))
			tile.Send(objc.RegisterName("setContentView:"), icon)
			indicator.Send(objc.RegisterName("release"))
			icon.Send(objc.RegisterName("release"))
		}
		indicator.Send(objc.RegisterName("setDoubleValue:"), fraction)
		tile.Send(objc.RegisterName("display"))
	}
}
