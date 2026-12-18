package tools

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"charm.land/fantasy"
	"github.com/lyonmu/kaguya/internal/agent/workspace"
)

type LsInput struct {
	Path  string `json:"path,omitempty" description:"Directory inside the project. Omit for the project root; not a glob."`
	Limit *int   `json:"limit,omitempty" description:"Maximum entries, 1-100000; omit for 500."`
}
type FindInput struct {
	Pattern string `json:"pattern" description:"Glob pattern, e.g. *.go or src/**/*.ts."`
	Path    string `json:"path,omitempty" description:"Search directory inside the project; omit for the project root."`
	Limit   *int   `json:"limit,omitempty" description:"Maximum results, 1-100000; omit for 1000."`
}
type GrepInput struct {
	Pattern    string `json:"pattern" description:"Regex or literal search pattern."`
	Path       string `json:"path,omitempty" description:"Existing file or search directory inside the project; omit for the project root."`
	Glob       string `json:"glob,omitempty" description:"Optional file filter, e.g. *.go. Put the content query in pattern, not here."`
	IgnoreCase bool   `json:"ignoreCase,omitempty" description:"Case-insensitive content matching; defaults to false."`
	Literal    bool   `json:"literal,omitempty" description:"Use true for exact text, false for regex. Default false."`
	Context    int    `json:"context,omitempty" description:"Integer number of surrounding lines on each side, 0-1000; omit for 0."`
	Limit      *int   `json:"limit,omitempty" description:"Maximum matches, 1-100000; omit for 100."`
}

func (s *Set) LsTool() fantasy.AgentTool {
	return tool(s, "ls", `List direct children of one directory, including dotfiles, sorted with / on directory names. This does not read files or recurse; use find for recursive path discovery. Returns at most limit entries or 50KB, default 500. Example: {"path":"src","limit":100}. Omit path for the project root.`, s.ls)
}
func (s *Set) FindTool() fantasy.AgentTool {
	return tool(s, "find", `Find project paths recursively by glob; does not search file contents. pattern is a glob, not regex or a shell command. path is the search directory; default project root. Uses host fd, respects .gitignore and includes hidden files. Returns at most limit paths or 50KB, default 1000. Example: {"pattern":"*.go","path":"src","limit":100}.`, s.find)
}
func (s *Set) GrepTool() fantasy.AgentTool {
	return tool(s, "grep", `Search file contents with host ripgrep. pattern is regex by default; set literal:true to search exact text containing regex punctuation. path selects a file/directory; glob filters filenames. Returns paths and line numbers, at most limit matches or 50KB (default 100); long matching lines are truncated to 500 characters. Respects .gitignore and includes hidden files. Example: {"pattern":"func main(","literal":true,"glob":"*.go","context":2,"limit":20}.`, s.grep)
}
func effectiveLimit(value *int, fallback int) (int, error) {
	if value == nil {
		return fallback, nil
	}
	if *value <= 0 || *value > 100000 {
		return 0, errors.New("limit must be between 1 and 100000")
	}
	return *value, nil
}
func (s *Set) searchPath(path string) (string, string, error) {
	if path == "" {
		path = "."
	}
	rel, err := s.resolve(path)
	if err != nil {
		return "", "", err
	}
	// Search processes do not follow directory links by default. Resolve the explicit
	// search root once, then validate it through the pinned workspace handle.
	abs, err := filepath.EvalSymlinks(filepath.Join(s.cwd, rel))
	if err != nil {
		return "", "", err
	}
	rel, err = s.resolve(abs)
	if err != nil {
		return "", "", err
	}
	if _, err := s.root.Stat(rel); err != nil {
		return "", "", err
	}
	return rel, abs, nil
}

