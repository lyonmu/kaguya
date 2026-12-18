//go:build darwin

package desktop

import (
	"github.com/lyonmu/kaguya/internal/power"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func (h *Host) configurePlatform(opts *application.Options, _ *application.WebviewWindowOptions) {
	// 关闭窗口后保留进程，点击 Dock 图标时由 Wails 恢复隐藏的窗口。
	opts.Mac.ApplicationShouldTerminateAfterLastWindowClosed = false
}

func (h *Host) registerPlatformEvents() {
	bar := h.newMenuBar()
	h.onReady = func() { go h.watchMenuBar(bar) }
	h.onFailure = func() {
		application.InvokeAsync(func() { bar.activity.SetLabel("Kaguya 启动失败") })
	}
	h.app.Event.OnApplicationEvent(events.Mac.ApplicationDidWake, func(*application.ApplicationEvent) {
		power.Desktop.Refresh(true)
	})
}
