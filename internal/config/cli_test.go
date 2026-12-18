package config

import (
	"strings"
	"testing"

	"github.com/alecthomas/kong"
)

func TestRemovedTLSParametersAreRejected(t *testing.T) {
	for _, args := range [][]string{{"--prepare-tls"}, {"--renew-tls"}} {
		var cli Cli
		parser, err := kong.New(&cli)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parser.Parse(args); err == nil {
			t.Fatalf("%v must be rejected as an unknown parameter", args)
		}
	}
}

func TestDesktopOnlyCLI(t *testing.T) {
	t.Setenv("KAGUYA_WEB_CHANNELS", "invalid-bool")
	for _, flag := range []string{"--web", "--web-channels", "--host=127.0.0.1", "--port=9024", "-p9024", "--trusted-host=localhost"} {
		var cli Cli
		parser, err := kong.New(&cli)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parser.Parse([]string{flag}); err == nil || !strings.Contains(err.Error(), "unknown flag") {
			t.Errorf("expected unknown flag %s: %v", flag, err)
		}
	}
	var cli Cli
	parser, err := kong.New(&cli)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.Parse(nil); err != nil || cli.RouterPrefix != "/kaguya/api" {
		t.Fatalf("default: %v", err)
	}
	if _, err := parser.Parse([]string{"-r", "/custom/v1"}); err != nil || cli.RouterPrefix != "/custom/v1" {
		t.Fatalf("custom: %v", err)
	}
}

func TestDesktopRouterPrefixValidation(t *testing.T) {
	for _, prefix := range []string{"/kaguya/api", "/api", "/custom/v1", "/A.1_~-"} {
		c := Cli{RouterPrefix: prefix}
		if err := c.Validate(); err != nil {
			t.Fatalf("desktop rejected prefix %q: %v", prefix, err)
		}
	}
	for _, prefix := range []string{"", "kaguya/api", "/", "/a//b", "/a/", "/a/./b", "/a/../b", "/a..b", "/a?x=1", "/a#b", "/a\\b", "/a b", "/a%20b", "/a:b", "/中文", "/wails", "/wails/x", "/__desktop", "/__desktop/x", "/assets", "/assets/x", "/kaguya-favicon.webp", "/kaguya-favicon.webp/x"} {
		c := Cli{RouterPrefix: prefix}
		if err := c.Validate(); err == nil {
			t.Fatalf("desktop accepted prefix %q", prefix)
		}
	}
}
