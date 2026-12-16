package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/fantasy"
	"entgo.io/ent/dialect/sql"
	"github.com/lyonmu/kaguya/internal/agent/permission"
	token "github.com/lyonmu/kaguya/internal/agent/token"
	"github.com/lyonmu/kaguya/internal/db"
	dtochat "github.com/lyonmu/kaguya/internal/dto/chat"
	dtomemory "github.com/lyonmu/kaguya/internal/dto/memory"
	"github.com/lyonmu/kaguya/internal/ent"
	"github.com/lyonmu/kaguya/internal/ent/kaguyaapproval"
	"github.com/lyonmu/kaguya/internal/ent/kaguyachatblock"
	"github.com/lyonmu/kaguya/internal/ent/kaguyachatturn"
	"github.com/lyonmu/kaguya/internal/ent/kaguyaconversation"
	"github.com/lyonmu/kaguya/internal/ent/kaguyamodelsinfo"
	"github.com/lyonmu/kaguya/internal/ent/kaguyaproviderinfo"
	"github.com/lyonmu/kaguya/internal/ent/kaguyatitlejob"
	"github.com/lyonmu/kaguya/internal/features"
	"github.com/lyonmu/kaguya/internal/global"
	"github.com/lyonmu/kaguya/internal/service/channelstore"
	memorysvc "github.com/lyonmu/kaguya/internal/service/memory"
	projectsvc "github.com/lyonmu/kaguya/internal/service/project"
)

var (
	ErrConversationNotFound = errors.New("conversation not found")
	ErrConversationBusy     = errors.New("conversation is running or has changed")
	ErrConversationUpdate   = errors.New("invalid conversation update")
)

// loadConversation 读取可续聊的模型上下文与已完成轮数；会话不存在时返回空历史与 0。
func loadConversation(ctx context.Context, id string) ([]fantasy.Message, int64, error) {
	row, messages, err := loadConversationRow(ctx, id)
	if err != nil || row == nil {
		return messages, 0, err
	}
	return messages, row.TurnCount, nil
}

// loadConversationRow 读取会话行及其可续聊的模型上下文。
// 会话行不存在时返回 nil，调用方据此开启新会话；软删除会话不可恢复。
func loadConversationRow(ctx context.Context, id string) (*ent.KaguyaConversation, []fantasy.Message, error) {
	row, err := db.EntClient.KaguyaConversation.Get(ctx, id)
	if ent.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if row.DeletedAt != nil {
		return nil, nil, ErrConversationNotFound
	}
	// 压缩快照就是完整的续聊上下文，最后一次快照之前的原始消息不再参与拼接；
	// compaction_count>0 与快照由同一 compactor 产生（见 compaction.snapshot），
	// 用它定位最新快照，避免读取快照前的轮次和大字段 messages。
	anchor := int64(0)
	latest, err := db.EntClient.KaguyaChatTurn.Query().
		Where(kaguyachatturn.ConversationIDEQ(id), kaguyachatturn.StatusEQ(kaguyachatturn.StatusCompleted), kaguyachatturn.CompactionCountGT(0)).
		Order(ent.Desc(kaguyachatturn.FieldTurnIndex)).Select(kaguyachatturn.FieldTurnIndex).First(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, nil, err
	}
	if err == nil {
		anchor = latest.TurnIndex
	}
	turns, err := db.EntClient.KaguyaChatTurn.Query().
		Where(kaguyachatturn.ConversationIDEQ(id), kaguyachatturn.TurnIndexGTE(anchor)).
		Select(kaguyachatturn.FieldTurnIndex, kaguyachatturn.FieldStatus, kaguyachatturn.FieldUserContent,
			kaguyachatturn.FieldMessages, kaguyachatturn.FieldContextMessages).
		Order(kaguyachatturn.ByTurnIndex()).All(ctx)
	if err != nil {
		return nil, nil, err
	}
	messages := make([]fantasy.Message, 0)
	for _, turn := range turns {
		if turn.Status == kaguyachatturn.StatusCompleted {
			if turn.ContextMessages != nil {
				// 完整快照整体替换之前的历史。
				messages = append([]fantasy.Message{}, turn.ContextMessages...)
			} else {
				messages = append(messages, turn.Messages...)
			}
			continue
		}
		// 未完成轮次不进入完整历史，但用户提问一律保留（对齐 pi：user 消息始终在上下文中，
		// 只有 stopReason 为 error/aborted 的不完整助手消息会在发送前被过滤）：
		// 下一轮能看到上一轮的要求，避免“继续”失去指代；
		// 半截助手内容与未闭合的工具调用绝不拼接。
		// 若要改成只恢复异常中断的提问，在此处排除 canceled 状态即可。
		if turn.Status != kaguyachatturn.StatusRunning {
			messages = append(messages, fantasy.NewUserMessage(turn.UserContent))
		}
	}
	return row, messages, nil
}

// createConversation 在首轮正文开始生成前写入会话行，让新会话无需等待轮次完成
// 就出现在列表中；失败或取消的轮次会留下空会话，由用户自行删除，重试沿用同一 ID。
// createConversation 在同一事务内创建会话与首个标题任务：会话已提交但进程在入队前
// 崩溃时不会留下“永远没有标题任务”的会话。指令格式显式初始化为 split。
func createConversation(ctx context.Context, target *chatTarget, id, projectID, question string, startedAt time.Time, permissionMode string, disabled ...string) error {
	order, err := global.Id.GenID()
	if err != nil {
		return err
	}
	tx, err := db.EntClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	create := client.KaguyaConversation.Create().SetID(id).SetTitle(defaultConversationTitle).
		SetInstructionsFormat(kaguyaconversation.InstructionsFormatSplit).
		SetPermissionMode(kaguyaconversation.PermissionMode(permissionMode)).
		SetModelID(target.model.ModelID).SetModelName(target.model.ModelName).SetLastMessageAt(startedAt)
	if len(disabled) > 0 {
		create.SetDisabledSkillNames(disabled)
	}
	if projectID != "" {
		if err := projectsvc.Lock(ctx, client, projectID); err != nil {
			return err
		}
		create.SetProjectID(projectID)
	}
	if _, err := create.Save(ctx); err != nil {
		return err
	}
	titleJob, err := client.KaguyaTitleJob.Create().
		SetConversationID(id).SetQuestion(limitTitleRunes(question, 4000)).
		SetStatus(kaguyatitlejob.StatusPending).SetEnqueueOrder(order).Save(ctx)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	publishTitleJob(titleJob)
	return nil
}

