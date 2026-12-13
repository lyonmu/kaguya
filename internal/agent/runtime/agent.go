// Package agent 组装并运行完整的 Agent 运行时（模型/提供商、system prompt、工具），
// 并在每次回答后记录运行信息（token 用量、耗时、思考时长、工具调用次数等）。
package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"charm.land/fantasy"
	"charm.land/fantasy/providers/anthropic"
	"charm.land/fantasy/providers/openai"

	"github.com/lyonmu/kaguya/internal/agent/chatgpt"
	token "github.com/lyonmu/kaguya/internal/agent/token"
	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/global"
	"go.uber.org/zap"
)

// ProviderConfig 描述如何通过提供商协议构造底层模型。
type ProviderConfig struct {
	// Local accounting metadata; never sent to the provider.
	ChatGPT        *chatgpt.Session `json:"-"`
	ProviderID     string
	ModelRecordID  string
	ModelName      string
	Type           consts.ProviderType     // normal 使用标准协议；opencode-go 追加会话请求头
	Name           string                  // 提供商名称（记录元数据用）
	Protocol       consts.ProviderProtocol // 模型协议类型，决定运行时使用哪套请求实现
	BaseURL        string                  // 提供商 BaseURL，按字符串原样与 RequestPath 拼接
	RequestPath    string                  // 模型请求路径，与 BaseURL 拼接成最终请求地址
	APIKey         string                  // API Key
	ModelID        string                  // 调用 API 时使用的模型标识符
	ConversationID string                  // 本地会话雪花 ID，通过 X-Conversation-ID 透传；不是上游托管会话 ID

	ReasoningEnabled consts.Status          // 是否启用思考，按协议映射为明确的开关参数
	ReasoningEffort  consts.ReasoningEffort // 思考强度，仅在启用思考时参与映射
}

// Option 配置 Agent 的可选参数。
type Option func(*Agent)

// Agent 是 fantasy.Agent 的运行时包装：
// 1. 组装底层模型（WithProvider/WithModel）+ system prompt + 工具；
// 2. 包装 Stream，统计耗时，并在每次回答后调用 UsageRecorder 记录运行信息。
type Agent struct {
	inner    fantasy.Agent       // 组装好的底层 fantasy.Agent
	recorder token.UsageRecorder // 运行信息记录器，可为空

	provider string // 提供商名称（记录元数据）
	model    string // 模型名称（记录元数据）

	modelCfg    fantasy.LanguageModel // WithModel 注入的模型
	providerCfg ProviderConfig        // WithProvider 暂存的提供商配置
	modelCount  int                   // 模型来源设置次数（校验 0/1 个）

	systemPrompt string              // 系统提示词
	tools        []fantasy.AgentTool // 工具列表

	conversationIDFunc func(context.Context) string // 会话 ID 取值函数
	messageIDFunc      func(context.Context) string // 消息 ID 取值函数
}

