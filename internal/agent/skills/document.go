package skills

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/lyonmu/kaguya/internal/agent/workspace"
	"go.yaml.in/yaml/v4"
)

const (
	Manifest         = "SKILL.md"
	MaxDocumentBytes = 64 << 10
	MaxResourceBytes = 32 << 10
	maxHeaderBytes   = 16 << 10
)

var (
	ErrInvalid  = errors.New("invalid skill document")
	ErrChanged  = errors.New("skill files changed")
	namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

type Metadata struct {
	Name        string
	Description string
}

type Document struct {
	Metadata
	Text     string
	Body     string
	Revision string
}

func ValidName(name string) bool { return len(name) <= 64 && namePattern.MatchString(name) }

func NewDocument(name, description, body string) ([]byte, error) {
	if !ValidName(name) || strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("%w: 名称或正文不符合要求", ErrInvalid)
	}
	header, err := yaml.Marshal(Metadata{Name: name, Description: strings.TrimSpace(description)})
	if err != nil {
		return nil, err
	}
	raw := []byte("---\n" + string(header) + "---\n\n" + strings.TrimSpace(body) + "\n")
	_, err = parseDocument(raw)
	return raw, err
}

func readHeader(reader *bufio.Reader) (Metadata, error) {
	var header bytes.Buffer
	line, err := reader.ReadString('\n')
	if err != nil || strings.TrimRight(strings.TrimPrefix(line, "\ufeff"), "\r\n") != "---" {
		return Metadata{}, fmt.Errorf("%w: 缺少 YAML frontmatter", ErrInvalid)
	}
	for {
		line, err = reader.ReadString('\n')
		if strings.TrimRight(line, "\r\n") == "---" {
			break
		}
		if err != nil || header.Len()+len(line) > maxHeaderBytes {
			return Metadata{}, fmt.Errorf("%w: frontmatter 未结束或超过大小限制", ErrInvalid)
		}
		header.WriteString(line)
	}
	var node yaml.Node
	if !utf8.Valid(header.Bytes()) || yaml.Unmarshal(header.Bytes(), &node) != nil ||
		len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode {
		return Metadata{}, fmt.Errorf("%w: frontmatter 必须为 YAML 映射", ErrInvalid)
	}
	var meta Metadata
	seen := make(map[string]bool, 2)
	fields := node.Content[0].Content
	for i := 0; i < len(fields); i += 2 {
		key, value := fields[i], fields[i+1]
		switch key.Value {
		case "name", "description":
			if seen[key.Value] || key.Tag != "!!str" || value.Kind != yaml.ScalarNode || value.Tag != "!!str" {
				return Metadata{}, fmt.Errorf("%w: %s 必须为唯一的字符串字段", ErrInvalid, key.Value)
			}
			seen[key.Value] = true
			if key.Value == "name" {
				meta.Name = value.Value
			} else {
				meta.Description = strings.TrimSpace(value.Value)
			}
		}
	}
	if !ValidName(meta.Name) || meta.Description == "" || utf8.RuneCountInString(meta.Description) > 1024 {
		return Metadata{}, fmt.Errorf("%w: name 或 description 缺失或不符合要求", ErrInvalid)
	}
	return meta, nil
}

func parseDocument(raw []byte) (Document, error) {
	doc := Document{Revision: digest(raw)}
	if len(raw) > MaxDocumentBytes || !textFile(raw) {
		return doc, fmt.Errorf("%w: 正文不是 UTF-8 文本或超过大小限制", ErrInvalid)
	}
	doc.Text = string(raw)
	reader := bufio.NewReader(bytes.NewReader(raw))
	meta, err := readHeader(reader)
	if err != nil {
		return doc, err
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		return doc, err
	}
	doc.Metadata, doc.Body = meta, strings.TrimSpace(string(body))
	return doc, nil
}

func textFile(raw []byte) bool { return utf8.Valid(raw) && bytes.IndexByte(raw, 0) < 0 }

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (e Entry) Open() (*os.Root, error) {
	root, err := e.Root.Open()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if e.linkInfo != nil && e.dirInfo == nil {
		return nil, ErrChanged
	}
	return e.openPackage(root)
}

// ReadDocument returns a bounded preview even when the frontmatter is invalid.
func (e Entry) ReadDocument(ctx context.Context) (Document, error) {
	root, err := e.Open()
	if err != nil {
		return Document{}, err
	}
	defer root.Close()
	info, err := root.Lstat(Manifest)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Document{}, err
	}
	if !sameVersion(info, e.fileInfo) {
		return Document{}, ErrChanged
	}
	if info == nil || !info.Mode().IsRegular() || info.Size() > MaxDocumentBytes {
		return Document{Revision: e.revision(nil)}, fmt.Errorf("%w: 入口缺失、不是普通文件或超过大小限制", ErrInvalid)
	}
	f, opened, err := workspace.OpenRegular(root, Manifest)
	if err != nil {
		return Document{Revision: e.revision(nil)}, err
	}
	defer f.Close()
	if !sameVersion(opened, info) {
		return Document{}, ErrChanged
	}
	if err = ctx.Err(); err != nil {
		return Document{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxDocumentBytes+1))
	if err != nil {
		return Document{}, err
	}
	after, err := f.Stat()
	if err != nil {
		return Document{}, err
	}
	if !sameVersion(after, opened) {
		return Document{}, ErrChanged
	}
	doc, err := parseDocument(raw)
	doc.Revision = e.revision(raw)
	return doc, err
}

// ReadResource interprets path inside an already selected package.
func (e Entry) ReadResource(ctx context.Context, path string) (string, error) {
	if !fs.ValidPath(path) || path == "." || path == Manifest || strings.ContainsAny(path, "\\\x00:") || len(path) > 1024 {
		return "", fmt.Errorf("%w: 资源路径无效", ErrInvalid)
	}
	root, err := e.Open()
	if err != nil {
		return "", err
	}
	defer root.Close()
	raw, err := workspace.ReadAll(ctx, root, path, MaxResourceBytes)
	if err != nil {
		return "", err
	}
	if !textFile(raw) {
		return "", fmt.Errorf("%w: 资源必须为 UTF-8 文本", ErrInvalid)
	}
	return string(raw), nil
}

// ResourceHints only exposes conventional directories that are inside the package.
func (e Entry) ResourceHints() []string {
	root, err := e.Open()
	if err != nil {
		return nil
	}
	defer root.Close()
	var hints []string
	for _, name := range []string{"references", "assets", "scripts"} {
		if info, err := root.Lstat(name); err == nil && info.IsDir() {
			hints = append(hints, name+"/")
		}
	}
	return hints
}
