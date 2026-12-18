//go:build darwin || (linux && !android && cgo)

package desktop

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Host 是 Desktop 宿主：负责原生窗口、资源通道与退出协调，
// 不注册业务 Binding，也不打开任何本地监听端口。
type Host struct {
	opts   Options
	assets *assetsHandler

	app    *application.App
	window application.Window

	onReady   func()
	onFailure func()

	clipboardMu sync.Mutex

	startOnce   sync.Once
	startDone   chan struct{}
	loopReady   chan struct{}
	windowReady <-chan struct{}
	stopping    chan struct{}
	loopDone    chan struct{}
	invoke      func(func())
	onStop      func()

	stateMu      sync.Mutex
	shutdownDone chan struct{}

	shutdownOnce    sync.Once
	shutdownStarted atomic.Bool
	quitReady       atomic.Bool
}

// New 创建宿主；只校验参数，此时还没有原生窗口。
func New(opts Options) (*Host, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	return &Host{
		opts:         opts,
		assets:       newAssetsHandler(opts.RootContext, opts.Admission, opts.APIPrefix),
		startDone:    make(chan struct{}),
		loopReady:    make(chan struct{}),
		stopping:     make(chan struct{}),
		loopDone:     make(chan struct{}),
		shutdownDone: make(chan struct{}),
		invoke:       application.InvokeAsync,
	}, nil
}

// Run 在调用方 goroutine 上运行原生事件循环，直到应用退出。
func (h *Host) Run() error {
	defer h.finishRun()

	appOptions := application.Options{
		Name:        h.opts.Name,
		Description: h.opts.Description,
		Assets: application.AssetOptions{
			Handler:        h.assets,
			Middleware:     h.assets.nativeMiddleware,
			DisableLogging: true,
		},
		// 退出由本宿主统一协调，信号也交给应用编排处理。
		ShouldQuit:                  h.shouldQuit,
		OnShutdown:                  h.onNativeShutdown,
		DisableDefaultSignalHandler: true,
	}
	windowOptions := application.WebviewWindowOptions{
		Name:      "kaguya",
		Title:     h.opts.WindowTitle,
		Width:     h.opts.Width,
		Height:    h.opts.Height,
		MinWidth:  h.opts.MinWidth,
		MinHeight: h.opts.MinHeight,
		BackgroundColour: application.RGBA{
			Red: 14, Green: 20, Blue: 32, Alpha: 255,
		},
		HTML: startupPage("Kaguya 正在启动", "正在初始化数据库与模型配置…"),
	}
	h.configurePlatform(&appOptions, &windowOptions)
	app := application.New(appOptions)
	h.app = app
	window := app.Window.NewWithOptions(windowOptions)
	h.window = window
	h.assets.setWindow(window.ID())
	h.assets.setClipboardWriter(h.writeClipboard)
	h.assets.setExternalOpener(h.openExternal)

	window.RegisterHook(events.Common.WindowClosing, h.handleWindowClosing)
	h.registerPlatformEvents()
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		h.applicationStarted()
	})

	return app.Run()
}

// ShowStartupError 用受控错误页替换窗口内容；错误信息只做转义展示。
func (h *Host) ShowStartupError(err error) {
	if h.window == nil {
		return
	}
	h.window.SetHTML(startupPage("Kaguya 启动失败", err.Error()))
}

// applicationStarted 和 finishRun 只允许一方决定是否启动初始化。
func (h *Host) applicationStarted() {
	h.startOnce.Do(func() {
		go h.start()
	})
}

// GTK 在应用激活后才创建 WebView。窗口就绪前不能导航或恢复焦点。
func (h *Host) waitWindow() bool {
	if h.windowReady != nil {
		select {
		case <-h.windowReady:
		case <-h.stopping:
			return false
		}
	}
	return !h.shutdownStarted.Load()
}

func (h *Host) start() {
	defer close(h.startDone)
	ready := h.waitWindow()
	close(h.loopReady)
	if !ready {
		return
	}
	handler, err := h.opts.Start()
	// 与 RequestQuit 串行化，锁内不调用 GTK 或 AppKit。
	h.stateMu.Lock()
	if h.shutdownStarted.Load() {
		h.stateMu.Unlock()
		return
	}
	if err == nil {
		h.assets.publish(handler)
	}
	h.stateMu.Unlock()
	h.invoke(func() {
		if h.shutdownStarted.Load() {
			return
		}
		if err != nil {
			h.ShowStartupError(err)
			if h.onFailure != nil {
				h.onFailure()
			}
			return
		}
		h.window.SetURL("wails://localhost/#" + apiPrefixFragment(h.opts.APIPrefix))
		if h.onReady != nil {
			h.onReady()
		}
	})
}

func (h *Host) showMainWindow() {
	if h.shutdownStarted.Load() {
		return
	}
	h.window.UnMinimise()
	h.window.Show().Focus()
}

// writeClipboard 串行化 ClipboardManager 的惰性初始化与写入。
func (h *Host) writeClipboard(text string) bool {
	h.clipboardMu.Lock()
	defer h.clipboardMu.Unlock()
	if h.app == nil {
		return false
	}
	return h.app.Clipboard.SetText(text)
}

// openExternal 把已校验的 http/https 链接交给系统浏览器。
func (h *Host) openExternal(rawURL string) error {
	if h.app == nil {
		return errors.New("desktop host is not ready")
	}
	return h.app.Browser.OpenURL(rawURL)
}
