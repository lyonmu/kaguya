//go:build darwin || (linux && !android && cgo)

package desktop

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/lyonmu/kaguya/pkg"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type lifecycleWindow struct {
	application.Window
	hides, prompts int
	focused        bool
	url, html      string
}

func (w *lifecycleWindow) Hide() application.Window {
	w.hides++
	return w
}

func (w *lifecycleWindow) UnMinimise()              {}
func (w *lifecycleWindow) Show() application.Window { return w }
func (w *lifecycleWindow) Focus()                   { w.focused = true }
func (w *lifecycleWindow) ExecJS(string)            { w.prompts++ }

func (w *lifecycleWindow) SetURL(value string) application.Window  { w.url = value; return w }
func (w *lifecycleWindow) SetHTML(value string) application.Window { w.html = value; return w }

func testHost(t *testing.T, window application.Window) *Host {
	t.Helper()
	h, err := New(Options{
		Name: "Kaguya", WindowTitle: "Kaguya", APIPrefix: "/custom/v1",
		RootContext: t.Context(), Admission: pkg.NewAdmission(),
		Start:    func() (http.Handler, error) { return http.NotFoundHandler(), nil },
		Shutdown: func() {},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.window = window
	h.invoke = func(fn func()) { fn() }
	return h
}

func TestWindowCloseAndExplicitQuit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		window := &lifecycleWindow{}
		shutdowns := 0
		drained := make(chan struct{})
		host := testHost(t, window)
		host.opts.Shutdown = func() {
			shutdowns++
			<-drained
		}
		host.applicationStarted()
		synctest.Wait()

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

type menuWindow struct {
	application.Window
	minimised, visible, focused bool
}

func (w *menuWindow) UnMinimise() { w.minimised = false }
func (w *menuWindow) Show() application.Window {
	w.visible = true
	return w
}
func (w *menuWindow) Focus() { w.focused = true }

func TestMenuBarRestoresWindowUnlessQuitting(t *testing.T) {
	window := &menuWindow{minimised: true}
	host := Host{window: window}
	host.showMainWindow()
	if window.minimised || !window.visible || !window.focused {
		t.Fatal("the existing window should be restored and focused")
	}
	host.shutdownStarted.Store(true)
	window.visible, window.focused = false, false
	host.showMainWindow()
	if window.visible || window.focused {
		t.Fatal("do not reopen a window during shutdown")
	}
}

func TestQuitDuringStartup(t *testing.T) {
	for _, phase := range []string{"before-window", "before-loop", "initializing", "loop-returned"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				window := &lifecycleWindow{}
				h := testHost(t, window)
				release := make(chan struct{})
				starts, shutdowns := 0, 0
				h.opts.Start = func() (http.Handler, error) {
					starts++
					<-release
					return http.NotFoundHandler(), nil
				}
				h.opts.Shutdown = func() { shutdowns++ }
				switch phase {
				case "before-window":
					h.RequestQuit()
					synctest.Wait()
					if shutdowns != 0 || window.prompts != 0 {
						t.Fatal("touched UI before startup")
					}
					h.applicationStarted()
				case "before-loop":
					h.finishRun()
					h.applicationStarted()
				default:
					h.applicationStarted()
					h.applicationStarted()
					synctest.Wait()
					if phase == "loop-returned" {
						go h.finishRun()
					} else {
						h.RequestQuit()
					}
					synctest.Wait()
					if shutdowns != 0 || starts != 1 {
						t.Fatal("released resources before Start returned")
					}
					close(release)
				}
				h.RequestQuit()
				synctest.Wait()
				if shutdowns != 1 || !h.quitReady.Load() || h.assets.ready() || window.url != "" {
					t.Fatal("late initialization published or shutdown did not finish exactly once")
				}
				if strings.HasPrefix(phase, "before") && starts != 0 {
					t.Fatal("started after quit")
				}
			})
		})
	}
}

func TestStartupWithoutMenu(t *testing.T) {
	for _, fail := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			window := &lifecycleWindow{}
			h := testHost(t, window)
			if fail {
				h.opts.Start = func() (http.Handler, error) { return nil, errors.New("<failure>") }
			}
			h.applicationStarted()
			synctest.Wait()
			if fail {
				if h.assets.ready() || !strings.Contains(window.html, "&lt;failure&gt;") {
					t.Fatal("expected escaped failure page")
				}
			} else if !h.assets.ready() || window.url != "wails://localhost/#api-prefix=%2Fcustom%2Fv1" {
				t.Fatal("did not publish native handler")
			}
			h.finishRun()
		})
	}
}
