// Package power 管理桌面端进程共享的空闲睡眠断言。
package power

import (
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	Off    = "off"
	Auto   = "auto"
	Always = "always"

	releaseDelay = 30 * time.Second
)

// Desktop 只在桌面宿主启动后绑定原生驱动。Web 进程不监听供电也不申请断言。
var Desktop Manager

type driver interface {
	externalPower() (bool, error)
	acquire() error
	release() error
	valid() bool
	close()
}

// Status 是桌面端正在执行的对话数和实际持有的空闲睡眠断言状态。
type Status struct {
	Tasks     int
	KeepAwake bool
}

type Manager struct {
	mu        sync.Mutex
	driver    driver
	log       *zap.Logger
	mode      string
	onBattery bool
	tasks     int
	held      bool
	timer     *time.Timer
	watched   Status
	changed   chan struct{}
}

// WatchStatus 原子地返回当前状态和下次状态变化时关闭的通道。收到通知后重新调用。
func (m *Manager) WatchStatus() (Status, <-chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.changed == nil {
		m.watched = m.statusLocked()
		m.changed = make(chan struct{})
	}
	return m.watched, m.changed
}

func (m *Manager) statusLocked() Status {
	return Status{Tasks: m.tasks, KeepAwake: m.held}
}

func (m *Manager) notifyStatusLocked() {
	if m.changed != nil && m.watched != m.statusLocked() {
		close(m.changed)
		m.changed = nil
	}
}

func (m *Manager) Configure(mode string, onBattery bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.driver == nil {
		return
	}
	m.mode, m.onBattery = mode, onBattery
	m.reconcile()
}

// BeginTask 即使当前关闭也登记轮次，便于用户在生成过程中切换到自动模式。
func (m *Manager) BeginTask() func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.driver == nil {
		return func() {}
	}
	m.tasks++
	m.cancelRelease()
	m.reconcile()
	return sync.OnceFunc(m.finishTask)
}

func (m *Manager) finishTask() {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.notifyStatusLocked()
	m.tasks--
	if m.driver == nil || m.tasks != 0 || m.mode != Auto || !m.held {
		return
	}
	// Stop 无法撤回已就绪的回调，按定时器身份排除上一轮的回调。
	var timer *time.Timer
	timer = time.AfterFunc(releaseDelay, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.timer == timer {
			m.timer = nil
			m.reconcile()
		}
	})
	m.timer = timer
}

func (m *Manager) cancelRelease() {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
}

// Refresh 在供电变化或系统醒来时重新读取电源，醒来后还要核对原断言。
func (m *Manager) Refresh(woke bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.driver == nil {
		return
	}
	if woke && m.held && !m.driver.valid() {
		m.held = false
	}
	m.reconcile()
}

// reconcile 在锁内串行执行，断言失败只记日志，不影响轮次执行。
func (m *Manager) reconcile() {
	defer m.notifyStatusLocked()
	want := m.mode == Always || m.mode == Auto && (m.tasks > 0 || m.timer != nil)
	if want && !m.onBattery {
		ac, err := m.driver.externalPower()
		if err != nil {
			m.log.Warn("read external power failed", zap.Error(err))
		}
		want = err == nil && ac
	}
	if !want || m.mode != Auto {
		m.cancelRelease()
	}
	if want == m.held {
		return
	}
	var err error
	if want {
		err = m.driver.acquire()
	} else {
		err = m.driver.release()
	}
	if err != nil {
		m.log.Warn("change idle sleep assertion failed", zap.Bool("acquire", want), zap.Error(err))
		return
	}
	m.held = want
}

func (m *Manager) Close() {
	m.mu.Lock()
	d := m.driver
	if d != nil {
		m.mode = Off
		m.reconcile()
		m.driver = nil
	}
	m.mu.Unlock()
	// 取消原生监听时不持锁，避免与正在执行的通知回调互等。
	if d != nil {
		d.close()
	}
}
