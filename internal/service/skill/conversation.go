package skill

import (
	"context"
	"slices"

	"github.com/lyonmu/kaguya/internal/agent/skills"
	"github.com/lyonmu/kaguya/internal/db"
	dto "github.com/lyonmu/kaguya/internal/dto/skill"
	"github.com/lyonmu/kaguya/internal/ent"
	conv "github.com/lyonmu/kaguya/internal/ent/kaguyaconversation"
)

// Runtime owns channel preferences only for the duration of the current load.
type ChannelPreferences interface {
	ReadSkills(binding, id string) ([]string, int64, error)
	WriteSkills(binding, id string, names []string, revision int64) error
}

var Runtime ChannelPreferences

func preferences(row *ent.KaguyaConversation) ([]string, int64, error) {
	if row.Source == "channel" {
		if Runtime == nil {
			return nil, 0, ErrScope
		}
		return Runtime.ReadSkills(row.ChannelBindingID, row.ID)
	}
	return slices.Clone(row.DisabledSkillNames), row.SkillRevision, nil
}

func savePreferences(ctx context.Context, row *ent.KaguyaConversation, names []string, revision int64) error {
	if row.Source == "channel" {
		if Runtime == nil {
			return ErrScope
		}
		return Runtime.WriteSkills(row.ChannelBindingID, row.ID, names, revision)
	}
	n, err := db.EntClient.KaguyaConversation.Update().Where(conv.ID(row.ID), conv.DeletedAtIsNil(), conv.SkillRevisionEQ(revision)).SetDisabledSkillNames(names).AddSkillRevision(1).Save(ctx)
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

// TurnDisabled resolves draft IDs once, before first-turn model preparation.
func TurnDisabled(ctx context.Context, row *ent.KaguyaConversation, projectID string, initial []string) ([]string, error) {
	if row != nil {
		if len(initial) > 0 {
			return nil, ErrScope
		}
		names, _, err := preferences(row)
		return names, err
	}
	if len(initial) == 0 {
		return nil, nil
	}
	snap, err := (Service{}).Discover(ctx, projectID)
	if err != nil {
		return nil, err
	}
	byID := map[string]string{}
	for _, entry := range snap.Effective {
		byID[entry.ID] = entry.Name
	}
	names := make([]string, 0, len(initial))
	for _, key := range initial {
		name, ok := byID[key]
		if !ok {
			return nil, ErrScope
		}
		delete(byID, key)
		names = append(names, name)
	}
	return names, nil
}

// Filter after source precedence so a hidden skill cannot resurface via a fallback.
func Filter(entries []skills.Entry, disabled []string) []skills.Entry {
	if len(disabled) == 0 {
		return entries
	}
	return slices.DeleteFunc(entries, func(e skills.Entry) bool { return slices.Contains(disabled, e.Name) })
}

func conversation(ctx context.Context, id string) (*ent.KaguyaConversation, error) {
	row, err := db.EntClient.KaguyaConversation.Query().Where(conv.ID(id), conv.DeletedAtIsNil()).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrNotFound
	}
	return row, err
}

func (s Service) Conversation(ctx context.Context, id, skillID string, change *dto.ConversationChange) (out dto.ConversationSkills, err error) {
	row, err := conversation(ctx, id)
	if err != nil {
		return out, err
	}
	projectID := ""
	if row.ProjectID != nil {
		projectID = *row.ProjectID
	}
	snap, err := s.Discover(ctx, projectID)
	if err != nil {
		return out, err
	}
	names, revision, err := preferences(row)
	if err != nil {
		return out, err
	}
	if change != nil {
		if *change.Revision != revision {
			return out, ErrConflict
		}
		i := slices.IndexFunc(snap.Effective, func(e skills.Entry) bool { return e.ID == skillID })
		if i < 0 {
			return out, ErrScope
		}
		name := snap.Effective[i].Name
		names = slices.DeleteFunc(names, func(v string) bool { return v == name })
		if *change.Disabled {
			names = append(names, name)
		}
		if err = savePreferences(ctx, row, names, revision); err != nil {
			return out, err
		}
		revision++
	}
	out = dto.ConversationSkills{Revision: revision, Items: []dto.ConversationItem{}, Diagnostics: diagnostics(snap, projectID, true)}
	for _, e := range snap.Effective {
		disabled := slices.Contains(names, e.Name)
		out.Items = append(out.Items, dto.ConversationItem{Candidate: candidate(e), Enabled: true, DisabledInConversation: disabled, Effective: !disabled})
	}
	for _, e := range snap.Entries {
		if !e.Invalid && !snap.Enabled[e.ID] {
			out.Items = append(out.Items, dto.ConversationItem{Candidate: candidate(e), DisabledInConversation: slices.Contains(names, e.Name)})
		}
	}
	return out, nil
}
