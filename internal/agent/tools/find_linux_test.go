//go:build linux && !android

package tools

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindCommand(t *testing.T) {
	s := setup(t)
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := findCommand(); !errors.Is(err, exec.ErrNotFound) || !strings.Contains(err.Error(), "fd-find") {
		t.Fatalf("missing package hint: %v", err)
	}
	write := func(name, script string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("fdfind", "#!/bin/sh\necho replay >>replayed\n", 0700)
	if cmd, err := findCommand(); err != nil || cmd != filepath.Join(dir, "fdfind") {
		t.Fatalf("fallback: %q %v", cmd, err)
	}
	write("fd", "#!/bin/sh\nexit 2\n", 0700)
	if cmd, err := findCommand(); err != nil || cmd != filepath.Join(dir, "fd") {
		t.Fatalf("preferred: %q %v", cmd, err)
	}
	for _, script := range []string{"#!/bin/sh\nexit 2\n", "#!/nonexistent/interpreter\n"} {
		write("fd", script, 0700)
		if _, err := s.find(t.Context(), FindInput{Pattern: "*"}); err == nil {
			t.Fatal("failed fd retried")
		}
	}
	if _, err := os.Stat(filepath.Join(s.cwd, "replayed")); !os.IsNotExist(err) {
		t.Fatal("fdfind must not run after fd failure")
	}
	t.Chdir(dir)
	t.Setenv("PATH", ".:"+dir)
	if _, err := findCommand(); !errors.Is(err, exec.ErrDot) {
		t.Fatalf("expected ErrDot: %v", err)
	}
	t.Setenv("PATH", dir)
	if err := os.Chmod(filepath.Join(dir, "fd"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := findCommand(); err == nil {
		t.Fatal("ignored non-executable fd")
	}
}

func TestUbuntuFind(t *testing.T) {
	bin, err := exec.LookPath("fdfind")
	if err != nil {
		t.Skip("requires fd-find")
	}
	s := setup(t)
	dir := t.TempDir()
	if err := os.Symlink(bin, filepath.Join(dir, "fdfind")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, path := range []string{".hidden.go", "目录 名/代码.go", "skip.go"} {
		requireOK(t, run(t, s.WriteTool(), WriteInput{Path: path, Content: "test"}))
	}
	requireOK(t, run(t, s.WriteTool(), WriteInput{Path: ".gitignore", Content: "skip.go\n"}))
	for _, repo := range []bool{false, true} {
		if repo {
			if err := os.Mkdir(filepath.Join(s.cwd, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		r := run(t, s.FindTool(), FindInput{Pattern: "*.go"})
		requireOK(t, r)
		if !strings.Contains(r.Content, ".hidden.go") || !strings.Contains(r.Content, "目录 名/代码.go") || strings.Contains(r.Content, "skip.go") {
			t.Fatal(r.Content)
		}
		r = run(t, s.FindTool(), FindInput{Pattern: "目录 名/*.go"})
		requireOK(t, r)
		if strings.TrimSpace(r.Content) != "目录 名/代码.go" {
			t.Fatal(r.Content)
		}
		limit := 1
		r = run(t, s.FindTool(), FindInput{Pattern: "*.go", Limit: &limit})
		requireOK(t, r)
		if !strings.Contains(r.Content, "limit reached") {
			t.Fatal(r.Content)
		}
	}
}