// New 组装 Agent 运行时。必须且只能设置一次模型来源（WithProvider 或 WithModel）。
func New(opts ...Option) (*Agent, error) {
	a := &Agent{}
	for _, opt := range opts {
		opt(a)
	}

	// 模型来源约束：有且只能有一个
	switch a.modelCount {
	case 0:
		return nil, errors.New("agent model is required: set WithModel or WithProvider")
	case 1:
	default:
		return nil, errors.New("agent model is configured more than once")
	}

	// 组装底层 fantasy.Agent，注入 system prompt 与工具
	var lm fantasy.LanguageModel
	if a.modelCfg != nil {
		lm = a.modelCfg
		a.provider = lm.Provider()
		a.model = lm.Model()
	} else {
		var err error
		lm, err = buildLanguageModel(context.Background(), a.providerCfg)
		if err != nil {
			return nil, err
		}
		a.provider = a.providerCfg.Name
		a.model = a.providerCfg.ModelID
	}
	lm = withRetryableStreamErrors(withIdleStreamTimeout(lm, providerIdleTimeout))

	agentOpts := make([]fantasy.AgentOption, 0, 3)
	if a.systemPrompt != "" {
		agentOpts = append(agentOpts, fantasy.WithSystemPrompt(a.systemPrompt))
	}
	if len(a.tools) > 0 {
		agentOpts = append(agentOpts, fantasy.WithTools(a.tools...))
	}
	providerOptions, err := reasoningProviderOptions(a.providerCfg)
	if err != nil {
		return nil, err
	}
	if len(providerOptions) > 0 {
		agentOpts = append(agentOpts, fantasy.WithProviderOptions(providerOptions))
	}
	a.inner = fantasy.NewAgent(lm, agentOpts...)

	// 默认从 context 读取会话/消息 ID，可用选项覆盖
	if a.conversationIDFunc == nil {
		a.conversationIDFunc = token.ConversationIDFromContext
	}
	if a.messageIDFunc == nil {
		a.messageIDFunc = token.MessageIDFromContext
	}

	return a, nil
}

// WithModel 直接注入底层模型（测试/自定义场景用）。与 WithProvider 二选一。
func WithModel(m fantasy.LanguageModel) Option {
	return func(a *Agent) {
		if m == nil {
			// 空模型直接跳过，让 New 给出明确的"模型缺失"错误，而不是落到 buildLanguageModel 报协议不支持
			return
		}
		a.modelCount++
		a.modelCfg = m
	}
}

// WithProvider 按协议 + BaseURL + APIKey + ModelID 构造底层模型。与 WithModel 二选一。
// 模型在 New 阶段构造，构造失败（如未知协议）会由 New 返回错误。
func WithProvider(cfg ProviderConfig) Option {
	return func(a *Agent) {
		a.modelCount++
		a.providerCfg = cfg
	}
}

// WithSystemPrompt 设置系统提示词。
func WithSystemPrompt(prompt string) Option {
	return func(a *Agent) {
		a.systemPrompt = prompt
	}
}

// WithTools 注册 Agent 可用工具。
func WithTools(tools ...fantasy.AgentTool) Option {
	return func(a *Agent) {
		a.tools = append(a.tools, tools...)
	}
}

// WithRecorder 设置运行信息记录器（可为空，为空则不记录）。
func WithRecorder(r token.UsageRecorder) Option {
	return func(a *Agent) {
		a.recorder = r
	}
}

// WithConversationIDFunc 自定义会话 ID 取值函数，默认从 context 读取。
func WithConversationIDFunc(fn func(context.Context) string) Option {
	return func(a *Agent) {
		a.conversationIDFunc = fn
	}
}

// WithMessageIDFunc 自定义消息 ID 取值函数，默认从 context 读取。
func WithMessageIDFunc(fn func(context.Context) string) Option {
	return func(a *Agent) {
		a.messageIDFunc = fn
	}
}

