//go:build cgo && !gtk3 && !purego

package desktop

/*
#cgo pkg-config: gtk4
#include <gtk/gtk.h>
#include <stdlib.h>

static void configureGTKWindow(void *native, const char *icons) {
    GtkWindow *window = GTK_WINDOW(native);
    GdkDisplay *display = gtk_widget_get_display(GTK_WIDGET(window));
    GtkIconTheme *theme = gtk_icon_theme_get_for_display(display);
    gtk_icon_theme_add_search_path(theme, icons);
    gtk_window_set_icon_name(window, "VidButler");

    // WebKitGTK renders select popups outside the page's CSS tree.
    GtkCssProvider *provider = gtk_css_provider_new();
    const char *css =
        "popover > contents, popover listview, popover list, popover modelbutton, popover row {"
        " background: #27272e; color: #f4f4f7; }"
        "popover row:selected, popover row:hover, popover modelbutton:hover, popover modelbutton:selected {"
        " background: #018483; color: white; }"
        "popover row:disabled, popover modelbutton:disabled { color: #a1a1aa; }";
#if GTK_CHECK_VERSION(4, 12, 0)
    gtk_css_provider_load_from_string(provider, css);
#else
    gtk_css_provider_load_from_data(provider, css, -1);
#endif
    gtk_style_context_add_provider_for_display(display, GTK_STYLE_PROVIDER(provider),
        GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);
    g_object_unref(provider);
}
*/
import "C"

import (
	"os"
	"path/filepath"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func configureWindow(win *application.WebviewWindow) {
	executable, err := os.Executable()
	if err != nil {
		return
	}
	icons := C.CString(filepath.Join(filepath.Dir(executable), "../share/vidbutler/icons"))
	defer C.free(unsafe.Pointer(icons))
	C.configureGTKWindow(win.NativeWindow(), icons)
}
