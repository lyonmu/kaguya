//go:build linux && !android && cgo

package desktop

import (
	"context"
	"fmt"
	"net/http"
	"os"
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
	received := make(chan struct{})
	done := make(chan struct{})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, probeHTML)
	})
	mux.HandleFunc("POST /api/v1/chat/sse", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: A\n\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return
		}
		select {
		case <-received:
			fmt.Fprint(w, "data: B\n\n")
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	})
	mux.HandleFunc("POST /painted", func(w http.ResponseWriter, _ *http.Request) {
		close(received)
		w.WriteHeader(http.StatusNoContent)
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
	select {
	case <-received:
		return fmt.Errorf("WebKitGTK 未收到第二段")
	default:
		return fmt.Errorf("WebKitGTK 未能在响应结束前显示首段")
	}
}

const probeHTML = `<!doctype html><meta charset="utf-8"><pre id="result"></pre><script>
(async () => {
  const post = path => fetch(path, {method: "POST"})
  const response = await post("/api/v1/chat/sse")
  if (!response.ok) return
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  const result = document.getElementById("result")
  let text = ""
  for (;;) {
    const {value, done} = await reader.read()
    if (done) break
    text += decoder.decode(value, {stream:true})
    if (text === "data: A\n\n") {
      result.textContent = "A"
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
      if (result.innerText === "A") await post("/painted")
    }
  }
  if (text === "data: A\n\ndata: B\n\n") await post("/complete")
})()
</script>`
