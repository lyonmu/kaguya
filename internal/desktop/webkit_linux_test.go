//go:build linux && !android && cgo

package desktop

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/lyonmu/kaguya/pkg"
)

// TestMain 保留 Wails 初始化时锁定的主线程。只有显式选择的独立测试进程才启动 GTK。
// CGO_ENABLED=1 bash scripts/go-sqlcipher.sh test -tags production -c -o /tmp/kaguya-webkit.test ./internal/desktop
// KAGUYA_TEST_WEBKIT=1 dbus-run-session -- /tmp/kaguya-webkit.test
func TestMain(m *testing.M) {
	if os.Getenv("KAGUYA_TEST_WEBKIT") != "1" {
		os.Exit(m.Run())
	}
	if err := runWebKitStreamProbe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// 仅在测试二进制的原生资源通道上暴露假响应和确认路由，不监听端口。
func runWebKitStreamProbe() error {
	instance, err := AcquireInstance()
	if err != nil {
		return err
	}
	if instance == nil {
		return fmt.Errorf("请使用隔离 D-Bus")
	}
	defer instance.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mux := http.NewServeMux()
	painted := make(chan struct{})
	canceled := make(chan struct{})
	done := make(chan struct{})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, probeHTML)
	})
	stream := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: A\n\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
		if r.URL.Query().Has("abort") {
			select {
			case <-r.Context().Done():
				select {
				case canceled <- struct{}{}:
				case <-ctx.Done():
				}
			case <-ctx.Done():
			}
			return
		}
		select {
		case <-painted:
			fmt.Fprint(w, "data: B\n\n")
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	}
	mux.HandleFunc("POST /api/v1/chat/sse", stream)
	mux.HandleFunc("GET /api/v1/events", stream)
	mux.HandleFunc("POST /painted", func(w http.ResponseWriter, _ *http.Request) {
		select {
		case painted <- struct{}{}:
			w.WriteHeader(http.StatusNoContent)
		case <-ctx.Done():
		}
	})
	mux.HandleFunc("POST /canceled", func(w http.ResponseWriter, _ *http.Request) {
		select {
		case <-canceled:
			fds, err := os.ReadDir("/proc/self/fd")
			if err == nil {
				fmt.Printf("abort observed: goroutines=%d fds=%d\n", runtime.NumGoroutine(), len(fds))
			}
			w.WriteHeader(http.StatusNoContent)
		case <-ctx.Done():
		}
	})
	mux.HandleFunc("POST /complete", func(w http.ResponseWriter, _ *http.Request) {
		close(done)
		w.WriteHeader(http.StatusNoContent)
	})
	gate := pkg.NewAdmission()
	host, err := New(Options{
		Name: "Kaguya", WindowTitle: "Kaguya WebKit test", Width: 960, Height: 640,
		APIPrefix: "/api", RootContext: ctx, Admission: gate,
		Start:    func() (http.Handler, error) { return mux, nil },
		Shutdown: func() { gate.Stop(); cancel(); gate.Wait(context.Background()) },
	})
	if err != nil {
		return err
	}
	instance.Observe(host)
	go func() {
		select {
		case <-done:
		case <-ctx.Done():
		}
		host.RequestQuit()
	}()
	if err := host.Run(); err != nil {
		return err
	}
	select {
	case <-done:
		return nil
	default:
	}
	return fmt.Errorf("WebKitGTK 未完成增量显示和取消验证")
}

const probeHTML = `<!doctype html><meta charset="utf-8"><pre id="result"></pre><script>
(async () => {
  const post = path => fetch(path, {method: "POST"})
  const result = document.getElementById("result")
  for (const [method, path] of [["POST", "/api/v1/chat/sse"], ["GET", "/api/v1/events"]]) {
    const response = await fetch(path, {method})
    if (!response.ok) return
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let text = ""
    for (;;) {
      await new Promise(resolve => setTimeout(resolve, 100))
      const {value, done} = await reader.read()
      if (done) break
      text += decoder.decode(value, {stream:true})
      if (text === "data: A\n\n") {
        result.textContent = method + " A"
        await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
        if (result.innerText === method + " A") await post("/painted")
      }
    }
    if (text !== "data: A\n\ndata: B\n\n") return
    for (let i = 0; i < 4; i++) {
      const controller = new AbortController()
      const stream = await fetch(path + "?abort=" + i, {method, signal:controller.signal})
      if (!stream.ok || (await stream.body.getReader().read()).done) return
      controller.abort()
      if (!(await post("/canceled")).ok) return
    }
  }
  await post("/complete")
})()
</script>`
