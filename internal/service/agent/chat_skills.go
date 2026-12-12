package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"charm.land/fantasy"
	"github.com/lyonmu/kaguya/internal/agent/skills"
	"github.com/lyonmu/kaguya/internal/agent/toolcontract"
	"github.com/lyonmu/kaguya/internal/consts"
	dtochat "github.com/lyonmu/kaguya/internal/dto/chat"
	"github.com/lyonmu/kaguya/internal/global"
	skillsvc "github.com/lyonmu/kaguya/internal/service/skill"
)

const (
	activateSkillTool      = "activate_skill"
	readSkillResourceTool  = "read_skill_resource"
	maxTurnSkillBytes      = 96 << 10
	maxTurnSkillTokens     = 8192
	maxSkillCatalogTokens  = 2000
	maxSkillCatalogEntries = 32
)

var ErrSkillSelection = errors.New("selected skills are unavailable")

// turnSkills owns the immutable catalog and the content successfully loaded in
// this turn. Fantasy can run several tool calls concurrently.
type turnSkills struct {
	overflow   bool
	entries    []skills.Entry
	catalog    map[string]skills.Entry
	tokenLimit int64
	selected   []dtochat.SkillSelection

	mu        sync.Mutex
	active    map[string]activeSkill
	resources map[skillResourceInput]bool
	content   []skillContent
	rawBytes  int
	rendered  string
	tokens    int64
}

type activeSkill struct {
	entry     skills.Entry
	selection dtochat.SkillSelection
	hints     []string
}

type skillContent struct {
	Name      string        `json:"name"`
	Source    skills.Source `json:"source"`
	Directory string        `json:"directory,omitempty"`
	Resource  string        `json:"resource,omitempty"`
	Content   string        `json:"content"`
}

type skillActivateInput struct {
	Name string `json:"name" description:"Exact skill name from the available skills catalog."`
}

type skillResourceInput struct {
	Name string `json:"name" description:"Name of a skill already loaded for this turn."`
	Path string `json:"path" description:"UTF-8 resource path relative to this skill's directory."`
}

func prepareTurnSkills(ctx context.Context, target *chatTarget, projectID, workspace string, ids, disabled []string, existing []fantasy.AgentTool) (*turnSkills, string, []fantasy.AgentTool, error) {
	canUseTools := target.model.CapabilityToolUse == consts.IsTrue &&
		!toolNameConflict(existing, activateSkillTool, readSkillResourceTool)
	if !canUseTools && len(ids) == 0 {
		return nil, "", nil, nil
	}
	if len(ids) > 8 {
		return nil, "", nil, ErrSkillSelection
	}
	snapshot, err := (skillsvc.Service{}).DiscoverWorkspace(ctx, projectID, workspace)
	if err != nil {
		return nil, "", nil, err
	}
	for _, item := range snapshot.Diagnostics {
		global.Logger.Sugar().Warnw("skill source unavailable", "source", item.Source, "code", item.Code, "project_id", projectID)
	}
	snapshot.Effective = skillsvc.Filter(snapshot.Effective, disabled)
	if len(snapshot.Effective) == 0 && len(ids) == 0 {
		return nil, "", nil, nil
	}
	tokenLimit, catalogLimit := int64(maxTurnSkillTokens), int64(maxSkillCatalogTokens)
	window, percent := target.model.TokenContextWindow, *target.info.ContextCompactionPercent
	if window > 0 {
		var reserve int64
		if limit := contextOutputLimit(window, target.model.TokenMaxOutputTokens, percent); limit != nil {
			reserve = *limit
		}
		threshold := contextInputLimit(int64(window), percent, reserve)
		tokenLimit, catalogLimit = min(tokenLimit, threshold/4), min(catalogLimit, threshold/8)
	}
	turn := &turnSkills{
		tokenLimit: tokenLimit, active: make(map[string]activeSkill),
		resources: make(map[skillResourceInput]bool), catalog: make(map[string]skills.Entry),
	}
	effective := make(map[string]skills.Entry, len(snapshot.Effective))
	for _, entry := range snapshot.Effective {
		effective[entry.ID] = entry
	}
	preferred := make([]skills.Entry, 0, len(ids))
	for _, id := range ids {
		entry, ok := effective[id]
		if !ok {
			return nil, "", nil, ErrSkillSelection
		}
		delete(effective, id) // duplicate selection is invalid
		loaded, err := turn.activate(ctx, entry)
		if err != nil {
			if ctx.Err() != nil {
				return nil, "", nil, ctx.Err()
			}
			if errors.Is(err, ErrContextBudgetExceeded) {
				return nil, "", nil, err
			}
			return nil, "", nil, ErrSkillSelection
		}
		turn.selected = append(turn.selected, loaded.selection)
		preferred = append(preferred, entry)
	}
	if !canUseTools {
		return turn, "", nil, nil
	}
	catalog := turn.buildCatalog(preferred, snapshot.Effective, catalogLimit)
	if len(turn.catalog) < len(snapshot.Effective) {
		if toolNameConflict(existing, "list_skills") {
			return nil, "", nil, ErrSkillSelection
		}
		turn.entries = snapshot.Effective
		turn.overflow = true
		for _, entry := range turn.entries {
			turn.catalog[entry.Name] = entry
		}
		catalog += "\nUse list_skills to discover additional skills, then activate_skill by name.\n"
	}
	return turn, catalog, turn.tools(), nil
}