// turnStart 是创建进行中占位行的输入。
type turnStart struct {
	ReferenceSummary                                          *dtochat.TurnReferenceSummary
	SkillSelections                                           []dtochat.SkillSelection
	ConversationID                                            string
	UserContent                                               string
	ProviderID, ProviderName, ModelID, ModelName, APIProtocol string
	StartedAt                                                 time.Time
	GlobalInstructionHash                                     string
	GlobalInstructionVersion                                  *int64
	PermissionMode                                            string
}

// beginTurn 在正文开始生成前写入 running 占位行；中断的轮次同样占用 turn_index，
// 因此续聊历史只读取 completed 状态。
func beginTurn(ctx context.Context, start turnStart) (*ent.KaguyaChatTurn, error) {
	return beginTurnWithClient(ctx, db.EntClient, start)
}
func beginTurnWithClient(ctx context.Context, client *ent.Client, start turnStart) (*ent.KaguyaChatTurn, error) {
	next := int64(1)
	last, err := client.KaguyaChatTurn.Query().
		Where(kaguyachatturn.ConversationIDEQ(start.ConversationID)).
		Order(ent.Desc(kaguyachatturn.FieldTurnIndex)).Select(kaguyachatturn.FieldTurnIndex).First(ctx)
	if err == nil {
		next = last.TurnIndex + 1
	} else if !ent.IsNotFound(err) {
		return nil, err
	}
	create := client.KaguyaChatTurn.Create().
		SetConversationID(start.ConversationID).SetTurnIndex(next).SetStatus(kaguyachatturn.StatusRunning).
		SetUserContent(start.UserContent).
		SetProviderID(start.ProviderID).SetProviderName(start.ProviderName).
		SetModelID(start.ModelID).SetModelName(start.ModelName).SetAPIProtocol(start.APIProtocol).
		SetStartedAt(start.StartedAt).SetFinishedAt(start.StartedAt).
		SetDurationMs(0).SetToolCalls(0).SetFinishReason("").
		SetInputTokens(0).SetOutputTokens(0).SetTotalTokens(0).SetCachedTokens(0).SetReasoningTokens(0).
		SetGlobalInstructionHash(start.GlobalInstructionHash).SetNillableGlobalInstructionVersion(start.GlobalInstructionVersion).
		SetPermissionMode(kaguyachatturn.PermissionMode(defaultPermissionMode(start.PermissionMode))).
		SetMessages([]fantasy.Message{})
	if start.ReferenceSummary != nil {
		create.SetReferenceSummary(*start.ReferenceSummary)
	}
	if len(start.SkillSelections) > 0 {
		create.SetSkillSelections(start.SkillSelections)
	}
	return create.Save(ctx)
}

// markTurnEnd 在生成失败或取消后把占位行标为终态并保留已产生的内容。
// 生成 context 此时可能已被取消，因此使用独立的后台 context。
func markTurnEnd(turnID string, status kaguyachatturn.Status, finishedAt time.Time) error {
	return markTurnEndWithPreparation(turnID, "", status, finishedAt, nil, nil, "")
}

// markTurnEndWithPreparation 使用一次条件更新保存准备审计与终态。
// 不能覆盖已经完成的事务；清理不依赖已取消的生成 ctx。
func markTurnEndWithPreparation(turnID, conversationID string, status kaguyachatturn.Status, finishedAt time.Time, audit *dtochat.TurnPreparationUsage, summary *dtochat.TurnReferenceSummary, reason string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	row, err := db.EntClient.KaguyaChatTurn.Get(ctx, turnID)
	if err != nil {
		return err
	}
	if conversationID != "" && conversationID != row.ConversationID {
		return ErrConversationBusy
	}
	if row.Status != kaguyachatturn.StatusRunning {
		if row.Status == status {
			return nil
		}
		return ErrConversationBusy
	}
	if status != kaguyachatturn.StatusFailed && status != kaguyachatturn.StatusCanceled && status != kaguyachatturn.StatusInterrupted {
		return ErrConversationUpdate
	}
	update := db.EntClient.KaguyaChatTurn.UpdateOneID(turnID).Where(kaguyachatturn.ConversationIDEQ(row.ConversationID), kaguyachatturn.StatusEQ(kaguyachatturn.StatusRunning)).
		SetStatus(status).SetFinishedAt(finishedAt.UTC()).SetDurationMs(max(finishedAt.Sub(row.StartedAt).Milliseconds(), 0))
	// 启动恢复无法推断上次进程的退出原因，保留已有记录。
	if reason != "" {
		update.SetFinishReason(reason)
	}
	if audit != nil {
		update.SetPreparationUsage(audit)
	}
	if summary != nil {
		update.SetReferenceSummary(*summary)
	}
	if _, err := update.Save(ctx); err != nil {
		if ent.IsNotFound(err) {
			return ErrConversationBusy
		}
		return err
	}
	return nil
}