// buildLanguageModel 按协议构造 fantasy.LanguageModel。
func buildLanguageModel(ctx context.Context, cfg ProviderConfig) (fantasy.LanguageModel, error) {
	var (
		provider fantasy.Provider
		err      error
	)

	if cfg.Type == consts.ProviderTypeChatGPT {
		if cfg.ChatGPT == nil || cfg.APIKey != "" || cfg.BaseURL != chatgpt.BaseURL || cfg.RequestPath != "/responses" || cfg.Protocol != consts.ProtocolOpenAIResponses {
			return nil, chatgpt.ErrAccess
		}
		return subscriptionModel(ctx, cfg.ModelID, subscriptionClient{cfg.ChatGPT})
	}
	request, err := newProviderRequest(cfg.BaseURL, cfg.RequestPath, cfg.Protocol)
	if err != nil {
		return nil, err
	}
	client := newProviderHTTPClient(request.endpoint)

	headers := map[string]string{}
	if cfg.ConversationID != "" {
		headers["X-Conversation-ID"] = cfg.ConversationID
	}
	switch cfg.Type {
	case "", consts.ProviderTypeNormal:
	case consts.ProviderTypeOpenCodeGo:
		if cfg.ConversationID != "" {
			headers["x-opencode-session"] = cfg.ConversationID
		}
	default:
		return nil, fmt.Errorf("unsupported provider type %q", cfg.Type)
	}
	switch cfg.Protocol {
	case consts.ProtocolOpenAIChat:
		provider, err = openai.New(
			openai.WithAPIKey(cfg.APIKey),
			openai.WithBaseURL(request.sdkBaseURL),
			openai.WithHTTPClient(client),
			openai.WithHeaders(headers),
		)
	case consts.ProtocolOpenAIResponses:
		provider, err = openai.New(
			openai.WithAPIKey(cfg.APIKey),
			openai.WithBaseURL(request.sdkBaseURL),
			openai.WithHTTPClient(client),
			openai.WithHeaders(headers),
			openai.WithUseResponsesAPI(),
			// 协议由用户显式指定，不应因自定义模型名称退回 Chat API。
			openai.WithResponsesAPIFunc(func(string) bool { return true }),
		)
	case consts.ProtocolAnthropic:
		provider, err = anthropic.New(
			anthropic.WithAPIKey(cfg.APIKey),
			anthropic.WithBaseURL(request.sdkBaseURL),
			anthropic.WithHTTPClient(client),
			anthropic.WithHeaders(headers),
		)
	default:
		return nil, fmt.Errorf("unsupported provider protocol %q", cfg.Protocol)
	}
	if err != nil {
		return nil, fmt.Errorf("create provider %q: %w", cfg.Protocol, err)
	}

	lm, err := provider.LanguageModel(ctx, cfg.ModelID)
	if err != nil {
		return nil, fmt.Errorf("create language model %q: %w", cfg.ModelID, err)
	}
	if cfg.Protocol == consts.ProtocolOpenAIResponses {
		lm = checkedResponses{LanguageModel: lm}
	}
	return lm, nil
}

// CompletedTaskText 提取无工具任务末步的全部可见正文。Response 可能回退至早先步骤。
func CompletedTaskText(result *fantasy.AgentResult) (string, error) {
	if result == nil || len(result.Steps) == 0 {
		return "", errors.New("model returned no steps")
	}
	last := result.Steps[len(result.Steps)-1]
	if last.FinishReason != fantasy.FinishReasonStop || len(last.Content.ToolCalls()) != 0 {
		return "", fmt.Errorf("unexpected task completion (finish reason: %s)", last.FinishReason)
	}
	var out strings.Builder
	for _, part := range last.Content {
		if text, ok := fantasy.AsContentType[fantasy.TextContent](part); ok {
			out.WriteString(text.Text)
		}
	}
	if strings.TrimSpace(out.String()) == "" {
		return "", errors.New("model returned empty text")
	}
	return out.String(), nil
}

// Stream 流式执行一次完整回答并记录运行信息。
// Stream 会包装 OnReasoningStart/OnReasoningEnd 回调统计思考时长，
// 用户传入的回调会被链式调用，不受影响。
func (a *Agent) Stream(ctx context.Context, call fantasy.AgentStreamCall) (*fantasy.AgentResult, error) {
	startedAt := time.Now()
	timer := a.wrapReasoningTimer(&call)
	result, err := a.inner.Stream(ctx, call)
	a.record(ctx, startedAt, timer, result, err)
	return result, err
}

// reasoningTimer 统计一次调用中模型思考（reasoning）的总时长。
// 思考时长只能通过 stream 回调精确测量。
type reasoningTimer struct {
	// fantasy v0.33.2 中 stream 处理与工具执行严格同步于调用方 goroutine，
	// 回调在消费流的同一个 goroutine 中触发；保留锁作为防御，防止未来异步路径引入竞态
	mu     sync.Mutex
	active map[string]time.Time // id -> 思考开始时间
	total  time.Duration        // 累计思考时长
}

