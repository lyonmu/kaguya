//go:build linux && !android && cgo

package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestDesktopSessionRequired(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if inst, err := AcquireInstance(); err == nil || inst != nil {
		t.Fatal("started without a display")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{{"relative", ""}, {dir, ""}, {dir, "unix:path=" + filepath.Join(dir, "missing")}} {
		if _, err := acquireInstance(tc[0], tc[1]); err == nil {
			t.Fatal("invalid desktop session accepted")
		}
	}
	if err := os.Symlink(filepath.Join(dir, "other"), filepath.Join(dir, lockName)); err != nil {
		t.Fatal(err)
	}
	if file, err := lockInstance(dir); err == nil {
		file.Close()
		t.Fatal("followed symlink")
	}
}

func TestDesktopInstance(t *testing.T) {
	// 进程和连接均在专用总线内，不能激活真实用户的窗口。
	if os.Getenv("KAGUYA_TEST_INSTANCE") == "" {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "dbus-run-session", "--", os.Args[0], "-test.run=^TestDesktopInstance$")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "KAGUYA_TEST_INSTANCE=1"}
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated D-Bus: %v: %s", err, output)
		}
		return
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// 走实际启动入口，覆盖当前登录用户（包括 root）的私有会话。
	t.Setenv("DISPLAY", ":99")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	acquire := func() *Instance {
		inst, err := AcquireInstance()
		if err != nil || inst == nil {
			t.Fatalf("expected primary instance: %v", err)
		}
		t.Cleanup(inst.Close)
		return inst
	}
	first := acquire()
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			if other, err := AcquireInstance(); err != nil || other != nil {
				t.Errorf("secondary instance: %v", err)
			}
		})
	}
	group.Wait()
	if len(first.activate) != 1 {
		t.Fatal("early activation requests should be coalesced")
	}
	window := &lifecycleWindow{}
	h := testHost(t, window)
	callbacks := make(chan func(), 4)
	h.invoke = func(fn func()) { callbacks <- fn }
	first.Observe(h)
	if len(callbacks) != 0 {
		t.Fatal("touched UI before ApplicationStarted")
	}
	h.applicationStarted()
	// URL 导航和激活的先后顺序不固定，两者都只能在主线程派发。
	for range 2 {
		select {
		case fn := <-callbacks:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("startup or activation not dispatched")
		}
	}
	if !window.focused || window.url == "" {
		t.Fatal("lost early activation")
	}
	h.RequestQuit()
	if other, err := AcquireInstance(); err == nil || other != nil || len(first.activate) != 0 {
		t.Fatal("activation accepted while stopping")
	}
	if err := first.conn.Close(); err != nil {
		t.Fatal(err)
	}
	<-first.conn.Context().Done()
	if _, err := AcquireInstance(); !errors.Is(err, unix.EWOULDBLOCK) {
		t.Fatalf("lost bus should not release file lock: %v", err)
	}
	h.finishRun()
	first.Close()
	first.Close()

	next := acquire()
	early := testHost(t, &lifecycleWindow{})
	next.Observe(early)
	if err := next.conn.Close(); err != nil {
		t.Fatal(err)
	}
	early.applicationStarted()
	select {
	case <-early.shutdownDone:
	case <-time.After(2 * time.Second):
		t.Fatal("bus loss did not trigger a controlled shutdown")
	}
	early.finishRun()
}
