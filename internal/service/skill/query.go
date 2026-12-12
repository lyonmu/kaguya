package skill

import (
	"context"
	"errors"
	"io/fs"

	"github.com/lyonmu/kaguya/internal/agent/skills"
	"github.com/lyonmu/kaguya/internal/db"
	dto "github.com/lyonmu/kaguya/internal/dto/skill"
	"github.com/lyonmu/kaguya/internal/ent"
	"github.com/lyonmu/kaguya/internal/ent/kaguyaconversation"
)

func (s Service) List(ctx context.Context, projectID string) (dto.ListResp, error) {
	snapshot, err := s.Discover(ctx, projectID)
	if err != nil {
		return dto.ListResp{}, err
	}
	resp := dto.ListResp{Items: make([]dto.Item, 0), Diagnostics: diagnostics(snapshot, projectID, false)}
	index := indexEffective(snapshot)
	for _, e := range snapshot.Entries {
		if e.ProjectID == projectID {
			resp.Items = append(resp.Items, index.item(e))
		}
	}
	return resp, nil
}

func (s Service) Effective(ctx context.Context, req dto.EffectiveReq) (dto.EffectiveResp, error) {
	var disabled []string
	projectID := req.ProjectID
	if req.ConversationID != "" {
		row, err := db.EntClient.KaguyaConversation.Query().Where(
			kaguyaconversation.IDEQ(req.ConversationID), kaguyaconversation.DeletedAtIsNil(),
		).Only(ctx)
		if ent.IsNotFound(err) {
			return dto.EffectiveResp{}, ErrNotFound
		}
		if err != nil {
			return dto.EffectiveResp{}, err
		}
		disabled, _, err = preferences(row)
		if err != nil {
			return dto.EffectiveResp{}, err
		}
		projectID = ""
		if row.ProjectID != nil {
			projectID = *row.ProjectID
		}
		if req.ProjectID != "" && req.ProjectID != projectID {
			return dto.EffectiveResp{}, ErrScope
		}
	}
	snapshot, err := s.Discover(ctx, projectID)
	if err != nil {
		return dto.EffectiveResp{}, err
	}
	resp := dto.EffectiveResp{Items: make([]dto.Candidate, 0, len(snapshot.Effective)), Diagnostics: diagnostics(snapshot, projectID, true)}
	for _, e := range Filter(snapshot.Effective, disabled) {
		resp.Items = append(resp.Items, candidate(e))
	}
	return resp, nil
}

func (s Service) Detail(ctx context.Context, projectID, id string) (dto.DetailResp, error) {
	e, snapshot, err := s.find(ctx, projectID, id)
	if err != nil {
		return dto.DetailResp{}, err
	}
	doc, err := e.ReadDocument(ctx)
	if err != nil && doc.Revision == "" && (e.CanDelete() || !e.Invalid) {
		return dto.DetailResp{}, err
	}
	item := indexEffective(snapshot).item(e)
	if err != nil && item.Diagnostic == nil {
		item.Status = "invalid"
		item.Diagnostic = &dto.Diagnostic{Source: string(e.Root.Source), Root: e.Root.Name, Code: "invalid_document", Message: "无法读取完整 SKILL.md"}
	}
	return dto.DetailResp{Item: item, Revision: doc.Revision, Document: doc.Text}, nil
}

func (s Service) find(ctx context.Context, projectID, id string) (skills.Entry, Snapshot, error) {
	if !skills.ValidID(id) {
		return skills.Entry{}, Snapshot{}, ErrScope
	}
	snapshot, err := s.Discover(ctx, projectID)
	if err != nil {
		return skills.Entry{}, Snapshot{}, err
	}
	for _, e := range snapshot.Entries {
		if e.ID == id && e.ProjectID == projectID {
			return e, snapshot, nil
		}
	}
	return skills.Entry{}, Snapshot{}, ErrNotFound
}

func isChanged(err error) bool {
	return errors.Is(err, skills.ErrChanged) || errors.Is(err, fs.ErrNotExist)
}

func candidate(e skills.Entry) dto.Candidate {
	return dto.Candidate{ID: e.ID, Name: e.Name, Description: e.Description, Source: string(e.Root.Source), RelativeDir: e.RelativeDir}
}

type effectiveIndex struct {
	snapshot  Snapshot
	winners   map[string]skills.Entry
	fallbacks map[string]skills.Entry
}

func indexEffective(snapshot Snapshot) effectiveIndex {
	index := effectiveIndex{snapshot: snapshot, winners: make(map[string]skills.Entry), fallbacks: make(map[string]skills.Entry)}
	for _, e := range snapshot.Effective {
		index.winners[e.Name] = e
	}
	for _, e := range snapshot.Entries {
		if !e.Invalid && snapshot.Enabled[e.ID] && index.winners[e.Name].ID != e.ID && index.fallbacks[e.Name].ID == "" {
			index.fallbacks[e.Name] = e
		}
	}
	return index
}

func (i effectiveIndex) item(e skills.Entry) dto.Item {
	item := dto.Item{Candidate: candidate(e), ProjectID: e.ProjectID, Enabled: i.snapshot.Enabled[e.ID], CanDelete: e.CanDelete()}
	switch {
	case e.Invalid:
		item.Status = "invalid"
	case !item.Enabled:
		item.Status = "disabled"
	case i.winners[e.Name].ID == e.ID:
		item.Status = "active"
		if other := i.fallbacks[e.Name]; other.ID != "" {
			fallback := candidate(other)
			item.Fallback = &fallback
		}
	default:
		item.Status = "shadowed"
		winner := candidate(i.winners[e.Name])
		item.ShadowedBy = &winner
	}
	if e.Diagnostic != "" {
		code := "name_mismatch"
		if e.Invalid {
			code = "invalid_document"
		}
		item.Diagnostic = &dto.Diagnostic{Source: string(e.Root.Source), Root: e.Root.Name, Code: code, Message: e.Diagnostic}
	}
	return item
}

func diagnostics(snapshot Snapshot, projectID string, all bool) []dto.Diagnostic {
	result := make([]dto.Diagnostic, 0)
	for _, item := range snapshot.Diagnostics {
		if all || (item.Source == skills.Project) == (projectID != "") {
			result = append(result, dto.Diagnostic{Source: string(item.Source), Root: item.Root, Code: item.Code, Message: item.Message})
		}
	}
	return result
}
