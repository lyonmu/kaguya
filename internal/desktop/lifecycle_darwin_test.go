//go:build darwin

package desktop

import (
	"testing"
	"testing/synctest"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type lifecycleWindow struct {
	application.Window
	hides, prompts int
}

func (w *lifecycleWindow) Hide() application.Window {
	w.hides++
	return w
}

func (w *lifecycleWindow) ExecJS(string) { w.prompts++ }

func TestWindowCloseAndExplicitQuit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		window := &lifecycleWindow{}
		shutdowns := 0
		drained := make(chan struct{})
		host := &Host{
			window:    window,
			startDone: make(chan struct{}),
			opts: Options{Shutdown: func() {
				shutdowns++
				<-drained
			}},
		}
		host.markStartDone()

		closeWindow := func() bool {
			event := application.NewWindowEvent()
			host.handleWindowClosing(event)
			return event.IsCancelled()
		}
		if !closeWindow() || window.hides != 1 || host.shutdownStarted.Load() || window.prompts != 0 {
			t.Fatal("closing the window should only hide it")
		}

		if host.shouldQuit() || host.shouldQuit() {
			t.Fatal("quit allowed before shutdown completed")
		}
		synctest.Wait()
		if !closeWindow() || window.hides != 1 || window.prompts != 1 || shutdowns != 1 {
			t.Fatal("closing during shutdown should preserve the quit prompt and drain once")
		}

		close(drained)
		synctest.Wait()
		if !host.shouldQuit() || closeWindow() || shutdowns != 1 {
			t.Fatal("quit and window destruction should be allowed after shutdown")
		}
	})
}
