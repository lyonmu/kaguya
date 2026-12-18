//go:build linux && !android && cgo

package desktop

import "github.com/wailsapp/wails/v3/pkg/application"

func (h *Host) configurePlatform(opts *application.Options, window *application.WebviewWindowOptions) {
	opts.Linux.ApplicationID = applicationID
	opts.Linux.DisableQuitOnLastWindowClosed = true
	window.KeyBindings = map[string]func(application.Window){
		"Ctrl+Q": func(application.Window) { h.RequestQuit() },
	}
}

func (*Host) registerPlatformEvents() {}

func (*Instance) AdoptEnvironment() {}

// Observe 在建窗前就监听断线。只有主循环启动后才消费排队的激活请求。
func (i *Instance) Observe(h *Host) {
	h.onStop = i.stopActivations
	go func() {
		lost := i.conn.Context().Done()
		select {
		case <-lost:
			h.RequestQuit()
			return
		case <-h.loopDone:
			return
		case <-h.loopReady:
		}
		for {
			select {
			case <-lost:
				h.RequestQuit()
				return
			case <-h.loopDone:
				return
			case <-i.activate:
				h.invoke(h.showMainWindow)
			}
		}
	}()
}
