//go:build linux && !android && cgo

package desktop

import (
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func (h *Host) configurePlatform(opts *application.Options, window *application.WebviewWindowOptions) {
	opts.Linux.ApplicationID = applicationID
	opts.Linux.DisableQuitOnLastWindowClosed = true
	window.KeyBindings = map[string]func(application.Window){
		"Ctrl+Q": func(application.Window) { h.RequestQuit() },
	}
}

func (h *Host) registerPlatformEvents() {
	// ApplicationStarted 可能早于 GTK 创建窗口。等待启动页加载完毕，
	// 否则 Wails 初始化窗口时的 SetHTML 会覆盖首次导航。
	ready := make(chan struct{})
	h.windowReady = ready
	var once sync.Once
	h.window.OnWindowEvent(events.Linux.WindowLoadFinished, func(*application.WindowEvent) {
		once.Do(func() { close(ready) })
	})
}

func (*Instance) AdoptEnvironment() {}

// Observe 在建窗前就监听断线。只有主循环启动后才消费排队的激活请求。
func (i *Instance) Observe(h *Host) {
	h.onStop = i.stopActivations
	go func() {
		lost := i.conn.Context().Done()
		ready := h.loopReady
		var requests <-chan struct{}
		for {
			select {
			case <-lost:
				h.RequestQuit()
				return
			case <-h.stopping:
				return
			case <-ready:
				ready = nil
				requests = i.activate
			case <-requests:
				h.invoke(h.showMainWindow)
			}
		}
	}()
}
