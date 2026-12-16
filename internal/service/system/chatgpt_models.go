package system

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/db"
	"github.com/lyonmu/kaguya/internal/ent"
	account "github.com/lyonmu/kaguya/internal/ent/kaguyachatgptaccount"
	model "github.com/lyonmu/kaguya/internal/ent/kaguyamodelsinfo"
	provider "github.com/lyonmu/kaguya/internal/ent/kaguyaproviderinfo"
	"github.com/lyonmu/kaguya/internal/global"
)

// 首次加载模型选择器时也取目录，已登录的旧安装无需重新授权或打开设置。
// 网络失败继续使用上一次成功同步的记录，不阻塞其他提供商的使用。
func (s *SystemSvc) chatGPTLabelCatalogs(ctx context.Context, providerID string) (map[string][]chatgpt.Model, error) {
	if s.chatgpt == nil || chatgpt.IsRemote(ctx) {
		return nil, nil
	}
	q := db.EntClient.KaguyaChatGPTAccount.Query().Where(account.StatusEQ(chatgpt.Ready))
	if providerID != "" {
		q.Where(account.IDEQ(providerID))
	}
	ids, err := q.IDs(ctx)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	lookup, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	catalogs := make(map[string][]chatgpt.Model, len(ids))
	for _, id := range ids {
		models, err := s.chatgpt.Session(id).Models(lookup, false)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			global.Logger.Sugar().Warnf("ChatGPT model catalog unavailable: provider_id=%s", id)
			if err == chatgpt.ErrLogin || err == chatgpt.ErrPlan || err == chatgpt.ErrAccess {
				continue
			}
		}
		catalogs[id] = models
	}
	return catalogs, nil
}

// 仅重排本账户在查询结果中占用的位置，保留其他提供商顺序及搜索过滤结果。
func orderChatGPTLabels(rows []*ent.KaguyaModelsInfo, id string, catalog []chatgpt.Model) {
	if len(catalog) < 2 {
		return
	}
	bySlug := make(map[string]*ent.KaguyaModelsInfo)
	var positions []int
	for i, row := range rows {
		if row.ProviderID == id {
			bySlug[row.ModelID] = row
			positions = append(positions, i)
		}
	}
	var ordered []*ent.KaguyaModelsInfo
	for _, m := range catalog {
		if row := bySlug[m.Slug]; row != nil {
			ordered = append(ordered, row)
		}
	}
	// 并发刷新时目录可能已变动，不能用旧目录覆盖新记录。
	if len(ordered) == len(positions) {
		for i, pos := range positions {
			rows[pos] = ordered[i]
		}
	}
}

// SyncModels 在目录完整读取后一次提交。下架只隐藏，恢复时复用同一个本地 ID，
// 不清空默认模型、后台任务或历史会话的引用。
func (store chatGPTStore) SyncModels(ctx context.Context, id string, models []chatgpt.Model) error {
	tx, err := store.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	client := tx.Client()
	exists, err := providerQuery(client).Where(provider.IDEQ(id), provider.ProviderTypeEQ(consts.ProviderTypeChatGPT)).Exist(ctx)
	if err != nil {
		return err
	}
	if !exists {
		return ErrProviderNotFound
	}
	rows, err := client.KaguyaModelsInfo.Query().Where(model.ProviderIDEQ(id)).Order(model.ByCreatedAt()).All(ctx)
	if err != nil {
		return err
	}
	bySlug := make(map[string]*ent.KaguyaModelsInfo, len(rows))
	for _, r := range rows {
		if prior := bySlug[r.ModelID]; prior == nil || prior.DeletedAt != nil {
			bySlug[r.ModelID] = r
		}
	}
	for _, m := range models {
		r := bySlug[m.Slug]
		delete(bySlug, m.Slug)
		name := strings.TrimSpace(m.DisplayName)
		if name == "" {
			name = m.Slug
		}
		window := max(m.ContextWindow, 0)
		vision := consts.IsFalse
		if slices.Contains(m.InputModalities, "image") {
			vision = consts.IsTrue
		}
		enabled, effort := catalogReasoning(m, r)
		if r == nil {
			err = client.KaguyaModelsInfo.Create().
				SetProviderID(id).SetModelID(m.Slug).SetModelName(name).
				SetAPIProtocol(consts.ProtocolOpenAIResponses).SetRequestPath("/responses").
				SetReasoningEnabled(enabled).SetReasoningEffort(effort).
				SetTokenContextWindow(window).SetTokenMaxOutputTokens(0).
				SetCapabilityVision(vision).SetCapabilityToolUse(consts.IsTrue).
				SetCapabilityStructuredOutput(consts.IsFalse).Exec(ctx)
		} else {
			if r.DeletedAt == nil && r.ModelName == name && r.TokenContextWindow == window && r.CapabilityVision == vision && r.ReasoningEnabled == enabled && r.ReasoningEffort == effort {
				continue
			}
			err = client.KaguyaModelsInfo.UpdateOneID(r.ID).ClearDeletedAt().
				SetModelName(name).SetTokenContextWindow(window).SetCapabilityVision(vision).
				SetReasoningEnabled(enabled).SetReasoningEffort(effort).Exec(ctx)
		}
		if err != nil {
			return err
		}
	}
	var hidden []string
	for _, r := range bySlug {
		if r.DeletedAt == nil {
			hidden = append(hidden, r.ID)
		}
	}
	if len(hidden) > 0 {
		if err = client.KaguyaModelsInfo.Update().Where(model.IDIn(hidden...)).SetDeletedAt(time.Now()).Exec(ctx); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	global.Logger.Sugar().Infof("ChatGPT model catalog synchronized: provider_id=%s models=%d", id, len(models))
	return nil
}

func catalogReasoning(m chatgpt.Model, previous *ent.KaguyaModelsInfo) (consts.Status, consts.ReasoningEffort) {
	var chosen consts.ReasoningEffort
	for _, level := range m.Reasoning {
		effort := consts.ReasoningEffort(level.Effort)
		switch effort {
		case consts.ReasoningEffortMinimal, consts.ReasoningEffortLow, consts.ReasoningEffortMedium, consts.ReasoningEffortHigh, consts.ReasoningEffortXHigh, consts.ReasoningEffortMax:
			if previous != nil && previous.ReasoningEnabled == consts.IsTrue && previous.ReasoningEffort == effort {
				return consts.IsTrue, effort
			}
			if chosen == "" || effort == consts.ReasoningEffortMedium {
				chosen = effort
			}
		}
	}
	if chosen == "" {
		return consts.IsFalse, consts.ReasoningEffortMedium
	}
	return consts.IsTrue, chosen
}