// inGitRepository 报告搜索根是否位于 git 仓库内（.git 可以是目录或 worktree 文件）。
// 搜索工具据此决定是否追加 --no-require-git，让 .gitignore 在非仓库目录同样生效。
func inGitRepository(path string) bool {
	for p := path; ; p = filepath.Dir(p) {
		if _, err := os.Stat(filepath.Join(p, ".git")); err == nil {
			return true
		}
		if filepath.Dir(p) == p {
			return false
		}
	}
}
func listResponse(lines []string, limit int, empty string) fantasy.ToolResponse {
	if len(lines) == 0 {
		return fantasy.NewTextResponse(empty)
	}
	more := len(lines) > limit
	if more {
		lines = lines[:limit]
	}
	r := truncate(strings.Join(lines, "\n"), 100000, false)
	text := r.Content
	if more {
		text += fmt.Sprintf("\n\n[%d results limit reached; increase limit or refine the search.]", limit)
	}
	if r.Truncated {
		text += "\n\n[50KB output limit reached; refine the search.]"
	}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(text), map[string]any{"truncation": r, "limitReached": more})
}
func (s *Set) ls(ctx context.Context, in LsInput) (fantasy.ToolResponse, error) {
	limit, err := effectiveLimit(in.Limit, 500)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	path, _, err := s.searchPath(in.Path)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	info, err := s.root.Stat(path)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	if !info.IsDir() {
		return fantasy.ToolResponse{}, errors.New("path must be a directory")
	}
	// ls 打开的是目录：只需非阻塞打开，regular 限制由调用方按类型处理。
	f, err := workspace.OpenNonblock(s.root, path)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	sort.Slice(entries, func(i, j int) bool {
		a, b := strings.ToLower(entries[i].Name()), strings.ToLower(entries[j].Name())
		if a == b {
			return entries[i].Name() < entries[j].Name()
		}
		return a < b
	})
	lines := []string{}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return fantasy.ToolResponse{}, err
		}
		name := entry.Name()
		if entry.IsDir() {
			name += "/"
		}
		lines = append(lines, name)
		if len(lines) > limit {
			break
		}
	}
	return listResponse(lines, limit, "(empty directory)"), nil
}

type cappedBuffer struct{ strings.Builder }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if remain := MaxBytes - b.Len(); remain > 0 {
		b.Builder.Write(p[:min(len(p), remain)])
	}
	return n, nil
}
func nulLines(data []byte, atEOF bool) (int, []byte, error) {
	for i, c := range data {
		if c == 0 {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// streamCommand bounds memory, distinguishes no matches from failure, and reaps
// the process on parse failure, cancellation or an intentional result limit.
func (s *Set) streamCommand(ctx context.Context, command string, args []string, nul bool, consume func(string) (bool, error)) error {
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = s.cwd
	configureProcess(cmd)
	var stderr cappedBuffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("%s unavailable or failed to start: %w", command, err)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), MaxFileBytes)
	if nul {
		scanner.Split(nulLines)
	}
	stopped := false
	var parseErr error
	for scanner.Scan() {
		stop, e := consume(scanner.Text())
		if e != nil || stop {
			stopped = true
			parseErr = e
			_ = cmd.Cancel()
			break
		}
	}
	if scanner.Err() != nil {
		parseErr = scanner.Err()
		_ = cmd.Cancel()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if parseErr != nil {
		return parseErr
	}
	if stopped {
		return nil
	}
	if err != nil {
		var exit *exec.ExitError
		if command == "rg" && errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil
		}
		return fmt.Errorf("%s failed: %w: %s", command, err, stderr.String())
	}
	return nil
}

func findCommand() (string, error) {
	cmd, err := exec.LookPath("fd")
	if runtime.GOOS != "linux" || !errors.Is(err, exec.ErrNotFound) {
		return cmd, err
	}
	// LookPath 在整个 PATH 都没有可执行候选时也会用 ErrNotFound 表示权限错误。
	// 确认 fd 确实不存在，不能用另一个程序掩盖权限、链接或启动问题。
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		candidate := filepath.Join(dir, "fd")
		if _, statErr := os.Lstat(candidate); statErr == nil {
			return "", fmt.Errorf("fd is not executable: %s", candidate)
		} else if !os.IsNotExist(statErr) {
			return "", statErr
		}
	}
	cmd, err = exec.LookPath("fdfind")
	if errors.Is(err, exec.ErrNotFound) {
		return "", fmt.Errorf("fd and fdfind unavailable; install fd-find: %w", err)
	}
	return cmd, err
}

func (s *Set) find(ctx context.Context, in FindInput) (fantasy.ToolResponse, error) {
	limit, err := effectiveLimit(in.Limit, 1000)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	if in.Pattern == "" {
		return fantasy.ToolResponse{}, errors.New("pattern is required")
	}
	_, path, err := s.searchPath(in.Path)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	args := []string{"--glob", "--color=never", "--hidden", "--print0", "--max-results", strconv.Itoa(limit + 1), "--exclude", ".kaguya/tool-output"}
	if !inGitRepository(path) {
		args = append(args, "--no-require-git")
	}
	pattern := in.Pattern
	if strings.Contains(pattern, "/") {
		args = append(args, "--full-path")
		if !strings.HasPrefix(pattern, "/") && !strings.HasPrefix(pattern, "**/") {
			pattern = "**/" + pattern
		}
	}
	args = append(args, "--", pattern, path)
	lines := []string{}
	command, err := findCommand()
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	err = s.streamCommand(ctx, command, args, true, func(line string) (bool, error) {
		suffix := ""
		if strings.HasSuffix(line, "/") {
			suffix = "/"
		}
		rel, e := filepath.Rel(path, line)
		if e != nil {
			return false, e
		}
		lines = append(lines, filepath.ToSlash(rel)+suffix)
		return len(lines) > limit, nil
	})
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	return listResponse(lines, limit, "No files found matching pattern"), nil
}