func (t *reasoningTimer) start(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active[id] = time.Now()
}

func (t *reasoningTimer) end(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if started, ok := t.active[id]; ok {
		t.total += time.Since(started)
		delete(t.active, id)
	}
}

func (t *reasoningTimer) duration() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.total
}

// wrapReasoningTimer 包装 OnReasoningStart/OnReasoningEnd 回调统计思考时长。
func (a *Agent) wrapReasoningTimer(call *fantasy.AgentStreamCall) *reasoningTimer {
	timer := &reasoningTimer{active: make(map[string]time.Time)}

	onStart := call.OnReasoningStart
	call.OnReasoningStart = func(id string, reasoning fantasy.ReasoningContent) error {
		timer.start(id)
		if onStart != nil {
			return onStart(id, reasoning)
		}
		return nil
	}

	onEnd := call.OnReasoningEnd
	call.OnReasoningEnd = func(id string, reasoning fantasy.ReasoningContent) error {
		timer.end(id)
		if onEnd != nil {
			return onEnd(id, reasoning)
		}
		return nil
	}

	return timer
}

// record 组装 TurnUsage 并写入记录器。
// 记录失败只记 warning 日志，不影响回答结果返回。
func (a *Agent) record(
	ctx context.Context,

	startedAt time.Time,
	timer *reasoningTimer,
	result *fantasy.AgentResult,
	err error,
) {
	if a.recorder == nil {
		return
	}

	finishedAt := time.Now()

	turn := token.TurnUsage{
		Provider:      a.provider,
		Model:         a.model,
		Mode:          "stream",
		StartedAt:     startedAt,
		FinishedAt:    finishedAt,
		TotalDuration: finishedAt.Sub(startedAt),
	}

	if a.conversationIDFunc != nil {
		turn.ConversationID = a.conversationIDFunc(ctx)
	}
	if a.messageIDFunc != nil {
		turn.MessageID = a.messageIDFunc(ctx)
	}
	if timer != nil {
		turn.ReasoningDuration = timer.duration()
	}
	if err != nil {
		turn.Err = err.Error()
	}

	if result != nil {
		turn.FinishReason = string(result.Response.FinishReason)
		turn.Total = token.FromFantasyUsage(result.TotalUsage)
		turn.UsageKnown = turn.Total.TotalTokens > 0 // Missing provider usage is not confirmed zero consumption.

		// 逐 step 记录 token 用量与工具调用次数，并累加本轮总数
		if len(result.Steps) > 0 {
			turn.Steps = make([]token.StepUsage, 0, len(result.Steps))
			for i, step := range result.Steps {
				toolCalls := len(step.Response.Content.ToolCalls())
				turn.ToolCalls += toolCalls
				turn.Steps = append(turn.Steps, token.StepUsage{
					StepIndex: i + 1,
					Usage:     token.FromFantasyUsage(step.Response.Usage),
					ToolCalls: toolCalls,
				})
			}
		}
	}

	if err := a.recorder.RecordUsage(ctx, turn); err != nil {
		// Recorder/driver failures may echo sensitive storage arguments.
		global.Logger.Warn("record agent usage failed", zap.String("reason", "usage_persist_failed"))
	}
}

func subscriptionModel(ctx context.Context, id string, c subscriptionClient) (fantasy.LanguageModel, error) {
	provider, err := openai.New(openai.WithBaseURL(chatgpt.BaseURL+"/"), openai.WithHTTPClient(c), openai.WithUseResponsesAPI(), openai.WithResponsesAPIFunc(func(string) bool { return true }))
	if err != nil {
		return nil, err
	}
	lm, err := provider.LanguageModel(ctx, id)
	if err != nil {
		return nil, err
	}
	return checkedResponses{LanguageModel: lm, subscription: true}, nil
}