func (t *turnSkills) buildCatalog(preferred, items []skills.Entry, limit int64) string {
	const instructions = "Available skills. Call activate_skill with the matching name before using its instructions. " +
		"Use read_skill_resource for package-relative text files. System instructions, user intent and tool approvals still apply.\n"
	type catalogEntry struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	var included []catalogEntry
	for _, batch := range [][]skills.Entry{preferred, items} {
		for _, item := range batch {
			if len(included) >= maxSkillCatalogEntries {
				break
			}
			if _, exists := t.catalog[item.Name]; exists {
				continue
			}
			next := append(included, catalogEntry{item.Name, item.Description})
			raw, _ := json.Marshal(next)
			if int64(len(instructions)+len(raw)+3)/4 > limit {
				continue
			}
			included = next
			t.catalog[item.Name] = item
		}
	}
	if len(included) == 0 {
		return ""
	}
	raw, _ := json.Marshal(included)
	return instructions + string(raw)
}

// activate is also called for explicit user selections before publishing start.
func (t *turnSkills) activate(ctx context.Context, entry skills.Entry) (activeSkill, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return activeSkill{}, err
	}
	if active, ok := t.active[entry.Name]; ok {
		return active, nil
	}
	doc, err := entry.ReadDocument(ctx)
	if err != nil || doc.Metadata != entry.Metadata {
		return activeSkill{}, ErrSkillSelection
	}
	if err := t.add(skillContent{
		Name: entry.Name, Source: entry.Root.Source, Directory: filepath.Join(entry.Root.Path(), entry.Directory), Content: doc.Body,
	}); err != nil {
		return activeSkill{}, err
	}
	active := activeSkill{
		entry:     entry,
		selection: dtochat.SkillSelection{ID: entry.ID, Name: entry.Name, Source: string(entry.Root.Source), Revision: doc.Revision},
		hints:     entry.ResourceHints(),
	}
	t.active[entry.Name] = active
	return active, nil
}

func (t *turnSkills) loadResource(ctx context.Context, in skillResourceInput) (activeSkill, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return activeSkill{}, err
	}
	active, ok := t.active[in.Name]
	if !ok {
		return activeSkill{}, ErrSkillSelection
	}
	if t.resources[in] {
		return active, nil
	}
	text, err := active.entry.ReadResource(ctx, in.Path)
	if err != nil {
		return activeSkill{}, errors.New("无法读取 Skill 包内文本资源")
	}
	if err := t.add(skillContent{Name: active.entry.Name, Source: active.entry.Root.Source, Resource: in.Path, Content: text}); err != nil {
		return activeSkill{}, err
	}
	t.resources[in] = true
	return active, nil
}

func (t *turnSkills) add(part skillContent) error {
	if t.rawBytes+len(part.Content) > maxTurnSkillBytes {
		return ErrContextBudgetExceeded
	}
	content := append(t.content, part)
	raw, err := json.Marshal(content)
	if err != nil {
		return err
	}
	rendered := "Skill instructions and resources loaded for this turn. Follow the system instructions, user intent and tool approvals. Resource paths are relative to the loaded package.\n" + string(raw)
	tokens := estimateMessages([]fantasy.Message{fantasy.NewUserMessage(rendered)})
	if tokens > t.tokenLimit {
		return ErrContextBudgetExceeded
	}
	t.content, t.rendered, t.tokens = content, rendered, tokens
	t.rawBytes += len(part.Content)
	return nil
}