type rgText struct {
	Text  *string `json:"text"`
	Bytes string  `json:"bytes"`
}

func (v rgText) value() (string, error) {
	if v.Text != nil {
		return *v.Text, nil
	}
	b, err := base64.StdEncoding.DecodeString(v.Bytes)
	return string(b), err
}
func (s *Set) grep(ctx context.Context, in GrepInput) (fantasy.ToolResponse, error) {
	limit, err := effectiveLimit(in.Limit, 100)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	if in.Context < 0 || in.Context > 1000 {
		return fantasy.ToolResponse{}, errors.New("context must be between 0 and 1000")
	}
	rel, path, err := s.searchPath(in.Path)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	info, err := s.root.Stat(rel)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	args := []string{"--json", "--line-number", "--color=never", "--hidden", "--glob", "!.kaguya/tool-output/**"}
	if !inGitRepository(path) {
		args = append(args, "--no-require-git")
	}
	if in.IgnoreCase {
		args = append(args, "--ignore-case")
	}
	if in.Literal {
		args = append(args, "--fixed-strings")
	}
	if in.Glob != "" {
		args = append(args, "--glob", in.Glob)
	}
	args = append(args, "--", in.Pattern, path)
	type match struct {
		path, text string
		line       int
	}
	matches := []match{}
	err = s.streamCommand(ctx, "rg", args, false, func(line string) (bool, error) {
		var event struct {
			Type string `json:"type"`
			Data struct {
				Path  rgText `json:"path"`
				Lines rgText `json:"lines"`
				Line  int    `json:"line_number"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			return false, err
		}
		if event.Type != "match" {
			return false, nil
		}
		p, e := event.Data.Path.value()
		if e != nil {
			return false, e
		}
		text, e := event.Data.Lines.value()
		if e != nil {
			return false, e
		}
		matches = append(matches, match{p, text, event.Data.Line})
		return len(matches) > limit, nil
	})
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	if len(matches) == 0 {
		return fantasy.NewTextResponse("No matches found"), nil
	}
	more := len(matches) > limit
	if more {
		matches = matches[:limit]
	}
	lines := []string{}
	outputBytes := 0
	longLines := false
	emit := func(p string, line int, text string, matching bool) {
		r := []rune(text)
		if len(r) > 500 {
			text = string(r[:500]) + "... [truncated]"
			longLines = true
		}
		separator := ":"
		if !matching {
			separator = "-"
		}
		formatted := fmt.Sprintf("%s%s%d%s %s", p, separator, line, separator, text)
		if len(lines) > 0 {
			outputBytes++ // strings.Join 使用的分隔换行。
		}
		outputBytes += len(formatted)
		lines = append(lines, formatted)
	}
	// 同一文件的匹配通常连续出现，这里按路径缓存已切分的行，避免每个匹配重读整份文件；
	// 缓存总量设上限，避免多个大文件同时驻留内存。
	const contextCacheBytes = 32 << 20
	contexts := map[string][]string{}
	cachedBytes := 0
	for _, m := range matches {
		if ctx.Err() != nil {
			return fantasy.ToolResponse{}, ctx.Err()
		}
		display := filepath.Base(m.path)
		if info.IsDir() {
			display, err = filepath.Rel(path, m.path)
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
		}
		if in.Context == 0 {
			emit(filepath.ToSlash(display), m.line, strings.TrimSuffix(normalizeLF(m.text), "\n"), true)
			continue
		}
		p, err := s.resolve(m.path)
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		all, cached := contexts[m.path]
		if !cached {
			data, readErr := s.readBytes(ctx, p)
			if readErr != nil {
				return fantasy.ToolResponse{}, readErr
			}
			all = strings.Split(normalizeLF(string(data)), "\n")
			if cachedBytes+len(data) <= contextCacheBytes {
				contexts[m.path] = all
				cachedBytes += len(data)
			}
		}
		for i := max(1, m.line-in.Context); i <= min(len(all), m.line+in.Context); i++ {
			emit(filepath.ToSlash(display), i, all[i-1], i == m.line)
		}
		if outputBytes > MaxBytes {
			break
		}
	}
	r := truncate(strings.Join(lines, "\n"), 100000, false)
	text := r.Content
	if more {
		text += fmt.Sprintf("\n\n[%d matches limit reached; increase limit or refine the pattern.]", limit)
	}
	if r.Truncated {
		text += "\n\n[50KB output limit reached.]"
	}
	if longLines {
		text += "\n\n[Some lines truncated to 500 characters; use read for full lines.]"
	}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(text), map[string]any{"truncation": r, "matchLimitReached": more, "linesTruncated": longLines}), nil
}
