package agent

import (
	"context"
	"errors"
	"time"

	"charm.land/fantasy"
	"github.com/lyonmu/kaguya/internal/agent/permission"
	"github.com/lyonmu/kaguya/internal/consts"
	dtochat "github.com/lyonmu/kaguya/internal/dto/chat"
	"github.com/lyonmu/kaguya/internal/ent/kaguyachatturn"
	"github.com/lyonmu/kaguya/internal/features"
	"github.com/lyonmu/kaguya/internal/global"
	"github.com/lyonmu/kaguya/internal/power"
	skillsvc "github.com/lyonmu/kaguya/internal/service/skill"
	"go.uber.org/zap"
)

// send 向 dataChan 推送一条消息；客户端已断开（ctx 取消）或 channel 已关闭时返回 false。
func send(ctx context.Context, dataChan chan<- *dtochat.ChatResp, resp *dtochat.ChatResp) bool {
	select {
	case <-ctx.Done():
		return false
	case dataChan <- resp:
		return true
	}
}

// ErrChatModelNotConfigured 表示未指定模型且系统配置无默认模型；
// API 层据其返回固定的用户可读提示。
var ErrChatModelNotConfigured = errors.New("chat model is not configured")

// pushChatError 推送错误帧并结束本轮。
// convID 为空表示会话尚未建立，此时不下发会话标识；否则前端据其定位失败的会话。
func pushChatError(emitter *TurnEmitter, convID string, err error) {
	pushChatErrorWithReference(emitter, convID, err, nil, "")
}

func pushChatErrorWithReference(emitter *TurnEmitter, convID string, err error, summary *dtochat.TurnReferenceSummary, reason string) {
	resp := &dtochat.ChatResp{Err: err, ReferenceSummary: summary, FinishReason: reason}
	if convID != "" {
		resp.Chat = dtochat.Chat{ID: convID, Flag: dtochat.ChatFlagError}
	}
	emitter.Emit(resp)
}

// startFrame 是本轮下发的第一条帧，携带会话 ID 与模型信息；
// MemoryUnavailable 明确提示长期记忆暂不可用的非致命状态。
func startFrame(exec chatExecution) *dtochat.ChatResp {
	model := exec.target.model
	return &dtochat.ChatResp{
		Chat:              dtochat.Chat{ID: exec.conversationID, Flag: dtochat.ChatFlagStart},
		APIProtocol:       consts.ProviderProtocol(model.APIProtocol),
		Created:           time.Now().Unix(),
		ModelID:           model.ModelID,
		ModelName:         model.ModelName,
		MemoryUnavailable: exec.prompt.memory.unavailable,
		SkillSelections:   exec.prompt.skills.selections(),
	}
}

// doneFrame 是本轮唯一的成功终止帧，只在事务提交后下发。
func doneFrame(exec chatExecution, outcome *chatOutcome) *dtochat.ChatResp {
	model, usage := exec.target.model, outcome.usage
	return &dtochat.ChatResp{
		Chat:             dtochat.Chat{ID: exec.conversationID, Flag: dtochat.ChatFlagDone},
		ReferenceSummary: outcome.referenceAudit(),
		CompactionCount:  outcome.compactor.count,
		FinishReason:     outcome.finishReason,
		APIProtocol:      consts.ProviderProtocol(model.APIProtocol),
		Usage: dtochat.Usage{
			InputTokens:         int(usage.InputTokens),
			OutputTokens:        int(usage.OutputTokens),
			TotalTokens:         int(usage.TotalTokens),
			CachedTokens:        int(usage.CacheHitTokens),
			CacheCreationTokens: int(usage.CacheCreationTokens),
			ReasoningTokens:     int(usage.ReasoningTokens),
		},
		Created:   time.Now().Unix(),
		ModelID:   model.ModelID,
		ModelName: model.ModelName,
	}
}

// flushTurn 在生成异常结束时把内存中的增量补写一次，减少断联内容与数据库之间的差距。
func flushTurn(recorder *turnRecorder) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := recorder.flush(ctx); err != nil {
		global.Logger.Sugar().Errorf("flush interrupted turn failed: turn_id=%s err=%v", recorder.turnID, err)
	}
}

