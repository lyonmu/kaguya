package power

import (
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/zap"
)

type fakeDriver struct {
	ac, active, closed   bool
	powerErr, acquireErr error
	starts, stops        int
}

func (d *fakeDriver) externalPower() (bool, error) { return d.ac, d.powerErr }
func (d *fakeDriver) valid() bool                  { return d.active }
func (d *fakeDriver) close()                       { d.closed = true }
func (d *fakeDriver) acquire() error {
	if d.acquireErr != nil {
		return d.acquireErr
	}
	d.starts++
	d.active = true
	return nil
}
func (d *fakeDriver) release() error {
	d.stops++
	d.active = false
	return nil
}

func TestPolicy(t *testing.T) {
	for _, mode := range []string{Off, Auto, Always} {
		for _, batteryAllowed := range []bool{false, true} {
			for _, ac := range []bool{false, true} {
				d := &fakeDriver{ac: ac}
				m := &Manager{driver: d, log: zap.NewNop()}
				m.Configure(mode, batteryAllowed)
				allowed := ac || batteryAllowed
				if d.active != (mode == Always && allowed) {
					t.Fatalf("idle mode=%s batteryAllowed=%t ac=%t", mode, batteryAllowed, ac)
				}
				finish := m.BeginTask()
				if d.active != (mode != Off && allowed) {
					t.Fatalf("busy mode=%s batteryAllowed=%t ac=%t", mode, batteryAllowed, ac)
				}
				finish()
				m.Close()
				if d.active || !d.closed || d.starts != d.stops {
					t.Fatalf("close: %+v", d)
				}
			}
		}
	}
}

func TestConcurrentTasksAndGracePeriod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &fakeDriver{ac: true}
		m := &Manager{driver: d, log: zap.NewNop()}
		first := m.BeginTask()
		m.Configure(Auto, false)
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() { done := m.BeginTask(); done(); done() })
		}
		wg.Wait()
		time.Sleep(time.Minute)
		if !d.active || d.starts != 1 || d.stops != 0 {
			t.Fatalf("concurrent: %+v", d)
		}
		first()
		time.Sleep(29 * time.Second)
		next := m.BeginTask()
		time.Sleep(time.Minute)
		next()
		time.Sleep(29 * time.Second)
		m.mu.Lock()
		if !d.active || d.starts != 1 || d.stops != 0 {
			t.Fatalf("grace: %+v", d)
		}
		m.mu.Unlock()
		time.Sleep(time.Second)
		synctest.Wait()
		if d.active || d.stops != 1 {
			t.Fatalf("expiry: %+v", d)
		}
		m.Close()
	})
}

func TestWatchStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &fakeDriver{ac: true}
		m := &Manager{driver: d, log: zap.NewNop()}
		m.Configure(Off, false)
		state, changed := m.WatchStatus()
		if state != (Status{}) {
			t.Fatalf("initial status: %+v", state)
		}
		_, other := m.WatchStatus()
		check := func(want Status) {
			t.Helper()
			select {
			case <-changed:
			default:
				t.Fatalf("missing change to %+v", want)
			}
			state, changed = m.WatchStatus()
			if state != want {
				t.Fatalf("got %+v, want %+v", state, want)
			}
		}
		unchanged := func() {
			t.Helper()
			select {
			case <-changed:
				t.Fatalf("unexpected change from %+v", state)
			default:
			}
		}

		first := m.BeginTask()
		check(Status{Tasks: 1})
		select {
		case <-other:
		default:
			t.Fatal("second watcher missed task start")
		}
		m.Configure(Auto, false)
		check(Status{Tasks: 1, KeepAwake: true})
		second := m.BeginTask()
		check(Status{Tasks: 2, KeepAwake: true})
		first()
		check(Status{Tasks: 1, KeepAwake: true})
		first()
		m.Refresh(true)
		unchanged()
		second()
		check(Status{KeepAwake: true})
		time.Sleep(29 * time.Second)
		unchanged()
		time.Sleep(time.Second)
		synctest.Wait()
		check(Status{})

		d.acquireErr = errors.New("unavailable")
		m.Configure(Always, false)
		unchanged()
		d.acquireErr = nil
		m.Refresh(false)
		check(Status{KeepAwake: true})
		m.Close()
		check(Status{})
	})
}

func TestChangesAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &fakeDriver{ac: true}
		m := &Manager{driver: d, log: zap.NewNop()}
		m.Configure(Auto, false)
		finish := m.BeginTask()
		d.ac = false
		m.Refresh(false)
		if d.active {
			t.Fatal("unplug must release immediately")
		}
		d.ac = true
		m.Refresh(false)
		if !d.active {
			t.Fatal("plugging back in must resume")
		}
		d.active = false // 模拟系统睡眠期间丢失一条断言。
		m.Refresh(true)
		if !d.active {
			t.Fatal("missing assertion after wake")
		}
		finish()
		d.ac = false
		m.Refresh(false)
		if d.active || m.timer != nil {
			t.Fatal("unplug during grace")
		}
		m.Configure(Always, true)
		if !d.active {
			t.Fatal("battery allowed")
		}
		m.Configure(Auto, true)
		if d.active {
			t.Fatal("always to idle auto")
		}
		m.BeginTask()()
		m.Configure(Off, true)
		if d.active || m.timer != nil {
			t.Fatal("off during grace")
		}
		m.Configure(Auto, true)
		m.BeginTask()()
		m.Close()
		m.Close()
		m.Configure(Always, true)
		m.Refresh(true)
		time.Sleep(time.Minute)
		if d.active || d.starts != d.stops+1 || m.timer != nil {
			t.Fatalf("shutdown: %+v", d)
		}
	})
}

func TestUnknownPowerAndAcquireFailure(t *testing.T) {
	d := &fakeDriver{ac: true, powerErr: errors.New("unknown")}
	m := &Manager{driver: d, log: zap.NewNop()}
	m.Configure(Always, false)
	if d.active {
		t.Fatal("unknown power must not count as AC")
	}
	d.acquireErr = errors.New("unavailable")
	m.Configure(Always, true)
	if m.held {
		t.Fatal("failed acquisition marked held")
	}
	d.acquireErr = nil
	m.Refresh(true)
	if !d.active {
		t.Fatal("retry failed")
	}
	m.Close()
}
