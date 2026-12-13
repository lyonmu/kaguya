//go:build darwin && cgo

package power

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// 仅显式运行时短暂申请本机电源断言，按进程区分其他应用的断言。
func TestNativeAssertion(t *testing.T) {
	if os.Getenv("KAGUYA_TEST_POWER") != "1" {
		t.Skip("set KAGUYA_TEST_POWER=1 to test macOS power assertions")
	}
	Start(zap.NewNop(), Off, false)
	defer Desktop.Close()
	d := Desktop.driver.(*macDriver)
	ac, err := d.externalPower()
	if err != nil {
		t.Fatal(err)
	}
	t.Log("external power:", ac)
	check := func(want bool) {
		t.Helper()
		out, err := exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "Kaguya: keep computer awake") && strings.Contains(line, fmt.Sprintf("pid %d(", os.Getpid())) {
				t.Log(line)
				if !strings.Contains(line, "PreventUserIdleSystemSleep") || found {
					t.Fatal("unexpected assertion")
				}
				found = true
			}
		}
		if found != want {
			t.Fatalf("expected assertion=%t", want)
		}
	}
	check(false)
	Desktop.Configure(Always, false)
	check(ac)
	Desktop.Configure(Auto, true)
	check(false)
	done := Desktop.BeginTask()
	check(true)
	if !d.valid() {
		t.Fatal("invalid assertion")
	}
	Desktop.Refresh(true)
	done()
	check(true)
	Desktop.Close()
	check(false)
}
