//go:build linux && !android && cgo

package desktop

import (
	"testing"
	"testing/synctest"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestLinuxWindowOptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := testHost(t, &lifecycleWindow{})
		var app application.Options
		var window application.WebviewWindowOptions
		h.configurePlatform(&app, &window)
		if app.Linux.ApplicationID != "com.lyonmu.kaguya" || !app.Linux.DisableQuitOnLastWindowClosed {
			t.Fatal("unexpected Linux options")
		}
		window.KeyBindings["Ctrl+Q"](nil)
		if !h.shutdownStarted.Load() {
			t.Fatal("Ctrl+Q must initiate shutdown")
		}
		h.finishRun()
	})
}
