package skills

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func linkSkill(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestLinkedSkillPinsTargetAcrossVersionChange(t *testing.T) {
	home := t.TempDir()
	versions := filepath.Join(t.TempDir(), "Example App", "Versions")
	for _, version := range []string{"one", "two"} {
		dir := filepath.Join(versions, version, "Resources", "example")
		putSkill(t, filepath.Dir(dir), "example", "---\nname: example\ndescription: Example\n---\n"+version)
		if err := os.Mkdir(filepath.Join(dir, "references"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "references", "note.md"), []byte(version), 0600); err != nil {
			t.Fatal(err)
		}
		linkSkill(t, home, filepath.Join(dir, "outside"))
	}
	active := filepath.Join(home, ".local", "current")
	linkSkill(t, filepath.Join(versions, "one"), active)
	linkSkill(t, "current/Resources/example", filepath.Join(home, ".local", "package"))
	linkSkill(t, filepath.Join(home, ".local", "package"), filepath.Join(home, ".agents", "skills", "example"))
	discover := func() Entry {
		t.Helper()
		catalog, err := Discover(t.Context(), Scope{Home: home})
		if err != nil || len(catalog.Entries) != 1 || catalog.Entries[0].Invalid {
			t.Fatalf("catalog=%+v err=%v", catalog, err)
		}
		return catalog.Entries[0]
	}
	e := discover()
	if e.CanDelete() || e.RelativeDir != "example" || !slices.Contains(e.ResourceHints(), "references/") {
		t.Fatal("wrong linked package metadata")
	}
	if doc, err := e.ReadDocument(t.Context()); err != nil || doc.Body != "one" {
		t.Fatalf("read document: %v", err)
	}
	if text, err := e.ReadResource(t.Context(), "references/note.md"); err != nil || text != "one" {
		t.Fatalf("read resource: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "private"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ReadResource(t.Context(), "outside/private"); err == nil {
		t.Fatal("resource escaped package")
	}
	if err := os.Remove(active); err != nil {
		t.Fatal(err)
	}
	linkSkill(t, filepath.Join(versions, "two"), active)
	if _, err := e.ReadResource(t.Context(), "references/note.md"); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale target: %v", err)
	}
	next := discover()
	if next.ID != e.ID || next.SameDirectory(e) {
		t.Fatal("switch must retain user preference but change directory identity")
	}
	if doc, err := next.ReadDocument(t.Context()); err != nil || doc.Body != "two" {
		t.Fatalf("updated skill: %v", err)
	}
}

func TestLinkedSkillScopeAndInvalidLinks(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(home, "project")
	const doc = "---\nname: sample\ndescription: Sample\n---\nBody"
	putSkill(t, project, "sample", doc)
	putSkill(t, home, "external", doc)
	linkSkill(t, "../sample", filepath.Join(project, ".skill", "sample"))
	linkSkill(t, filepath.Join(home, "external"), filepath.Join(project, ".skill", "escaped"))
	user := filepath.Join(home, ".kaguya", "skills")
	linkSkill(t, "../../external", filepath.Join(user, "alias"))
	linkSkill(t, "cycle", filepath.Join(user, "cycle"))
	linkSkill(t, "missing", filepath.Join(user, "dangling"))
	linkSkill(t, "../../external/SKILL.md", filepath.Join(user, "file"))
	linkSkill(t, filepath.Join(home, "external", Manifest), filepath.Join(home, "bad", Manifest))
	linkSkill(t, "../../bad", filepath.Join(user, "manifest"))
	catalog, err := Discover(t.Context(), Scope{Home: home, ProjectID: "1", ProjectPath: project})
	if err != nil || len(catalog.Entries) != 7 {
		t.Fatalf("entries=%+v err=%v", catalog.Entries, err)
	}
	for _, e := range catalog.Entries {
		valid := e.Directory == "sample" || e.Directory == "alias"
		if e.Invalid == valid || e.CanDelete() {
			t.Errorf("directory=%s invalid=%v delete=%v", e.Directory, e.Invalid, e.CanDelete())
		}
		if _, err := e.ReadDocument(t.Context()); (err == nil) != valid {
			t.Errorf("directory=%s err=%v", e.Directory, err)
		}
	}
}
