//go:build darwin || (linux && !android && cgo)

package cmd

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/lyonmu/kaguya/internal/desktop"
	"github.com/lyonmu/kaguya/internal/global"
	serviceagent "github.com/lyonmu/kaguya/internal/service/agent"
	"github.com/lyonmu/kaguya/pkg"
	"go.uber.org/zap"
)

// desktopDrainBudget 是排空在途请求与生成任务的单次等待预算；超时只告警并
// 继续等待，不能在任务仍使用数据库时提前释放连接。
const desktopDrainBudget = 25 * time.Second

// runDesktop 启动原生窗口；业务请求经 Wails 原生通道直接进入同进程
// Gin，不创建任何入站监听端口。
func runDesktop() error {
	instance, err := desktop.AcquireInstance()
	if err != nil || instance == nil {
		return err
	}
	defer instance.Close()
	instance.AdoptEnvironment()

	rt := newAppRuntime(context.Background())
	defer rt.close()

	host, err := desktop.New(desktop.Options{
		Name:        "Kaguya",
		Description: "Kaguya 是一位冷静、理性、可靠且始终保持克制的智能助手。",
		WindowTitle: "Kaguya",
		Width:       1280,
		Height:      860,
		MinWidth:    960,
		MinHeight:   640,
		APIPrefix:   global.Cfg.RouterPrefix,
		RootContext: rt.RootContext(),
		Admission:   rt.Admission(),
		Start: func() (http.Handler, error) {
			if err := rt.init(); err != nil {
				return nil, err
			}
			ginEngine, err := pkg.NewDesktopGin(global.Cfg.Debug, global.Cfg.RouterPrefix)
			if err != nil {
				return nil, err
			}
			return rt.newEngine(ginEngine)
		},
		Shutdown: func() {
			shutdownDesktop(rt)
			instance.Close()
		},
	})
	if err != nil {
		return err
	}

	instance.Observe(host)
	// 只有实际收到的信号才能发起退出，取消监听本身不触发 RequestQuit。
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		select {
		case <-signals:
			host.RequestQuit()
		case <-rt.RootContext().Done():
		}
	}()

	return host.Run()
}

// shutdownDesktop 先停止准入并取消连接，再等待 Handler 与生成任务排空，
// 最后释放 MCP、数据库与日志。
func shutdownDesktop(rt *appRuntime) {
	rt.beginShutdown()
	startedAt := time.Now()
	for {
		waitCtx, cancel := context.WithTimeout(context.Background(), desktopDrainBudget)
		handlersErr := rt.gate.Wait(waitCtx)
		var workErr error
		if handlersErr == nil {
			workErr = serviceagent.WaitActive(waitCtx)
		}
		cancel()
		if handlersErr == nil && workErr == nil {
			break
		}
		if global.Logger != nil {
			stage := "agent_work"
			if handlersErr != nil {
				stage = "handlers"
			}
			global.Logger.Warn("still draining work before desktop shutdown",
				zap.Duration("elapsed", time.Since(startedAt)),
				zap.String("stage", stage),
				zap.Int64("pending", serviceagent.PendingWork()))
		}
	}
	rt.close()
}