// ReconcileRunningTurns 在进程启动时把遗留的 running 轮次标记为 interrupted。
// 单实例部署下没有其它进程能继续它们，不清理会让历史永久停留在“正在生成”。
func ReconcileRunningTurns(ctx context.Context) error {
	rows, err := db.EntClient.KaguyaChatTurn.Query().
		Where(kaguyachatturn.StatusEQ(kaguyachatturn.StatusRunning)).
		Select(kaguyachatturn.FieldID).All(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, row := range rows {
		if err := markTurnEnd(row.ID, kaguyachatturn.StatusInterrupted, now); err != nil {
			return err
		}
	}
	return nil
}

type completedTurn struct {
	ExchangeID, Reply                                         string
	PreparationUsage                                          *dtochat.TurnPreparationUsage
	ContextFingerprintVersion                                 int
	ContextFingerprint                                        string
	AgentInstructions                                         *string
	ProjectInstructions                                       *string // split 首次成功保存的项目快照（可空字符串）
	InstructionsFormat                                        string
	GlobalInstructionHash                                     string
	GlobalInstructionVersion                                  *int64
	PermissionMode                                            string
	ReferenceSummary                                          *dtochat.TurnReferenceSummary
	ContextMessages                                           []fantasy.Message
	CompactionCount                                           int
	ProjectID                                                 string
	ConversationID                                            string
	TurnID                                                    string // 进行中占位行的 ID；为空时按旧路径创建新行
	Version                                                   int64
	UserContent                                               string
	ProviderID, ProviderName, ModelID, ModelName, APIProtocol string
	StartedAt, FinishedAt                                     time.Time
	FinishReason                                              string
	ContextTokens                                             *int64
	ContextWindow                                             int
	MemorySelection                                           *dtomemory.TurnMemorySelection
	Usage                                                     token.NormalizedUsage
	Messages                                                  []fantasy.Message
	Blocks                                                    []dtochat.StoredBlock
}

func saveCompletedTurn(ctx context.Context, turn completedTurn) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := db.EntClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	client := tx.Client()
	if turn.Version == 0 {
		// 首轮开始时会话行已由 createConversation 写入；这里只保留兜底创建，
		// 兼容直接写入轮次的路径（如测试），已有行时跳过。
		exists, err := client.KaguyaConversation.Query().Where(kaguyaconversation.IDEQ(turn.ConversationID)).Exist(ctx)
		if err != nil {
			return err
		}
		if !exists {
			create := client.KaguyaConversation.Create().SetID(turn.ConversationID).SetTitle(defaultConversationTitle).
				SetModelID(turn.ModelID).SetModelName(turn.ModelName).SetLastMessageAt(turn.FinishedAt)
			if turn.ProjectID != "" {
				if err := projectsvc.Lock(ctx, client, turn.ProjectID); err != nil {
					return err
				}
				create.SetProjectID(turn.ProjectID)
			}
			if _, err := create.Save(ctx); err != nil {
				// 多实例并发创建同一会话时，后到者按会话繁忙处理。
				if ent.IsConstraintError(err) {
					return ErrConversationBusy
				}
				return err
			}
		}
	}
	var toolCalls int64
	for _, b := range turn.Blocks {
		if b.Type == dtochat.BlockTypeToolCall {
			toolCalls++
		}
	}
	duration := max(turn.FinishedAt.Sub(turn.StartedAt).Milliseconds(), 0)
	// 更新父行并锁定写入，确保读取旧上下文的并发生成不能静默追加。
	changed, err := client.KaguyaConversation.Update().
		Where(kaguyaconversation.IDEQ(turn.ConversationID), kaguyaconversation.DeletedAtIsNil(), kaguyaconversation.TurnCountEQ(turn.Version)).
		AddTurnCount(1).SetLastMessageAt(turn.FinishedAt).SetModelID(turn.ModelID).SetModelName(turn.ModelName).
		AddDurationMs(duration).AddToolCalls(toolCalls).AddInputTokens(turn.Usage.InputTokens).AddOutputTokens(turn.Usage.OutputTokens).
		AddTotalTokens(turn.Usage.TotalTokens).AddCachedTokens(turn.Usage.CacheHitTokens).AddReasoningTokens(turn.Usage.ReasoningTokens).Save(ctx)
	if err != nil {
		return err
	}
	if changed != 1 {
		return ErrConversationBusy
	}
	if turn.AgentInstructions != nil {
		// Preserve even an empty snapshot. Legacy conversations initialize once on
		// their next successful turn, within the same history transaction.
		if _, err := client.KaguyaConversation.Update().Where(kaguyaconversation.IDEQ(turn.ConversationID), kaguyaconversation.AgentInstructionsIsNil()).SetAgentInstructions(*turn.AgentInstructions).Save(ctx); err != nil {
			return err
		}
	}
	if turn.ProjectInstructions != nil {
		// split：首个成功轮次冻结项目指令并显式切换格式；全局指令不写入会话快照。
		if _, err := client.KaguyaConversation.Update().
			Where(kaguyaconversation.IDEQ(turn.ConversationID), kaguyaconversation.ProjectInstructionsIsNil()).
			SetProjectInstructions(*turn.ProjectInstructions).
			SetInstructionsFormat(kaguyaconversation.InstructionsFormatSplit).Save(ctx); err != nil {
			return err
		}
	}
	createTurn := client.KaguyaChatTurn.Create().SetConversationID(turn.ConversationID).SetTurnIndex(turn.Version + 1).
		SetUserContent(turn.UserContent).SetProviderID(turn.ProviderID).SetProviderName(turn.ProviderName).
		SetModelID(turn.ModelID).SetModelName(turn.ModelName).SetAPIProtocol(turn.APIProtocol).
		SetStatus(kaguyachatturn.StatusCompleted).
		SetStartedAt(turn.StartedAt.UTC()).SetFinishedAt(turn.FinishedAt.UTC()).SetDurationMs(duration).SetToolCalls(toolCalls).
		SetFinishReason(turn.FinishReason).SetInputTokens(turn.Usage.InputTokens).SetOutputTokens(turn.Usage.OutputTokens).
		SetTotalTokens(turn.Usage.TotalTokens).SetCachedTokens(turn.Usage.CacheHitTokens).SetReasoningTokens(turn.Usage.ReasoningTokens).SetCacheCreationTokens(turn.Usage.CacheCreationTokens).
		SetNillableContextTokens(turn.ContextTokens).SetContextWindow(turn.ContextWindow).
		SetCompactionCount(turn.CompactionCount).
		SetGlobalInstructionHash(turn.GlobalInstructionHash).SetNillableGlobalInstructionVersion(turn.GlobalInstructionVersion).
		SetPermissionMode(kaguyachatturn.PermissionMode(defaultPermissionMode(turn.PermissionMode))).
		SetReferenceSummary(turnReferenceSummary(turn.ReferenceSummary)).
		SetContextFingerprintVersion(turn.ContextFingerprintVersion).SetContextFingerprint(turn.ContextFingerprint)
	// 未压缩的轮次不写 context_messages，列保持 SQL NULL，快照存在时才有 JSON 数组。
	if turn.ContextMessages != nil {
		createTurn.SetContextMessages(turn.ContextMessages)
	}
	if turn.MemorySelection != nil {
		createTurn.SetMemoryRefs(*turn.MemorySelection)
	}
	if turn.PreparationUsage != nil {
		createTurn.SetPreparationUsage(turn.PreparationUsage)
	}
	turnID := turn.TurnID
	if turnID == "" {
		row, err := createTurn.SetMessages(turn.Messages).Save(ctx)
		if err != nil {
			return err
		}
		turnID = row.ID
	} else {
		// 进行中的占位行：补全结束信息并整体替换中间刷入的块。
		update := client.KaguyaChatTurn.UpdateOneID(turnID).Where(kaguyachatturn.ConversationIDEQ(turn.ConversationID)).
			SetUserContent(turn.UserContent).SetProviderID(turn.ProviderID).SetProviderName(turn.ProviderName).
			SetModelID(turn.ModelID).SetModelName(turn.ModelName).SetAPIProtocol(turn.APIProtocol).
			SetStatus(kaguyachatturn.StatusCompleted).
			SetStartedAt(turn.StartedAt.UTC()).SetFinishedAt(turn.FinishedAt.UTC()).SetDurationMs(duration).SetToolCalls(toolCalls).
			SetFinishReason(turn.FinishReason).SetInputTokens(turn.Usage.InputTokens).SetOutputTokens(turn.Usage.OutputTokens).
			SetTotalTokens(turn.Usage.TotalTokens).SetCachedTokens(turn.Usage.CacheHitTokens).SetReasoningTokens(turn.Usage.ReasoningTokens).SetCacheCreationTokens(turn.Usage.CacheCreationTokens).
			SetNillableContextTokens(turn.ContextTokens).SetContextWindow(turn.ContextWindow).
			SetCompactionCount(turn.CompactionCount).SetMessages(turn.Messages).
			SetGlobalInstructionHash(turn.GlobalInstructionHash).SetNillableGlobalInstructionVersion(turn.GlobalInstructionVersion).
			SetPermissionMode(kaguyachatturn.PermissionMode(defaultPermissionMode(turn.PermissionMode))).
			SetReferenceSummary(turnReferenceSummary(turn.ReferenceSummary)).
			SetContextFingerprintVersion(turn.ContextFingerprintVersion).SetContextFingerprint(turn.ContextFingerprint).
			ClearContextMessages().ClearMemoryRefs()
		update.ClearPreparationUsage()
		if turn.PreparationUsage != nil {
			update.SetPreparationUsage(turn.PreparationUsage)
		}
		if turn.ContextMessages != nil {
			update.SetContextMessages(turn.ContextMessages)
		}
		if turn.MemorySelection != nil {
			update.SetMemoryRefs(*turn.MemorySelection)
		}
		if _, err := update.Save(ctx); err != nil {
			return err
		}
		if _, err := client.KaguyaChatBlock.Delete().Where(kaguyachatblock.TurnIDEQ(turnID)).Exec(ctx); err != nil {
			return err
		}
	}
	// block 单独逐条 INSERT 会长时间占用 SQLite 唯一连接；按批合并写入，
	// 保持同一事务的原子性，同时避免单条语句变量数过大。
	const blockBatchSize = 200
	for start := 0; start < len(turn.Blocks); start += blockBatchSize {
		end := min(start+blockBatchSize, len(turn.Blocks))
		builders := make([]*ent.KaguyaChatBlockCreate, 0, end-start)
		for _, b := range turn.Blocks[start:end] {
			create := client.KaguyaChatBlock.Create().SetTurnID(turnID).SetSequence(b.Sequence).SetType(kaguyachatblock.Type(b.Type)).
				SetText(b.Text).SetToolCallID(b.ToolCallID).SetToolName(b.ToolName).SetInput(b.Input).
				SetProviderExecuted(b.ProviderExecuted).SetIsError(b.IsError).SetErrorMessage(b.ErrorMessage).
				SetStartedAt(b.StartedAt).SetFinishedAt(b.FinishedAt).SetStartOrder(b.StartOrder).SetEndOrder(b.EndOrder)
			if b.Output != nil {
				output, err := json.Marshal(b.Output)
				if err != nil {
					return err
				}
				create.SetOutput(output)
			}
			builders = append(builders, create)
		}
		if err := client.KaguyaChatBlock.CreateBulk(builders...).Exec(ctx); err != nil {
			return err
		}
	}
	// 与 completed 轮次同事务写入来源待处理记录（outbox）：模型/编译失败不影响
	// 聊天，但同事务的写失败会使完成事务失败，这是可靠捕获的代价。
	if features.Memory { // 暂停新来源捕获，既有数据不迁移或删除。
		policy, err := memorysvc.LoadPolicy(ctx, client)
		if err != nil {
			return err
		}
		if policy.AutoCapture {
			if err := memorysvc.CaptureCompletedTx(ctx, client, memorysvc.CaptureInput{
				ConversationID: turn.ConversationID,
				TurnID:         turnID,
				PolicyEpoch:    policy.Epoch,
			}); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if turn.ExchangeID != "" {
		if err := channelstore.Ready(ctx, client, turn.ExchangeID, turnID, turn.Reply); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func conversationResp(row *ent.KaguyaConversation) dtochat.ConversationResp {
	return dtochat.ConversationResp{Source: string(row.Source), ChannelKind: row.ChannelKind, IsProject: row.ProjectID != nil, ProjectID: row.ProjectID, ID: row.ID, Title: row.Title,
		Favorite: row.Favorite, MemoryMode: string(row.MemoryMode), TurnCount: row.TurnCount,
		PermissionMode: string(row.PermissionMode), TitleRevision: row.TitleRevision,
		InstructionsFormat: string(row.InstructionsFormat),
		InstructionsLegacy: row.InstructionsFormat == kaguyaconversation.InstructionsFormatLegacy &&
			row.ProjectID != nil && row.AgentInstructions != nil && *row.AgentInstructions != "",
		ModelID: row.ModelID, ModelName: row.ModelName, CreatedAt: row.CreatedAt, LastMessageAt: row.LastMessageAt,
		DurationMS: row.DurationMs, ToolCalls: row.ToolCalls,
		Usage: dtochat.Usage{InputTokens: int(row.InputTokens), OutputTokens: int(row.OutputTokens), TotalTokens: int(row.TotalTokens), CachedTokens: int(row.CachedTokens), ReasoningTokens: int(row.ReasoningTokens)}}
}

// attachTitleJobStatus 用一次批量查询补齐列表/详情的标题任务状态；无任务保持为空。
func attachTitleJobStatus(ctx context.Context, items []dtochat.ConversationResp) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	jobs, err := db.EntClient.KaguyaTitleJob.Query().
		Where(kaguyatitlejob.ConversationIDIn(ids...)).
		Select(kaguyatitlejob.FieldConversationID, kaguyatitlejob.FieldStatus, kaguyatitlejob.FieldRevision).All(ctx)
	if err != nil {
		return err
	}
	status := make(map[string]string, len(jobs))
	revisions := make(map[string]int64, len(jobs))
	for _, job := range jobs {
		status[job.ConversationID] = string(job.Status)
		revisions[job.ConversationID] = job.Revision
	}
	for index := range items {
		items[index].TitleJobStatus = status[items[index].ID]
		items[index].TitleJobRevision = revisions[items[index].ID]
	}
	return nil
}

func (s *AgentSvc) ConversationPage(ctx context.Context, req *dtochat.ConversationPageReq) (*dtochat.ConversationListResp, error) {
	q := db.EntClient.KaguyaConversation.Query().Where(kaguyaconversation.DeletedAtIsNil())
	if !global.Cfg.ChannelsEnabled() {
		q.Where(kaguyaconversation.SourceEQ(kaguyaconversation.SourceLocal))
	}
	if req.ProjectID != "" {
		if req.IsProject != nil && !*req.IsProject {
			return nil, ErrConversationUpdate
		}
		if _, err := (&projectsvc.ProjectSvc{}).Detail(ctx, req.ProjectID); err != nil {
			return nil, err
		}
		q.Where(kaguyaconversation.ProjectIDEQ(req.ProjectID))
	} else if req.IsProject != nil && *req.IsProject {
		q.Where(kaguyaconversation.ProjectIDNotNil())
	} else {
		q.Where(kaguyaconversation.ProjectIDIsNil())
	}
	if req.Keyword != "" {
		q.Where(kaguyaconversation.TitleHasPrefix(req.Keyword))
	}
	if req.Favorite != nil {
		q.Where(kaguyaconversation.FavoriteEQ(*req.Favorite))
	}
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Order(kaguyaconversation.ByLastMessageAt(sql.OrderDesc()), kaguyaconversation.ByID(sql.OrderDesc())).
		Offset((req.Page - 1) * req.PageSize).Limit(req.PageSize).All(ctx)
	if err != nil {
		return nil, err
	}
	resp := &dtochat.ConversationListResp{Items: make([]dtochat.ConversationResp, 0, len(rows)), Total: total, Page: req.Page, PageSize: req.PageSize}
	for _, row := range rows {
		resp.Items = append(resp.Items, conversationResp(row))
	}
	if err := attachTitleJobStatus(ctx, resp.Items); err != nil {
		return nil, err
	}
	return resp, nil
}
func (s *AgentSvc) ConversationDetail(ctx context.Context, id string) (*dtochat.ConversationResp, error) {
	row, err := db.EntClient.KaguyaConversation.Query().Where(kaguyaconversation.IDEQ(id), kaguyaconversation.DeletedAtIsNil()).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrConversationNotFound
	}
	if err != nil {
		return nil, err
	}
	if row.Source == "channel" && !global.Cfg.ChannelsEnabled() {
		return nil, ErrConversationNotFound
	}
	resp := conversationResp(row)
	lastModelID, err := conversationLastModelID(ctx, id)
	if err != nil {
		return nil, err
	}
	resp.LastModelID = lastModelID
	refs, err := lastTurnMemoryRefs(ctx, id)
	if err != nil {
		return nil, err
	}
	resp.MemoryRefs = refs
	items := []dtochat.ConversationResp{resp}
	if err := attachTitleJobStatus(ctx, items); err != nil {
		return nil, err
	}
	return &items[0], nil
}

// lastTurnMemoryRefs 解析最近一轮的召回引用；已删除页面显示“已删除”，
// 不能通过历史版本接口绕过删除。
func lastTurnMemoryRefs(ctx context.Context, conversationID string) (*dtomemory.MemoryRefsResp, error) {
	turn, err := db.EntClient.KaguyaChatTurn.Query().
		Where(kaguyachatturn.ConversationIDEQ(conversationID), kaguyachatturn.StatusEQ(kaguyachatturn.StatusCompleted)).
		Select(kaguyachatturn.FieldTurnIndex, kaguyachatturn.FieldMemoryRefs).
		Order(ent.Desc(kaguyachatturn.FieldTurnIndex)).First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(turn.MemoryRefs.Refs) == 0 {
		return nil, nil
	}
	return memorysvc.NewService(db.EntClient, global.Logger).TurnMemoryRefs(ctx, turn.MemoryRefs)
}

// conversationLastModelID 解析最近一轮使用的本地模型记录 ID，供前端续聊时默认选中。
// 会话没有轮次，或对应模型、提供商已删除时返回空，调用方回落到全局默认模型。
func conversationLastModelID(ctx context.Context, conversationID string) (string, error) {
	turn, err := db.EntClient.KaguyaChatTurn.Query().
		Where(kaguyachatturn.ConversationIDEQ(conversationID)).
		Select(kaguyachatturn.FieldProviderID, kaguyachatturn.FieldModelID).
		Order(ent.Desc(kaguyachatturn.FieldTurnIndex)).First(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	model, err := db.EntClient.KaguyaModelsInfo.Query().
		Where(kaguyamodelsinfo.DeletedAtIsNil(), kaguyamodelsinfo.ProviderIDEQ(turn.ProviderID), kaguyamodelsinfo.ModelIDEQ(turn.ModelID),
			kaguyamodelsinfo.HasProviderWith(kaguyaproviderinfo.DeletedAtIsNil())).
		Select(kaguyamodelsinfo.FieldID).Only(ctx)
	if ent.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return model.ID, nil
}

func (s *AgentSvc) ConversationUpdate(ctx context.Context, id string, req *dtochat.ConversationUpdateReq) (*dtochat.ConversationResp, error) {
	if req.Title == nil && req.Favorite == nil && req.MemoryMode == nil && req.PermissionMode == nil {
		return nil, ErrConversationUpdate
	}
	if req.Title != nil && (strings.TrimSpace(*req.Title) == "" || len([]rune(*req.Title)) > 200) {
		return nil, ErrConversationUpdate
	}
	mode := permission.ModeFullAccess
	if req.PermissionMode != nil {
		parsed, ok := permission.Parse(*req.PermissionMode)
		if !ok {
			return nil, ErrPermissionModeInvalid
		}
		mode = parsed
	}
	_, release, err := acquireConversation(id)
	if err != nil {
		return nil, err
	}
	defer release()
	tx, err := db.EntClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	update := tx.Client().KaguyaConversation.UpdateOneID(id).Where(kaguyaconversation.DeletedAtIsNil(), kaguyaconversation.SourceEQ(kaguyaconversation.SourceLocal))
	titleChanged := req.Title != nil
	if titleChanged {
		update.SetTitle(strings.TrimSpace(*req.Title)).AddTitleRevision(1)
	}
	if req.Favorite != nil {
		update.SetFavorite(*req.Favorite)
	}
	if req.MemoryMode != nil {
		update.SetMemoryMode(kaguyaconversation.MemoryMode(*req.MemoryMode))
	}
	if req.PermissionMode != nil {
		update.SetPermissionMode(kaguyaconversation.PermissionMode(mode))
	}
	row, err := update.Save(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrConversationNotFound
	}
	if err != nil {
		return nil, err
	}
	if req.MemoryMode != nil {
		// 会话记忆模式变化提升策略版本，使在途提案不能再发布。
		if err := memorysvc.BumpPolicyEpoch(ctx, tx.Client()); err != nil {
			return nil, err
		}
	}
	var canceledTitleJob *ent.KaguyaTitleJob
	if titleChanged {
		// 手动改名与自动生成共享 title_revision：取消在途任务，事件携带新版本。
		canceledTitleJob, err = CancelJobs(ctx, tx.Client(), id, "title_renamed")
		if err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if titleChanged {
		publishTitleJob(canceledTitleJob)
		if queue := DefaultTitleQueue; queue != nil {
			queue.Cancel(id)
		}
		DefaultTitlePublisher.Publish(dtochat.TitleEvent{
			Type: dtochat.TitleEventUpdated, ConversationID: id, Revision: row.TitleRevision, Title: row.Title,
		})
	}
	resp := conversationResp(row)
	return &resp, nil
}

// ConversationInstructionsUpgrade 把旧项目会话的合并快照归档并切换为 split：
// 保留 agent_instructions 原文作为归档，捕获当前项目指令写入 project_instructions。
// 运行中的会话返回 ChatBusy，下一轮才使用新格式。
func (s *AgentSvc) ConversationInstructionsUpgrade(ctx context.Context, id string) (*dtochat.ConversationResp, error) {
	_, release, err := acquireConversation(id)
	if err != nil {
		return nil, err
	}
	defer release()
	row, err := db.EntClient.KaguyaConversation.Query().
		Where(kaguyaconversation.IDEQ(id), kaguyaconversation.DeletedAtIsNil()).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrConversationNotFound
	}
	if err != nil {
		return nil, err
	}
	if row.Source == "channel" {
		return nil, ErrConversationUpdate
	}
	if row.InstructionsFormat == kaguyaconversation.InstructionsFormatSplit {
		resp := conversationResp(row)
		return &resp, nil
	}
	projectDir := ""
	if row.ProjectID != nil {
		projectDir, err = (&projectsvc.ProjectSvc{}).Workspace(ctx, *row.ProjectID)
		if err != nil {
			return nil, err
		}
	}
	project, err := loadProjectInstructions(ctx, projectDir)
	if err != nil {
		return nil, err
	}
	updated, err := db.EntClient.KaguyaConversation.UpdateOneID(id).
		Where(kaguyaconversation.DeletedAtIsNil()).
		SetProjectInstructions(project).
		SetInstructionsFormat(kaguyaconversation.InstructionsFormatSplit).Save(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrConversationNotFound
	}
	if err != nil {
		return nil, err
	}
	resp := conversationResp(updated)
	return &resp, nil
}

// ConversationDelete 删除会话。Memory 接入后必须显式扩展：
// 同事务撤销该会话来源的可用性、取消待处理来源/作业，依赖页面保守标 stale
// 移出自动召回；purgeMemory 为真时进一步删除来源及其派生记忆内容。
// 绝不随会话解除归属把来源改写为 personal/shared。
func (s *AgentSvc) ConversationDelete(ctx context.Context, id string, purgeMemory bool) error {
	_, release, err := acquireConversation(id)
	if err != nil {
		return err
	}
	defer release()
	tx, err := db.EntClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	del := tx.Client().KaguyaConversation.UpdateOneID(id).Where(kaguyaconversation.DeletedAtIsNil())
	if !global.Cfg.ChannelsEnabled() {
		del.Where(kaguyaconversation.SourceEQ(kaguyaconversation.SourceLocal))
	}
	err = del.SetDeletedAt(time.Now()).Exec(ctx)
	if ent.IsNotFound(err) {
		return ErrConversationNotFound
	}
	if err != nil {
		return err
	}
	if err := channelstore.Detach(ctx, tx.Client(), id); err != nil {
		if errors.Is(err, channelstore.ErrStale) {
			return ErrConversationBusy
		}
		return err
	}
	canceledTitleJob, err := CancelJobs(ctx, tx.Client(), id, "conversation_deleted")
	if err != nil {
		return err
	}
	if err := memorysvc.OnConversationDeletedTx(ctx, tx.Client(), id, purgeMemory); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	publishTitleJob(canceledTitleJob)
	if queue := DefaultTitleQueue; queue != nil {
		queue.Cancel(id)
	}
	return nil
}
func (s *AgentSvc) ConversationTurns(ctx context.Context, id string, req *dtochat.TurnPageReq) (*dtochat.TurnListResp, error) {
	if req.Limit < 1 || req.Limit > 100 || req.Page < 0 || req.Before < 0 || (req.Page > 0 && req.Before > 0) {
		return nil, ErrConversationUpdate
	}
	if _, err := s.ConversationDetail(ctx, id); err != nil {
		return nil, err
	}
	// 展示层包含进行中/中断的轮次，让用户能看到已产生的内容；续聊上下文与用量只信任 completed。
	q := db.EntClient.KaguyaChatTurn.Query().Where(kaguyachatturn.ConversationIDEQ(id))
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, err
	}
	totalPages := int((int64(total) + int64(req.Limit) - 1) / int64(req.Limit))
	page := req.Page
	if page > 0 {
		page = min(page, max(totalPages, 1))
		q.Where(kaguyachatturn.TurnIndexGT(int64(page-1)*int64(req.Limit)), kaguyachatturn.TurnIndexLTE(int64(page)*int64(req.Limit)))
	} else if req.Before > 0 {
		q.Where(kaguyachatturn.TurnIndexLT(req.Before))
	}
	// 展示查询不读取体积较大且包含 provider 私有元数据的模型上下文。
	fields := make([]string, 0, len(kaguyachatturn.Columns))
	for _, f := range kaguyachatturn.Columns {
		if f != kaguyachatturn.FieldMessages && f != kaguyachatturn.FieldContextMessages {
			fields = append(fields, f)
		}
	}
	// Page numbers already have an exact turn-index range. Cursor mode uses
	// one extra metadata row to detect older history, without loading its blocks.
	queryLimit := req.Limit
	if page == 0 {
		queryLimit++
	}
	rows, err := q.Select(fields...).Order(kaguyachatturn.ByTurnIndex(sql.OrderDesc())).Limit(queryLimit).All(ctx)
	if err != nil {
		return nil, err
	}
	resp := &dtochat.TurnListResp{Items: make([]dtochat.StoredTurn, 0), HasMore: len(rows) > req.Limit,
		Total: int64(total), Page: page, PageSize: req.Limit, TotalPages: totalPages}
	if resp.HasMore {
		rows = rows[:req.Limit]
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	blocksByTurn := make(map[string][]*ent.KaguyaChatBlock)
	if len(ids) > 0 {
		blocksQuery := db.EntClient.KaguyaChatBlock.Query().Where(kaguyachatblock.TurnIDIn(ids...)).Order(kaguyachatblock.BySequence())
		if req.Compact {
			// Do not even read large folded payloads from the database.
			blockFields := make([]string, 0, len(kaguyachatblock.Columns))
			for _, field := range kaguyachatblock.Columns {
				if field != kaguyachatblock.FieldText && field != kaguyachatblock.FieldInput && field != kaguyachatblock.FieldOutput && field != kaguyachatblock.FieldErrorMessage {
					blockFields = append(blockFields, field)
				}
			}
			blocksQuery.Select(blockFields...)
		}
		blocks, err := blocksQuery.All(ctx)
		if err != nil {
			return nil, err
		}
		if req.Compact {
			texts, err := db.EntClient.KaguyaChatBlock.Query().Where(kaguyachatblock.TurnIDIn(ids...), kaguyachatblock.TypeEQ(kaguyachatblock.TypeText)).Select(kaguyachatblock.FieldID, kaguyachatblock.FieldText).All(ctx)
			if err != nil {
				return nil, err
			}
			textByID := make(map[string]string, len(texts))
			for _, block := range texts {
				textByID[block.ID] = block.Text
			}
			for _, block := range blocks {
				block.Text = textByID[block.ID]
			}
		}
		for _, block := range blocks {
			blocksByTurn[block.TurnID] = append(blocksByTurn[block.TurnID], block)
		}
	}
	approvalsByTurn := make(map[string][]dtochat.Approval)
	if len(ids) > 0 {
		approvals, err := db.EntClient.KaguyaApproval.Query().Where(kaguyaapproval.ConversationIDEQ(id), kaguyaapproval.TurnIDIn(ids...), kaguyaapproval.DeletedAtIsNil()).
			Order(ent.Asc(kaguyaapproval.FieldRequestedAt), ent.Asc(kaguyaapproval.FieldApprovalID)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, approval := range approvals {
			approvalsByTurn[approval.TurnID] = append(approvalsByTurn[approval.TurnID], approvalAudit(approval))
		}
	}
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		turn := dtochat.StoredTurn{ID: row.ID, SkillSelections: row.SkillSelections, PreparationUsage: row.PreparationUsage, Approvals: approvalsByTurn[row.ID], TurnIndex: row.TurnIndex, UserContent: row.UserContent, ProviderName: row.ProviderName,
			ModelID: row.ModelID, ModelName: row.ModelName, APIProtocol: row.APIProtocol, StartedAt: row.StartedAt, FinishedAt: row.FinishedAt,
			DurationMS: row.DurationMs, ToolCalls: row.ToolCalls, FinishReason: row.FinishReason, Status: string(row.Status), ChannelDelivery: row.ChannelDelivery, CompactionCount: row.CompactionCount,
			Usage:  dtochat.Usage{InputTokens: int(row.InputTokens), OutputTokens: int(row.OutputTokens), TotalTokens: int(row.TotalTokens), CachedTokens: int(row.CachedTokens), CacheCreationTokens: int(row.CacheCreationTokens), ReasoningTokens: int(row.ReasoningTokens)},
			Blocks: make([]dtochat.StoredBlock, 0, len(blocksByTurn[row.ID]))}
		if len(row.MemoryRefs.Refs) > 0 {
			refs, err := memorysvc.NewService(db.EntClient, global.Logger).TurnMemoryRefs(ctx, row.MemoryRefs)
			if err != nil {
				return nil, err
			}
			turn.MemoryRefs = refs
		}
		if len(row.ReferenceSummary.Sources) > 0 || len(row.ReferenceSummary.Warnings) > 0 {
			summary := row.ReferenceSummary
			turn.ReferenceSummary = &summary
		}
		for _, b := range blocksByTurn[row.ID] {
			block, err := storedBlock(b)
			if err != nil {
				return nil, err
			}
			if req.Compact && b.Type != kaguyachatblock.TypeText {
				block.DetailsDeferred = true
				// 只有真正产生了结果（结束顺序推进）的工具块才可展开；
				// 进行中/中断的工具调用结束顺序与开始相同，避免无结果时请求详情。
				block.HasOutput = b.Type == kaguyachatblock.TypeToolCall && b.EndOrder > b.StartOrder
			}
			turn.Blocks = append(turn.Blocks, block)
		}
		resp.Items = append(resp.Items, turn)
	}
	if page > 0 {
		resp.HasMore = page > 1
	}
	if resp.HasMore && len(resp.Items) > 0 {
		resp.NextBefore = resp.Items[0].TurnIndex
	}
	return resp, nil
}

func storedBlock(b *ent.KaguyaChatBlock) (dtochat.StoredBlock, error) {
	block := dtochat.StoredBlock{Sequence: b.Sequence, Type: dtochat.BlockType(b.Type), Text: b.Text, ToolCallID: b.ToolCallID,
		ToolName: b.ToolName, Input: b.Input, ProviderExecuted: b.ProviderExecuted, IsError: b.IsError, ErrorMessage: b.ErrorMessage,
		StartedAt: b.StartedAt, FinishedAt: b.FinishedAt, StartOrder: b.StartOrder, EndOrder: b.EndOrder}
	if len(b.Output) > 0 {
		if err := json.Unmarshal(b.Output, &block.Output); err != nil {
			return block, fmt.Errorf("decode stored tool output: %w", err)
		}
	}
	return block, nil
}

func (s *AgentSvc) ConversationBlock(ctx context.Context, req *dtochat.BlockDetailReq) (*dtochat.StoredBlock, error) {
	if !global.Cfg.ChannelsEnabled() {
		if _, err := s.ConversationDetail(ctx, req.ID); err != nil {
			return nil, err
		}
	}
	if req.TurnIndex < 1 || req.Sequence < 1 {
		return nil, ErrConversationUpdate
	}
	row, err := db.EntClient.KaguyaChatBlock.Query().Where(kaguyachatblock.SequenceEQ(req.Sequence),
		kaguyachatblock.HasTurnWith(kaguyachatturn.ConversationIDEQ(req.ID), kaguyachatturn.TurnIndexEQ(req.TurnIndex),
			kaguyachatturn.HasConversationWith(kaguyaconversation.DeletedAtIsNil()))).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrConversationNotFound
	}
	if err != nil {
		return nil, err
	}
	block, err := storedBlock(row)
	return &block, err
}
