package skills

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lyonmu/kaguya/internal/agent/workspace"
)

type Source string

const (
	Project        Source = "project"
	User           Source = "user"
	Shared         Source = "shared"
	InstallMarker         = ".kaguya-installing"
	maxDirectories        = 512
)

type Scope struct {
	Home        string
	ProjectID   string
	ProjectPath string
}

type Root struct {
	Source Source
	Name   string
	scope  Scope
	info   fs.FileInfo
}

func (r Root) Path() string {
	if r.Source == Project {
		return filepath.Join(r.scope.ProjectPath, r.Name)
	}
	return filepath.Join(r.scope.Home, filepath.FromSlash(r.Name))
}

func (r Root) Open() (*os.Root, error) {
	home, err := os.OpenRoot(r.scope.Home)
	if err != nil {
		return nil, err
	}
	defer home.Close()
	relative, err := filepath.Rel(r.scope.Home, r.Path())
	if err != nil {
		return nil, err
	}
	return openRelativeDir(home, relative, r.info, false)
}

type Diagnostic struct {
	Source  Source `json:"source"`
	Root    string `json:"root"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Entry struct {
	ID string
	Metadata
	Root         Root
	Directory    string
	RelativeDir  string
	ProjectID    string
	WorkspaceKey string
	Invalid      bool
	Diagnostic   string
	linkInfo     fs.FileInfo
	dirInfo      fs.FileInfo
	fileInfo     fs.FileInfo
}

func (e Entry) revision(raw []byte) string {
	// Directory identity is also rechecked with SameFile before disk mutations.
	data, _ := json.Marshal([]any{e.ID, fileRevision(e.dirInfo), fileRevision(e.fileInfo), digest(raw)})
	return digest(data)
}

func fileRevision(info fs.FileInfo) any {
	if info == nil {
		return nil
	}
	// Do not key a confirmation on atime or stat data unrelated to file identity.
	return []any{info.Size(), info.Mode(), info.ModTime().UTC().Format(time.RFC3339Nano), fileIdentity(info)}
}

func (e Entry) SameDirectory(other Entry) bool { return os.SameFile(e.dirInfo, other.dirInfo) }

type Catalog struct {
	Entries     []Entry
	Diagnostics []Diagnostic
	Roots       []Root
}

func Discover(ctx context.Context, scope Scope) (Catalog, error) {
	var catalog Catalog
	if scope.ProjectID != "" {
		names, err := projectRootNames(scope)
		if err != nil {
			catalog.Diagnostics = append(catalog.Diagnostics, diagnostic(Project, ".skill / .Skill", err))
		} else {
			for _, name := range names {
				catalog.Roots = append(catalog.Roots, Root{Source: Project, Name: name, scope: scope})
			}
		}
	}
	catalog.Roots = append(catalog.Roots, Root{Source: User, Name: ".kaguya/skills", scope: scope}, Root{Source: Shared, Name: ".agents/skills", scope: scope})
	for i := range catalog.Roots {
		root := &catalog.Roots[i]
		entries, err := scanRoot(ctx, root)
		if ctx.Err() != nil {
			return Catalog{}, ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			catalog.Diagnostics = append(catalog.Diagnostics, diagnostic(root.Source, root.Name, err))
			continue
		}
		catalog.Entries = append(catalog.Entries, entries...)
	}
	return catalog, nil
}

func diagnostic(source Source, root string, err error) Diagnostic {
	const unavailable = "无法读取 Skill 来源，请检查目录和权限"
	if errors.Is(err, errDirectoryLimit) {
		return Diagnostic{source, root, "directory_limit", "Skill 来源目录超出扫描上限"}
	}
	return Diagnostic{source, root, "unreadable", unavailable}
}

var errDirectoryLimit = errors.New("skill directory limit exceeded")

func projectRootNames(scope Scope) ([]string, error) {
	home, err := os.OpenRoot(scope.Home)
	if err != nil {
		return nil, err
	}
	defer home.Close()
	relative, err := filepath.Rel(scope.Home, scope.ProjectPath)
	if err != nil {
		return nil, err
	}
	root, err := openRelativeDir(home, relative, nil, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	lower, lowErr := root.Lstat(".skill")
	upper, upErr := root.Lstat(".Skill")
	if lowErr == nil && upErr == nil && os.SameFile(lower, upper) {
		dir, err := root.Open(".")
		if err != nil {
			return nil, err
		}
		defer dir.Close()
		for {
			entries, err := dir.ReadDir(64)
			for _, entry := range entries {
				if entry.Name() == ".skill" || entry.Name() == ".Skill" {
					return []string{entry.Name()}, nil
				}
			}
			if err != nil {
				return nil, err
			}
		}
	}
	return []string{".skill", ".Skill"}, nil
}

func scanRoot(ctx context.Context, source *Root) ([]Entry, error) {
	root, err := source.Open()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	source.info, err = root.Stat(".")
	if err != nil {
		return nil, err
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var entries []Entry
	candidates := 0
	for {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		batch, readErr := dir.ReadDir(64)
		for _, info := range batch {
			if strings.HasPrefix(info.Name(), ".") || (!info.IsDir() && info.Type()&fs.ModeSymlink == 0) {
				continue
			}
			candidates++
			if candidates > maxDirectories {
				return nil, errDirectoryLimit
			}
			entry, ok := readEntry(root, *source, info.Name())
			if ok {
				entries = append(entries, entry)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Directory, b.Directory) })
	return entries, nil
}

func readEntry(root *os.Root, source Root, name string) (Entry, bool) {
	e := source.Entry(name)
	invalid := func(message string) (Entry, bool) {
		e.Invalid, e.Diagnostic = true, message
		return e, true
	}
	var err error
	e.dirInfo, err = root.Lstat(name)
	if err != nil {
		return invalid("无法检查 Skill 目录")
	}
	if e.dirInfo.Mode()&fs.ModeSymlink != 0 {
		e.linkInfo, e.dirInfo = e.dirInfo, nil
	}
	pkg, err := e.openPackage(root)
	if err != nil {
		if e.linkInfo != nil {
			return invalid("Skill 目录链接不可访问或超出允许范围")
		}
		return invalid("无法访问 Skill 目录")
	}
	defer pkg.Close()
	if e.linkInfo != nil {
		e.dirInfo, err = pkg.Stat(".")
		if err != nil {
			return invalid("无法检查 Skill 链接目标")
		}
	}
	_, markerErr := pkg.Lstat(InstallMarker)
	e.fileInfo, err = pkg.Lstat(Manifest)
	if markerErr == nil {
		return invalid("Skill 尚未安装完成")
	}
	if errors.Is(err, fs.ErrNotExist) {
		if e.linkInfo != nil {
			return invalid("Skill 链接目标缺少 SKILL.md")
		}
		return Entry{}, false
	}
	if err != nil || !e.fileInfo.Mode().IsRegular() || e.fileInfo.Size() > MaxDocumentBytes {
		return invalid("SKILL.md 不是可访问的普通文件，或超过大小限制")
	}
	f, opened, err := workspace.OpenRegular(pkg, Manifest)
	if err != nil {
		return invalid("无法读取 SKILL.md")
	}
	defer f.Close()
	if !sameVersion(e.fileInfo, opened) {
		return invalid("SKILL.md 已变更，请刷新")
	}
	meta, err := readHeader(bufio.NewReader(io.LimitReader(f, maxHeaderBytes+128)))
	if err != nil {
		return invalid(err.Error())
	}
	e.Metadata = meta
	if meta.Name != name {
		e.Diagnostic = "name 与包目录名不同"
	}
	return e, true
}

// Only a package entry may be a link. Keep the source and target identities
// separate: an application upgrade can retarget an intermediate link.
func (e Entry) openPackage(parent *os.Root) (*os.Root, error) {
	if e.linkInfo == nil {
		return openDir(parent, e.Directory, e.dirInfo)
	}
	path := filepath.Join(e.Root.Path(), e.Directory)
	info, err := os.Lstat(path)
	if err != nil || !os.SameFile(e.linkInfo, info) {
		return nil, ErrChanged
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, ErrChanged
	}
	// A repository must not expose arbitrary host files as a project skill.
	// Open the resolved components without following further links.
	base, relative := filepath.Dir(target), filepath.Base(target)
	if e.Root.Source == Project {
		inside, err := filepath.Rel(e.Root.scope.ProjectPath, target)
		if err != nil || !filepath.IsLocal(inside) {
			return nil, ErrChanged
		}
		// Reopen from the same trusted base as Root.Open, not a project
		// path which could itself have become a symlink since discovery.
		base = e.Root.scope.Home
		relative, err = filepath.Rel(base, target)
		if err != nil {
			return nil, ErrChanged
		}
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	pkg, err := openRelativeDir(root, relative, e.dirInfo, false)
	if err != nil {
		return nil, err
	}
	current, err := parent.Lstat(e.Directory)
	if err != nil || !os.SameFile(current, e.linkInfo) {
		pkg.Close()
		return nil, ErrChanged
	}
	return pkg, nil
}

func openDir(parent *os.Root, name string, expected fs.FileInfo) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || expected != nil && !os.SameFile(info, expected) {
		return nil, ErrChanged
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err == nil && os.SameFile(info, opened) {
		return root, nil
	}
	root.Close()
	return nil, errors.Join(ErrChanged, err)
}

func openRelativeDir(parent *os.Root, name string, expected fs.FileInfo, create bool) (*os.Root, error) {
	if !filepath.IsLocal(name) {
		return nil, ErrChanged
	}
	parts := strings.Split(name, string(filepath.Separator))
	current := parent
	for i, part := range parts {
		var identity fs.FileInfo
		if i == len(parts)-1 {
			identity = expected
		}
		next, err := openDir(current, part, identity)
		if create && errors.Is(err, fs.ErrNotExist) {
			if err = current.Mkdir(part, 0700); err == nil || errors.Is(err, fs.ErrExist) {
				next, err = openDir(current, part, identity)
			}
		}
		if current != parent {
			current.Close()
		}
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

func sameVersion(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func ValidID(value string) bool {
	data, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(data) == sha256.Size
}

// Effective selects the first enabled, valid entry of each name, in discovery order.
func Effective(entries []Entry, enabled map[string]bool) []Entry {
	result := make([]Entry, 0)
	names := make(map[string]bool)
	for _, entry := range entries {
		if !entry.Invalid && enabled[entry.ID] && !names[entry.Name] {
			result = append(result, entry)
			names[entry.Name] = true
		}
	}
	return result
}

func (e Entry) Revalidate() error {
	root, err := e.Open()
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(Manifest)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !sameVersion(e.fileInfo, info) {
		return fmt.Errorf("%w: SKILL.md", ErrChanged)
	}
	return nil
}

// OpenWritableRoot creates a managed source when necessary and returns a pinned handle.
// The caller holds the project/workspace mutation gate.
func (s Scope) OpenWritableRoot(source Source) (Root, *os.Root, error) {
	root := Root{Source: source, scope: s}
	switch source {
	case User:
		root.Name = ".kaguya/skills"
	case Project:
		names, err := projectRootNames(s)
		if err != nil {
			return Root{}, nil, err
		}
		root.Name = names[0]
		for _, name := range names {
			candidate := Root{Source: Project, Name: name, scope: s}
			open, err := candidate.Open()
			if err == nil {
				candidate.info, err = open.Stat(".")
				if err != nil {
					open.Close()
					return Root{}, nil, err
				}
				return candidate, open, nil
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return Root{}, nil, err
			}
		}
	default:
		return Root{}, nil, ErrInvalid
	}
	home, err := os.OpenRoot(s.Home)
	if err != nil {
		return Root{}, nil, err
	}
	defer home.Close()
	parentPath, err := filepath.Rel(s.Home, filepath.Dir(root.Path()))
	if err != nil {
		return Root{}, nil, err
	}
	parent, err := openRelativeDir(home, parentPath, nil, source == User)
	if err != nil {
		return Root{}, nil, err
	}
	defer parent.Close()
	name := filepath.Base(root.Path())
	if err = parent.Mkdir(name, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return Root{}, nil, err
	}
	open, err := openDir(parent, name, nil)
	if err != nil {
		return Root{}, nil, err
	}
	root.info, err = open.Stat(".")
	if err != nil {
		open.Close()
		return Root{}, nil, err
	}
	return root, open, nil
}

func (r Root) Entry(directory string) Entry {
	e := Entry{Metadata: Metadata{Name: directory}, Root: r, Directory: directory, RelativeDir: directory}
	if r.Source == Project {
		e.ProjectID = r.scope.ProjectID
		e.WorkspaceKey = digest([]byte(r.scope.ProjectPath))
		e.RelativeDir = r.Name + "/" + directory
	}
	key, _ := json.Marshal([]string{string(r.Source), e.ProjectID, e.WorkspaceKey, e.RelativeDir})
	hash := sha256.Sum256(key)
	e.ID = base64.RawURLEncoding.EncodeToString(hash[:])
	return e
}

func (e Entry) CanDelete() bool {
	return e.Root.Source != Shared && e.linkInfo == nil && e.dirInfo != nil && e.dirInfo.IsDir()
}
