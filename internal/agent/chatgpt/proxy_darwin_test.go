//go:build darwin && cgo

package chatgpt

import (
	"errors"
	"net/url"
	"testing"
)

func TestChatGPTProxy(t *testing.T) {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(key, "")
	}
	for _, tc := range []struct {
		name, env, bypass, system, want string
	}{
		{"system", "", "", "http://localhost:8000", "http://localhost:8000"},
		{"system exception", "", "", "", ""},
		{"explicit HTTPS proxy", "localhost:9000", "", "http://localhost:8000", "http://localhost:9000"},
		{"bypass explicit", "localhost:9000", ".openai.com", "http://localhost:8000", ""},
		{"bypass system", "", "auth.openai.com", "http://localhost:8000", ""},
		{"unrelated bypass", "", "localhost", "socks5://[::1]:8000", "socks5://[::1]:8000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HTTPS_PROXY", tc.env)
			t.Setenv("no_proxy", tc.bypass)
			target, _ := url.Parse(tokenURL + "?private")
			proxy, err := resolveProxy(target, func(origin string) (string, error) {
				if origin != issuer || tc.env != "" {
					t.Fatal("unexpected system lookup")
				}
				return tc.system, nil
			})
			if err != nil || (proxy == nil) != (tc.want == "") || proxy != nil && proxy.String() != tc.want {
				t.Fatalf("proxy=%v err=%v, want %q", proxy, err, tc.want)
			}
		})
	}
	target, _ := url.Parse(BaseURL + "/models")
	failure := errors.New("lookup failed")
	if _, err := resolveProxy(target, func(string) (string, error) { return "", failure }); !errors.Is(err, failure) {
		t.Fatal("proxy lookup failure silently bypassed")
	}
}
