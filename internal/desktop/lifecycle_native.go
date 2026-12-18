//go:build darwin || (linux && !android && cgo)

package desktop

import "github.com/wailsapp/wails/v3/pkg/application"

// 退出协调：窗口快捷键、菜单退出与信号先进入同一个关闭状态机，
// 排空完成前 ShouldQuit 拒绝退出，避免事件循环在数据库仍在写入时结束。

// RequestQuit 发起一次统一关闭流程；重复调用不会重复执行。
func (h *Host) RequestQuit() {
	h.shutdownOnce.Do(func() {
		h.stateMu.Lock()
		if h.onStop != nil {
			h.onStop()
		}
		h.shutdownStarted.Store(true)
		close(h.stopping)
		h.stateMu.Unlock()
		go h.shutdownWorker()
	})
}

// 即使原生循环提前返回，也要等实际初始化和排空结束，才能由调用方释放资源。
func (h *Host) finishRun() {
	close(h.loopDone)
	h.RequestQuit()
	h.startOnce.Do(func() { close(h.startDone) })
	<-h.shutdownDone
}

func (h *Host) shutdownWorker() {
	defer close(h.shutdownDone)
	select {
	case <-h.loopReady:
		h.invoke(h.showQuitting)
	case <-h.loopDone:
	}
	<-h.startDone
	h.opts.Shutdown()
	h.quitReady.Store(true)
	select {
	case <-h.loopDone:
		return
	default:
		if h.app != nil {
			h.invoke(h.app.Quit)
		}
	}
}

// shouldQuit 由原生事件循环调用，必须立即返回；首次请求返回 false 并
// 异步开始关闭，排空完成后再返回 true 放行真正的退出。
func (h *Host) shouldQuit() bool {
	if h.quitReady.Load() {
		return true
	}
	h.RequestQuit()
	return false
}

// handleWindowClosing 只隐藏窗口，保留 WebView 和在途聊天的 SSE 连接。
// 退出排空期间保留退出提示，待 quitReady 后放行框架的窗口销毁。
func (h *Host) handleWindowClosing(event *application.WindowEvent) {
	if h.quitReady.Load() {
		return
	}
	event.Cancel()
	if !h.shutdownStarted.Load() {
		h.window.Hide()
	}
}

// showQuitting 在页面顶层显示退出提示；只使用内置受控脚本。
func (h *Host) showQuitting() {
	if h.windowReady != nil {
		select {
		case <-h.windowReady:
		default:
			return
		}
	}
	if h.window == nil {
		return
	}
	h.window.ExecJS(quittingScript)
}

// onNativeShutdown 是框架同步收尾钩子，只做轻量记录：真正的资源释放已经在
// shutdownWorker 中完成，不能在这里阻塞主线程等待原生请求。
func (h *Host) onNativeShutdown() {
	if !h.quitReady.Load() {
		h.RequestQuit()
	}
}
