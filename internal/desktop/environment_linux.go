//go:build linux && !android && cgo

package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const desktopLaunch = "KAGUYA_DESKTOP_LAUNCH"

// AdoptEnvironment 仅在应用列表启动的首实例中运行。Kong 已经解析完本次配置。
func (*Instance) AdoptEnvironment() {
	launch := os.Getenv(desktopLaunch)
	os.Unsetenv(desktopLaunch)
	if launch != "1" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	env, err := readToolEnvironment(ctx, os.Getenv("SHELL"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "无法读取登录 shell 的工具环境，继续使用桌面会话环境")
		return
	}
	for name, value := range env {
		if !protectedEnvironment(name) {
			os.Setenv(name, value)
		}
	}
}

func protectedEnvironment(name string) bool {
	switch name {
	case "HOME", "USER", "LOGNAME", "UID", "EUID", "SHELL", "PWD", "OLDPWD", "SHLVL", "_",
		"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "ICEAUTHORITY", "SSH_AUTH_SOCK", "SSH_AGENT_PID", "SESSION_MANAGER":
		return true
	}
	for _, prefix := range []string{"KAGUYA_", "DB_", "LOG_", "XDG_", "DBUS_", "WAILS_", "WEBKIT_", "GDK_", "GTK_"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func readToolEnvironment(ctx context.Context, shell string) (map[string]string, error) {
	if !filepath.IsAbs(shell) {
		return nil, errors.New("invalid login shell")
	}
	const dump = "exec /usr/bin/env -0 >&3"
	command := dump
	switch filepath.Base(shell) {
	case "bash":
		// Ubuntu 默认 .profile 会加载 .bashrc。没有登录文件时再显式加载一次。
		command = `if [[ ! -f ~/.bash_profile && ! -f ~/.bash_login && ! -f ~/.profile && -f ~/.bashrc ]]; then . ~/.bashrc; fi
` + dump
	case "zsh":
	default:
		return nil, errors.New("unsupported login shell")
	}
	// 匿名内存文件隔离启动输出。读取不依赖 EOF，后台子进程继承 fd 也不会卡住。
	fd, err := unix.MemfdCreate("kaguya-tool-env", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	data := os.NewFile(uintptr(fd), "tool-environment")
	defer data.Close()
	cmd := exec.CommandContext(ctx, shell, "-ilc", command)
	cmd.ExtraFiles = []*os.File{data}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if _, err := data.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	output, err := io.ReadAll(data)
	if err != nil {
		return nil, err
	}
	if len(output) == 0 || output[len(output)-1] != 0 {
		return nil, errors.New("incomplete login shell environment")
	}
	return parseLoginShellEnvironment(output), nil
}
