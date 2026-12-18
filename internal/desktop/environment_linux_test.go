//go:build linux && !android && cgo

package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestLinuxToolEnvironment(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			bin := "/bin/" + shell
			if _, err := os.Stat(bin); err != nil {
				t.Skip(err)
			}
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("ZDOTDIR", home)
			t.Setenv("SHELL", bin)
			t.Setenv("GOPATH", "terminal")
			t.Setenv("HTTP_PROXY", "terminal-proxy")
			t.Setenv("DB_PATH", "db")
			t.Setenv("DISPLAY", ":42")
			t.Setenv("XDG_RUNTIME_DIR", home)
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", "session")
			t.Setenv("KAGUYA_SECRET_KEY", "existing")
			t.Setenv("LOG_LEVEL", "info")
			rc := `case "$-" in *i*) ;; *) return ;; esac
echo "BANNER=bad"
export GOPATH="$GOPATH/tools"
export HTTP_PROXY="test-proxy"
export DB_PATH=bad DISPLAY=:90 XDG_RUNTIME_DIR=bad DBUS_SESSION_BUS_ADDRESS=bad KAGUYA_SECRET_KEY=bad LOG_LEVEL=bad
export KAGUYA_DESKTOP_LAUNCH=1
`
			if err := os.WriteFile(filepath.Join(home, "."+shell+"rc"), []byte(rc), 0600); err != nil {
				t.Fatal(err)
			}
			if shell == "bash" {
				if err := os.WriteFile(filepath.Join(home, ".profile"), []byte(". ~/.bashrc\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// 只检查读取结果，避免把测试 shell 的其余变量导入测试进程。
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			env, err := readToolEnvironment(ctx, bin)
			if err != nil || env["GOPATH"] != "terminal/tools" || env["HTTP_PROXY"] != "test-proxy" || env["BANNER"] != "" {
				t.Fatalf("invalid tool environment: %v", err)
			}
			for _, key := range []string{"HOME", "DB_PATH", "DISPLAY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "KAGUYA_SECRET_KEY", "LOG_LEVEL", "XAUTHORITY", desktopLaunch} {
				if !protectedEnvironment(key) {
					t.Errorf("unprotected %s", key)
				}
			}
			t.Setenv(desktopLaunch, "0")
			(&Instance{}).AdoptEnvironment()
			if os.Getenv("GOPATH") != "terminal" || os.Getenv(desktopLaunch) != "" {
				t.Fatal("terminal environment was changed")
			}
		})
	}
}

func TestLinuxToolEnvironmentTimeout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("(sleep 0.6; touch \"$HOME/leaked\") &\nwait\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if _, err := readToolEnvironment(ctx, "/bin/bash"); err == nil || ctx.Err() == nil {
		t.Fatal("expected timeout")
	}
	time.Sleep(700 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(home, "leaked")); !os.IsNotExist(err) {
		t.Fatal("startup child survived cancellation")
	}
}

func TestLauncherEnvironment(t *testing.T) {
	if os.Getenv("KAGUYA_TEST_GUI_ENV") == "1" {
		(&Instance{}).AdoptEnvironment()
		if os.Getenv("GOPATH") != "/workspace/tools" || os.Getenv("HOME") != os.Getenv("TEST_HOME") ||
			os.Getenv("DB_PATH") != "original" || os.Getenv("DISPLAY") != ":99" || os.Getenv(desktopLaunch) != "" {
			t.Fatal("incorrect environment import")
		}
		return
	}
	home := t.TempDir()
	rc := "export GOPATH=/workspace/tools DB_PATH=bad DISPLAY=:90 HOME=/bad KAGUYA_DESKTOP_LAUNCH=1\n"
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte(rc), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLauncherEnvironment$")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "TEST_HOME=" + home, "SHELL=/bin/bash", "DISPLAY=:99", "DB_PATH=original", desktopLaunch + "=1", "KAGUYA_TEST_GUI_ENV=1"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("launcher: %v %s", err, out)
	}
}