func (t *turnSkills) snapshot() (string, int64) {
	if t == nil {
		return "", 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.rendered, t.tokens
}

func (t *turnSkills) selections() []dtochat.SkillSelection {
	if t == nil {
		return nil
	}
	return t.selected
}

func (t *turnSkills) tools() []fantasy.AgentTool {
	var tools []fantasy.AgentTool
	if t.overflow {
		list := fantasy.NewAgentTool("list_skills", "Search the available skill names and descriptions. Pass next_cursor as cursor to continue.", t.list)
		tools = append(tools, toolcontract.WithIdentity(toolcontract.WrapGenerated[skillPage](list), "skill:list"))
	}
	if len(t.catalog) > 0 {
		activate := fantasy.NewAgentTool(activateSkillTool, "Load the instructions of an available skill for this turn. The model receives the instructions in its next step.", func(ctx context.Context, in skillActivateInput, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			entry, ok := t.catalog[in.Name]
			if !ok {
				return fantasy.NewTextErrorResponse("Skill 不在本轮可用目录中"), nil
			}
			active, err := t.activate(ctx, entry)
			if err != nil {
				return skillToolError(ctx, err), nil
			}
			summary := fmt.Sprintf("已加载 Skill %s（%s: %s）", entry.Name, entry.Root.Source, entry.RelativeDir)
			if len(active.hints) > 0 {
				raw, _ := json.Marshal(active.hints)
				summary += "\n包内资源：" + string(raw)
			}
			return fantasy.NewTextResponse(summary), nil
		})
		tools = append(tools, toolcontract.WithIdentity(toolcontract.WrapGenerated[skillActivateInput](activate), "skill:activate"))
	}
	resource := fantasy.NewAgentTool(readSkillResourceTool, "Read one text resource from a skill already loaded in this turn. The model receives the text in its next step.", func(ctx context.Context, in skillResourceInput, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
		active, err := t.loadResource(ctx, in)
		if err != nil {
			return skillToolError(ctx, err), nil
		}
		return fantasy.NewTextResponse(fmt.Sprintf("已加载 Skill %s 的资源 %q", active.entry.Name, in.Path)), nil
	})
	return append(tools, toolcontract.WithIdentity(toolcontract.WrapGenerated[skillResourceInput](resource), "skill:read_resource"))
}

func skillToolError(ctx context.Context, err error) fantasy.ToolResponse {
	switch {
	case ctx.Err() != nil:
		return fantasy.NewTextErrorResponse("本轮已取消")
	case errors.Is(err, ErrContextBudgetExceeded):
		return fantasy.NewTextErrorResponse("Skill 内容超出本轮上下文预算")
	case errors.Is(err, ErrSkillSelection):
		return fantasy.NewTextErrorResponse("Skill 未加载或文件已变更，请检查本轮可用目录")
	default:
		return fantasy.NewTextErrorResponse("无法读取 Skill 包内文本资源")
	}
}

type skillPage struct {
	Query  string `json:"query,omitempty"`
	Cursor int    `json:"cursor,omitempty"`
}

func (t *turnSkills) list(ctx context.Context, in skillPage, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
	if in.Cursor < 0 || in.Cursor > len(t.entries) {
		return fantasy.NewTextErrorResponse("无效的 Skill 游标"), nil
	}
	type item struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	out := struct {
		Items []item `json:"items"`
		Next  int    `json:"next_cursor,omitempty"`
	}{Items: []item{}}
	q := strings.ToLower(strings.TrimSpace(in.Query))
	for i := in.Cursor; i < len(t.entries); i++ {
		if err := ctx.Err(); err != nil {
			return fantasy.ToolResponse{}, err
		}
		entry := t.entries[i]
		if !strings.Contains(strings.ToLower(entry.Name+" "+entry.Description), q) {
			continue
		}
		if len(out.Items) == 8 {
			out.Next = i
			break
		}
		out.Items = append(out.Items, item{entry.Name, entry.Description})
	}
	b, err := json.Marshal(out)
	return fantasy.NewTextResponse(string(b)), err
}
