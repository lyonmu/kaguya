//go:build darwin || (linux && !android && cgo)

package desktop

import "testing"

func TestParseLoginShellEnvironment(t *testing.T) {
	output := []byte("PATH=/opt/homebrew/bin:/usr/bin\x00GOPATH=/workspace/go\x00HTTP_PROXY=http://proxy.example\x00MULTILINE=first\nsecond\x00EMPTY=\x00")
	got := parseLoginShellEnvironment(output)
	if got["PATH"] != "/opt/homebrew/bin:/usr/bin" {
		t.Fatalf("parsed PATH=%q", got["PATH"])
	}
	if got["GOPATH"] != "/workspace/go" {
		t.Fatalf("parsed GOPATH=%q", got["GOPATH"])
	}
	if got["HTTP_PROXY"] != "http://proxy.example" {
		t.Fatalf("parsed HTTP_PROXY=%q", got["HTTP_PROXY"])
	}
	if got["MULTILINE"] != "first\nsecond" || got["EMPTY"] != "" {
		t.Fatalf("parsed environment=%v", got)
	}
}
