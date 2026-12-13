//go:build darwin && cgo

package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	dtochat "github.com/lyonmu/kaguya/internal/dto/chat"
	"github.com/lyonmu/kaguya/internal/power"
	"github.com/lyonmu/kaguya/internal/service/system"
	"go.uber.org/zap"
)

func TestChatPowerAssertion(t *testing.T) {
	if os.Getenv("KAGUYA_TEST_POWER") != "1" {
		t.Skip("set KAGUYA_TEST_POWER=1 to test macOS power assertions")
	}
	ctx, client := setupChatTest(t)
	started := make(chan struct{}, 1)
	server := chatProviderServer(t, "answer", started, nil, "stop")
	defer server.Close()
	configureRunningChatProvider(t, ctx, client, server.URL)
	svc := &system.SystemSvc{}
	config, err := svc.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	save := func(mode string) {
		t.Helper()
		battery := true
		config.KeepAwakeMode, config.KeepAwakeOnBattery = &mode, &battery
		if _, err := svc.InfoUpdate(ctx, &config.SystemInfoSaveReq); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		out, err := exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, fmt.Sprintf("pid %d(", os.Getpid())) && strings.Contains(line, "Kaguya: keep computer awake") {
				if !want {
					t.Fatal("unexpected assertion", line)
				}
				return
			}
		}
		if want {
			t.Fatal("missing assertion")
		}
	}
	// 未启动原生驱动时（Web）保存配置不能干预宿主机。
	save("always")
	check(false)
	power.Start(zap.NewNop(), power.Auto, true)
	defer power.Desktop.Close()
	check(false)
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := make(chan *dtochat.ChatResp, 16)
	go (&AgentSvc{}).Chat(callCtx, ch, &dtochat.ChatReq{Messages: "test"})
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	check(true)
	save("off")
	check(false)
	save("auto")
	check(true)
	cancel()
	for range ch {
	}
	check(true) // 结束后仍处于宽限期。
	save("off")
	save("auto")
	check(false) // 取消已归还轮次计数。
}
