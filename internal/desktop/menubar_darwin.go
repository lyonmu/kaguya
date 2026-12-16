//go:build darwin

package desktop

import (
	_ "embed"
	"strconv"

	"github.com/lyonmu/kaguya/internal/power"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed kaguyaTemplate.svg
var menuBarIcon []byte

type menuBar struct {
	tray     *application.SystemTray
	activity *application.MenuItem
	awake    *application.MenuItem
}

func (h *Host) newMenuBar() *menuBar {
	menu := application.NewMenu()
	activity := menu.Add("Kaguya 正在启动…").SetEnabled(false)
	awake := menu.Add("未保持唤醒").SetEnabled(false).SetHidden(true)
	menu.AddSeparator()
	menu.Add("显示主窗口").OnClick(func(*application.Context) {
		application.InvokeAsync(h.showMainWindow)
	})
	menu.AddSeparator()
	menu.Add("退出 Kaguya").OnClick(func(*application.Context) { h.RequestQuit() })
	tray := h.app.SystemTray.New().SetTemplateIcon(menuBarIcon).SetMenu(menu)
	return &menuBar{tray: tray, activity: activity, awake: awake}
}

func (h *Host) showMainWindow() {
	if h.shutdownStarted.Load() {
		return
	}
	h.window.UnMinimise()
	h.window.Show().Focus()
}

// watchMenuBar 只在状态变化时刷新，所有原生控件都在主线程更新。
func (h *Host) watchMenuBar(bar *menuBar) {
	for !h.shutdownStarted.Load() {
		status, changed := power.Desktop.WatchStatus()
		application.InvokeAsync(func() {
			if !h.shutdownStarted.Load() {
				bar.update(status)
			}
		})
		select {
		case <-h.opts.RootContext.Done():
			return
		case <-changed:
		}
	}
}

func (bar *menuBar) update(status power.Status) {
	count, activity := "", "Kaguya · 空闲"
	if status.Tasks > 0 {
		count = strconv.Itoa(status.Tasks)
		activity = "Kaguya · " + count + " 个对话进行中"
	}
	bar.tray.SetLabel(count)
	bar.activity.SetLabel(activity)
	awake := "未保持唤醒"
	if status.KeepAwake {
		awake = "正在保持唤醒"
	}
	bar.awake.SetLabel(awake).SetHidden(false)
}
