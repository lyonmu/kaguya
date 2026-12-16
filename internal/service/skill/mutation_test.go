package skill

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lyonmu/kaguya/internal/agent/skills"
	"github.com/lyonmu/kaguya/internal/db"
	dto "github.com/lyonmu/kaguya/internal/dto/skill"
	"github.com/lyonmu/kaguya/internal/global"
	projectsvc "github.com/lyonmu/kaguya/internal/service/project"
	"go.uber.org/zap"
)

func TestSkillManagedPackages(t *testing.T) {
	cfg := setupSkillDB(t)
	ctx := t.Context()
	svc := Service{}
	home := filepath.Dir(cfg.Path)
	shared := filepath.Join(home, ".agents/skills/check")
	if err := os.MkdirAll(filepath.Join(shared, "references"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(shared, skills.Manifest), "---\nname: check\ndescription: Check changes\n---\nCheck.\n")
	write(filepath.Join(shared, "references", "notes.md"), "fixture")
	list, err := svc.List(ctx, "")
	if err != nil || len(list.Items) != 1 || list.Items[0].CanDelete || !list.Items[0].Enabled || list.Items[0].Status != "active" {
		t.Fatalf("shared list=%+v err=%v", list, err)
	}
	original := list.Items[0]
	if _, err := svc.Delete(ctx, "", original.ID, "any"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("shared remove: %v", err)
	}
	if _, err := svc.SetEnabled(ctx, "", original.ID, true); err != nil {
		t.Fatal(err)
	}
	req := dto.CreateReq{Operation: "copy", Source: "user", SourceID: original.ID}
	link := filepath.Join(shared, "references", "link.md")
	if err := os.Symlink("notes.md", link); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, req); !errors.Is(err, skills.ErrInvalid) {
		t.Fatalf("copy should reject a symlink resource: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".kaguya/skills/check")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed copy should leave no installed package: %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	created, err := svc.Create(ctx, req)
	if err != nil || !created.Enabled || created.Status != "active" || created.Fallback == nil || created.Fallback.ID != original.ID {
		t.Fatalf("create=%+v err=%v", created, err)
	}
	file := filepath.Join(home, ".kaguya/skills/check/references/notes.md")
	if raw, err := os.ReadFile(file); err != nil || string(raw) != "fixture" {
		t.Fatalf("copied attachment %q: %v", raw, err)
	}
	if _, err := svc.Create(ctx, req); !errors.Is(err, ErrConflict) {
		t.Fatalf("copy conflict: %v", err)
	}
	item, err := svc.SetEnabled(ctx, "", created.ID, true)
	if err != nil || item.Fallback == nil || item.Fallback.ID != original.ID {
		t.Fatalf("enable=%+v err=%v", item, err)
	}
	preview, err := svc.Detail(ctx, "", created.ID)
	if err != nil || preview.Revision == "" || preview.Document == "" {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
	write(filepath.Join(home, ".kaguya/skills/check", skills.Manifest), preview.Document+"edited by owner")
	if _, err := svc.Delete(ctx, "", created.ID, preview.Revision); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete did not detect change: %v", err)
	}
	preview, err = svc.Detail(ctx, "", created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := svc.Delete(ctx, "", created.ID, preview.Revision); err != nil || !result.Removed || result.CleanupFailed {
		t.Fatalf("delete=%+v err=%v", result, err)
	}
	effective, err := svc.Effective(ctx, dto.EffectiveReq{})
	if err != nil || len(effective.Items) != 1 || effective.Items[0].ID != original.ID {
		t.Fatalf("fallback=%+v err=%v", effective, err)
	}
	reinstalled, err := svc.Create(ctx, req)
	if err != nil || reinstalled.ID != created.ID || !reinstalled.Enabled || reinstalled.Status != "active" {
		t.Fatalf("reinstall=%+v err=%v", reinstalled, err)
	}
}

func TestSkillProjectWorkspaceMove(t *testing.T) {
	cfg := setupSkillDB(t)
	ctx := t.Context()
	home := filepath.Dir(cfg.Path)
	logger := global.Logger
	global.Logger = zap.NewNop()
	t.Cleanup(func() { global.Logger = logger })
	first, next := filepath.Join(home, "first"), filepath.Join(home, "next")
	for _, dir := range []string{first, next} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.EntClient.KaguyaProject.Create().SetID("1").SetName("project").SetPath(first).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	svc := Service{}
	item, err := svc.Create(ctx, dto.CreateReq{Operation: "create", Source: "project", ProjectID: "1", Name: "check", Description: "Check changes", Body: "Check."})
	if err != nil || item.RelativeDir != ".skill/check" || !item.Enabled || item.Status != "active" {
		t.Fatalf("project create=%+v err=%v", item, err)
	}
	entry, _, err := svc.find(ctx, "1", item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.EntClient.KaguyaProject.UpdateOneID("1").SetPath(next).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := revalidate(ctx, entry); !errors.Is(err, ErrConflict) {
		t.Fatalf("project move: %v", err)
	}
	if _, err := svc.SetEnabled(ctx, "", item.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-scope enable: %v", err)
	}
	if err := (&projectsvc.ProjectSvc{}).Delete(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.List(ctx, "1"); !errors.Is(err, projectsvc.ErrNotFound) {
		t.Fatalf("deleted project scope: %v", err)
	}
	if _, err := os.Stat(filepath.Join(first, ".skill/check", skills.Manifest)); err != nil {
		t.Fatalf("project package should remain on disk: %v", err)
	}
}

func TestLinkedSharedSkillManagement(t *testing.T) {
	cfg := setupSkillDB(t)
	ctx, svc := t.Context(), Service{}
	home := filepath.Dir(cfg.Path)
	shared := filepath.Join(home, ".agents", "skills")
	if err := os.MkdirAll(shared, 0700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	for file, content := range map[string]string{
		skills.Manifest: "---\nname: linked\ndescription: Example\n---\nInstructions.",
		"note.md":       "reference",
	} {
		if err := os.WriteFile(filepath.Join(target, file), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, filepath.Join(shared, "linked")); err != nil {
		t.Fatal(err)
	}
	list, err := svc.List(ctx, "")
	if err != nil || len(list.Items) != 1 || list.Items[0].Status != "active" || !list.Items[0].Enabled || list.Items[0].CanDelete {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	id := list.Items[0].ID
	detail, err := svc.Detail(ctx, "", id)
	if err != nil || detail.Document == "" || detail.Revision == "" {
		t.Fatalf("detail: %v", err)
	}
	if _, err = svc.Delete(ctx, "", id, detail.Revision); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("delete link: %v", err)
	}
	if _, err = svc.SetEnabled(ctx, "", id, false); err != nil {
		t.Fatal(err)
	}
	if snapshot, err := svc.Discover(ctx, ""); err != nil || len(snapshot.Effective) != 0 {
		t.Fatalf("disabled link still effective: %v", err)
	}
	if item, err := svc.SetEnabled(ctx, "", id, true); err != nil || item.Status != "active" {
		t.Fatalf("enable: %+v %v", item, err)
	}
	copied, err := svc.Create(ctx, dto.CreateReq{Source: "user", Operation: "copy", SourceID: id})
	if err != nil || !copied.CanDelete || copied.Status != "active" {
		t.Fatalf("copy=%+v err=%v", copied, err)
	}
	file := filepath.Join(home, ".kaguya", "skills", "linked", "note.md")
	if err := os.WriteFile(filepath.Join(target, "note.md"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "reference" {
		t.Fatal("copy must be independent of the link target")
	}
}