// Chat 执行一次流式对话。整体分为四步：
//
//  1. 解析目标模型与提供商；
//  2. 建立会话身份（互斥 + 并发上限）并读取历史；
//  3. 组装工作区、提示词与 Agent，写入 running 占位行并启动增量落库；
//  4. 流式生成；连接中断/停止时保留已推送内容并标 interrupted，
//     成功后把占位行更新为 completed 再下发 done。
//
// SSE 连接就是本轮的生命周期：断联只意味着停止本轮，不表示后台续跑。
// 切换会话不会关闭流式连接，因此各会话的轮次继续执行到完成。
func (s *AgentSvc) Chat(ctx context.Context, dataChan chan *dtochat.ChatResp, req *dtochat.ChatReq) {
	s.runChat(ctx, dataChan, req, nil)
}
func (s *AgentSvc) runChat(ctx context.Context, dataChan chan *dtochat.ChatResp, req *dtochat.ChatReq, job *channelJob) {
	// 先登记工作再占用轮次槽位：关停中直接拒绝，不会在等待期间增加新工作量。
	finishWork, ok := startWork()
	if !ok {
		defer close(dataChan)
		pushChatError(newTurnEmitter(ctx, dataChan), "", ErrServiceStopping)
		return
	}
	defer finishWork()
	defer close(dataChan)
	emitter := newTurnEmitter(ctx, dataChan)

	target, err := resolveChatTarget(ctx, req.ModelID)
	if err != nil {
		pushChatError(emitter, "", err)
		return
	}

	// 仅新会话生成雪花 ID；同一 ID 用于历史查找及上游请求关联。
	convID, err := newConversationID(req.ID)
	if err != nil {
		global.Logger.Sugar().Errorf("generate conversation id failed, err is %+v", err)
		pushChatError(emitter, "", err)
		return
	}
	lease, release, err := acquireConversation(convID)
	if err != nil {
		pushChatError(emitter, convID, err)
		return
	}
	defer release()

	row, history, err := loadConversationRow(ctx, convID)
	if err != nil {
		global.Logger.Sugar().Errorf("load conversation failed: %v", err)
		pushChatError(emitter, convID, err)
		return
	}
	if job == nil && row != nil && row.Source == "channel" || job != nil && (target.model.CapabilityToolUse != consts.IsTrue || job.binding.ConversationID != "" && (row == nil || row.Source != "channel" || row.ChannelBindingID != job.binding.ID || row.ProjectID != nil)) {
		pushChatError(emitter, "", ErrConversationNotFound)
		return
	}
	version := int64(0)
	// 续聊的工作区来自数据库中的项目归属，不接受请求覆盖；
	// 首次失败后留下但尚无轮次的会话同样以数据库记录为准。
	projectID := req.ProjectID
	if row != nil {
		version = row.TurnCount
		projectID = ""
		if row.ProjectID != nil {
			projectID = *row.ProjectID
		}
	}
	// 权限模式：新会话使用请求值，续聊以数据库为权威；请求与数据库不一致时
	// 明确拒绝并要求先 PUT 修改，不允许每请求升降权限。
	mode, err := resolvePermissionMode(row, req.PermissionMode)
	if err != nil {
		pushChatError(emitter, convID, err)
		return
	}

	toolset, err := s.projectTools(ctx, convID, projectID, version)
	if err != nil {
		global.Logger.Sugar().Warnf("prepare project tools failed: conversation_id=%s err=%v", convID, err)
		pushChatError(emitter, convID, err)
		return
	}
	if toolset != nil {
		defer closeToolset(toolset)
	}

	// 每轮生成前进行一次本地召回；失败只降级并明确显示，不阻塞聊天。
	var mem memoryTurn
	if features.Memory {
		mem = s.prepareMemory(ctx, convID, target.model.TokenContextWindow, req.Messages)
	}
	request := *req
	req = &request
	req.DisabledSkillNames, err = skillsvc.TurnDisabled(ctx, row, projectID, req.InitialDisabledSkillIDs)
	if err != nil {
		pushChatError(emitter, req.ID, ErrSkillSelection)
		return
	}
	prompt, err := prepareChatPrompt(ctx, target, toolset, convID, projectID, history, req, mem)
	if err != nil {
		pushChatError(emitter, "", err)
		return
	}

	// 首轮在正文开始生成前立即落库，新会话无需等待完成就出现在列表中；
	// 标题只用用户提问并发生成并异步更新，失败或取消的轮次留下空会话。
	if row == nil && job == nil {
		if err := createConversation(ctx, target, convID, projectID, req.Messages, time.Now(), string(mode), req.DisabledSkillNames...); err != nil {
			global.Logger.Sugar().Errorf("create conversation failed: id=%s err=%v", convID, err)
			pushChatError(emitter, convID, err)
			return
		}
		startEarlyTitleTask(convID)
	}

	// 受限模式先装饰全部工具并组装 Agent，再写入 running 占位行：组装失败
	// （例如提供商凭据不可解密）不留下半截轮次。broker 的 turnID 在占位行
	// 创建后回填，工具只会在流式阶段实际运行。
	var broker *approvalBroker
	if mode != permission.ModeFullAccess {
		broker = newApprovalBroker(convID, "", emitter)
		defer broker.Close()
		prompt.tools = permission.WrapAll(mode, broker, classifyRegisteredTools(prompt.tools))
	}
	agent, err := buildChatAgent(chatExecution{target: target, conversationID: convID, prompt: prompt})
	if err != nil {
		global.Logger.Sugar().Errorf("assemble agent failed, err is %+v", err)
		pushChatError(emitter, "", err)
		return
	}

	// 生成前写入 running 占位行，并按节流增量落库；断联时保留到那一刻的模型输出与工具记录。
	trace := newTurnTrace()
	startedAt := time.Now()
	turnRow, err := job.begin(ctx, turnStart{
		ConversationID: convID, UserContent: req.Messages, StartedAt: startedAt,
		ProviderID: target.provider.ID, ProviderName: target.provider.ProviderName,
		ModelID: target.model.ModelID, ModelName: target.model.ModelName, APIProtocol: string(target.model.APIProtocol),
		GlobalInstructionHash: prompt.globalHash, GlobalInstructionVersion: instructionVersionPointer(prompt.globalVersion),
		PermissionMode: string(mode), ReferenceSummary: prompt.requestedReferences, SkillSelections: prompt.skills.selections(),
	})
	if err != nil {
		global.Logger.Sugar().Errorf("begin turn failed: id=%s err=%v", convID, err)
		pushChatError(emitter, convID, err)
		return
	}
	finishPowerTask := power.Desktop.BeginTask()
	defer finishPowerTask()
	if broker != nil {
		broker.setTurnID(turnRow.ID)
	}
	recorder := startTurnRecorder(turnRow.ID, trace)

	exec := chatExecution{
		target: target, conversationID: convID, version: version, history: history, prompt: prompt,
		requestedProjectID: req.ProjectID, userContent: req.Messages,
		trace: trace, turnID: turnRow.ID, emitter: emitter, permissionMode: mode, approver: broker,
	}
	if job != nil {
		exec.exchangeID = job.exchange.ID
	}
	if !emitter.Emit(startFrame(exec)) {
		recorder.stop()
		flushTurn(recorder)
		status := kaguyachatturn.StatusInterrupted
		if lease.userStop.Load() {
			status = kaguyachatturn.StatusCanceled
		}
		_ = markTurnEnd(exec.turnID, status, time.Now())
		return
	}

	outcome, err := s.streamChat(ctx, agent, exec)
	recorder.stop()
	if err != nil {
		// 用户主动停止标 canceled，断联/超时标 interrupted，其余生成错误标 failed；
		// 三种都保留已经推送给前端的部分内容。
		status := kaguyachatturn.StatusFailed
		switch {
		case lease.userStop.Load():
			status = kaguyachatturn.StatusCanceled
		case ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
			status = kaguyachatturn.StatusInterrupted
		}
		flushTurn(recorder)
		reason := turnFailureReason(status, err)
		if markErr := markTurnEndWithPreparation(exec.turnID, exec.conversationID, status, time.Now(), outcome.preparationAudit(), outcome.referenceAudit(), reason); markErr != nil {
			global.Logger.Sugar().Errorf("mark turn end failed: turn_id=%s err=%v", exec.turnID, markErr)
		}
		fields := []zap.Field{
			zap.String("conversation_id", convID),
			zap.String("turn_id", exec.turnID),
			zap.String("status", string(status)),
			zap.String("reason", reason),
			zap.Duration("duration", time.Since(startedAt)),
		}
		if audit := outcome.preparationAudit(); audit != nil {
			fields = append(fields, zap.Int("summary_calls", audit.SummaryCalls), zap.Int("unreported_calls", audit.UnreportedCalls))
		}
		var provider *fantasy.ProviderError
		if errors.As(err, &provider) {
			fields = append(fields, zap.Int("http_status", provider.StatusCode))
		}
		switch {
		case status == kaguyachatturn.StatusCanceled:
			global.Logger.Info("chat stopped by user", fields...)
		case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
			global.Logger.Warn("chat interrupted by deadline", fields...)
		case ctx.Err() != nil || errors.Is(err, context.Canceled):
			global.Logger.Info("chat interrupted by request cancellation", fields...)
		default:
			// Provider errors can echo credentials, prompts and response bodies.
			// Preserve the cause for the API mapper, not application logs.
			global.Logger.Error("stream chat failed", fields...)
		}
		pushChatErrorWithReference(emitter, convID, err, outcome.referenceAudit(), reason)
		return
	}
	if err := outcome.persist(ctx, exec); err != nil {
		const reason = "storage_failed"
		flushTurn(recorder)
		if markErr := markTurnEndWithPreparation(exec.turnID, exec.conversationID, kaguyachatturn.StatusFailed, time.Now(), outcome.preparationAudit(), outcome.referenceAudit(), reason); markErr != nil {
			global.Logger.Sugar().Errorf("mark turn end failed: turn_id=%s err=%v", exec.turnID, markErr)
		}
		global.Logger.Sugar().Errorf("persist completed conversation failed: id=%s err=%v", convID, err)
		pushChatErrorWithReference(emitter, convID, err, outcome.referenceAudit(), reason)
		return
	}

	usage := outcome.usage
	global.Logger.Sugar().Infof("chat usage: conversation_id=%s input_tokens=%d output_tokens=%d total_tokens=%d reasoning_tokens=%d cached_tokens=%d cache_creation_tokens=%d",
		convID, usage.InputTokens, usage.OutputTokens, usage.TotalTokens, usage.ReasoningTokens, usage.CacheHitTokens, usage.CacheCreationTokens)
	emitter.Emit(doneFrame(exec, outcome))
}
