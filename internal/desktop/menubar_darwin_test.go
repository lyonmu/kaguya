//go:build darwin

package desktop

import (
	"testing"

	"github.com/lyonmu/kaguya/internal/power"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestMenuBarActivity(t *testing.T) {
	menu := application.NewMenu()
	defer menu.Destroy()
	bar := menuBar{
		tray:     &application.SystemTray{},
		activity: menu.Add("正在启动…"),
		awake:    menu.Add("未保持唤醒").SetHidden(true),
	}
	for _, tc := range []struct {
		status                 power.Status
		count, activity, awake string
	}{
		{power.Status{}, "", "Kaguya · 空闲", "未保持唤醒"},
		{power.Status{Tasks: 1}, "1", "Kaguya · 1 个对话进行中", "未保持唤醒"},
		{power.Status{Tasks: 2, KeepAwake: true}, "2", "Kaguya · 2 个对话进行中", "正在保持唤醒"},
		{power.Status{KeepAwake: true}, "", "Kaguya · 空闲", "正在保持唤醒"},
		{power.Status{}, "", "Kaguya · 空闲", "未保持唤醒"},
	} {
		bar.update(tc.status)
		if bar.tray.Label() != tc.count || bar.activity.Label() != tc.activity || bar.awake.Label() != tc.awake || bar.awake.Hidden() {
			t.Fatalf("status %+v: %q, %q, %q (hidden %t)", tc.status, bar.tray.Label(), bar.activity.Label(), bar.awake.Label(), bar.awake.Hidden())
		}
	}
}
