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

func TestWaitForGTKWindow(t *testing.T) {
	for _, quit := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			window := &lifecycleWindow{}
			h := testHost(t, window)
			ready := make(chan struct{})
			h.windowReady = ready
			h.applicationStarted()
			synctest.Wait()
			if h.assets.ready() || window.url != "" {
				t.Fatal("navigated before the startup page loaded")
			}
			if quit {
				h.RequestQuit()
				synctest.Wait()
				if !h.quitReady.Load() || h.assets.ready() || window.prompts != 0 {
					t.Fatal("quit must not wait for or touch an uninitialised WebView")
				}
			} else {
				close(ready)
				synctest.Wait()
				if !h.assets.ready() || window.url == "" {
					t.Fatal("missing initial navigation")
				}
			}
			h.finishRun()
		})
	}
}
