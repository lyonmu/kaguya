//go:build linux && !android && cgo

package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const (
	applicationID                 = "com.lyonmu.kaguya"
	instanceName                  = applicationID + ".Instance"
	instancePath  dbus.ObjectPath = "/com/lyonmu/kaguya/Instance"
	lockName                      = instanceName + ".lock"
)

// Instance 在数据库关闭之前独占运行目录锁，即使用户总线重启也不能重复开库。
type Instance struct {
	conn      *dbus.Conn
	lock      *os.File
	mu        sync.Mutex
	stopping  bool
	activate  chan struct{}
	closeOnce sync.Once
}

// AcquireInstance 必须先于环境导入和业务初始化。nil, nil 表示原实例已接受激活。
func AcquireInstance() (*Instance, error) {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return nil, errors.New("请在已登录的图形桌面中启动 Kaguya，未找到 X11 或 Wayland 显示")
	}
	if os.Geteuid() == 0 {
		return nil, errors.New("请以普通桌面用户启动 Kaguya，不要使用 sudo")
	}
	return acquireInstance(os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("DBUS_SESSION_BUS_ADDRESS"))
}

func acquireInstance(dir, address string) (*Instance, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("请在登录会话中启动，XDG_RUNTIME_DIR 必须是绝对路径")
	}
	var stat unix.Stat_t
	if err := unix.Lstat(filepath.Clean(dir), &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Uid != uint32(os.Geteuid()) || stat.Mode&0077 != 0 {
		return nil, errors.New("XDG_RUNTIME_DIR 必须是当前用户独占的运行目录")
	}
	if address == "" {
		return nil, errors.New("未找到用户 D-Bus，请从桌面会话启动")
	}
	conn, err := dbus.Connect(address)
	if err != nil {
		return nil, errors.New("无法连接用户 D-Bus，请检查桌面会话")
	}
	inst := &Instance{conn: conn, activate: make(chan struct{}, 1)}
	// 明确限定唯一的无参数方法，绝不经总线传递 argv、环境或工作目录。
	if err := conn.ExportMethodTable(map[string]any{"Activate": inst.requestActivation}, instancePath, instanceName); err != nil {
		inst.Close()
		return nil, fmt.Errorf("注册窗口激活接口失败: %w", err)
	}
	reply, err := conn.RequestName(instanceName, dbus.NameFlagDoNotQueue)
	if err != nil {
		inst.Close()
		return nil, fmt.Errorf("申请桌面实例名称失败: %w", err)
	}
	switch reply {
	case dbus.RequestNameReplyExists:
		defer inst.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := conn.Object(instanceName, instancePath).CallWithContext(ctx, instanceName+".Activate", dbus.FlagNoAutoStart).Err; err != nil {
			return nil, errors.New("原实例未能接受激活请求，请稍后重试")
		}
		return nil, nil
	case dbus.RequestNameReplyPrimaryOwner:
		inst.lock, err = lockInstance(dir)
		if err != nil {
			inst.Close()
			return nil, err
		}
		return inst, nil
	default:
		inst.Close()
		return nil, fmt.Errorf("无法独占桌面实例名称: %s", reply)
	}
}

func lockInstance(dir string) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, fmt.Errorf("打开桌面实例锁失败: %w", err)
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0777 != 0600 || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		file.Close()
		return nil, errors.New("桌面实例锁必须为当前用户私有的普通文件")
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("无法独占桌面实例锁，请等待原实例退出: %w", err)
	}
	return file, nil
}

func (i *Instance) requestActivation() *dbus.Error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.stopping {
		return dbus.MakeFailedError(errors.New("Kaguya 正在退出"))
	}
	select {
	case i.activate <- struct{}{}:
	default:
	}
	return nil
}

func (i *Instance) stopActivations() {
	i.mu.Lock()
	i.stopping = true
	i.mu.Unlock()
}

// Close 关闭专用连接时总线自动释放名称。保留锁文件，避免重建文件导致锁失效。
func (i *Instance) Close() {
	i.closeOnce.Do(func() {
		i.stopActivations()
		i.conn.Close()
		if i.lock != nil {
			i.lock.Close()
		}
	})
}
