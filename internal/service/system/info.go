package system

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/lyonmu/kaguya/internal/consts"
	"github.com/lyonmu/kaguya/internal/db"
	dtosystem "github.com/lyonmu/kaguya/internal/dto/system"
	"github.com/lyonmu/kaguya/internal/ent"
	"github.com/lyonmu/kaguya/internal/ent/kaguyamodelsinfo"
	"github.com/lyonmu/kaguya/internal/ent/kaguyasysteminfo"
	"github.com/lyonmu/kaguya/internal/global"
	"github.com/lyonmu/kaguya/internal/power"
	"go.uber.org/zap"
)

var ErrInvalidSystemInfo = errors.New("invalid system configuration")

// 全局指令 reload 由 runtime 注入，避免 service/system 反向依赖 service/agent。
var (
	ReloadGlobalInstructions func(paths []string) error
	GlobalInstructionStatus  func() *dtosystem.InstructionStatus
	// 同一进程中，指令路径和电源配置的提交与通知按同一顺序完成。
	settingsMu sync.Mutex
)

// Info 每次从数据库读取，不使用进程缓存；新请求立即使用已保存配置。
// 基础数据由 internal/init 在启动阶段创建，查询接口不初始化或迁移数据。
func (s *SystemSvc) Info(ctx context.Context) (*dtosystem.SystemInfoResp, error) {
	client := db.EntClient
	row, err := client.KaguyaSystemInfo.Query().Where(kaguyasysteminfo.IDEQ(consts.SystemInfoID)).
		Select(
			kaguyasysteminfo.FieldID, kaguyasysteminfo.FieldAgentMaxSteps,
			kaguyasysteminfo.FieldContextCompactionPercent, kaguyasysteminfo.FieldCommandTimeoutSeconds,
			kaguyasysteminfo.FieldChatMaxRetries, kaguyasysteminfo.FieldGlobalAgentsPaths,
			kaguyasysteminfo.FieldKeepAwakeMode, kaguyasysteminfo.FieldKeepAwakeOnBattery,
			kaguyasysteminfo.FieldGlobalSystemPrompt, kaguyasysteminfo.FieldSystemPrompt,
			kaguyasysteminfo.FieldModelSyncEnabled, kaguyasysteminfo.FieldModelSyncURL, kaguyasysteminfo.FieldProviderSyncURL, kaguyasysteminfo.FieldModelSyncIntervalHours,
			kaguyasysteminfo.FieldModelCatalogCount, kaguyasysteminfo.FieldProviderCatalogCount, kaguyasysteminfo.FieldModelSyncLastAttemptAt,
			kaguyasysteminfo.FieldModelSyncLastSuccessAt, kaguyasysteminfo.FieldModelSyncLastError,
			kaguyasysteminfo.FieldDefaultModelID, kaguyasysteminfo.FieldTaskModelID,
			kaguyasysteminfo.FieldMemoryEnabled, kaguyasysteminfo.FieldMemoryAutoCapture, kaguyasysteminfo.FieldMemoryContextTokens,
		).Only(ctx)
	if err != nil {
		return nil, err
	}
	resp := systemInfoResponse(row)
	if runtimeError := DefaultModelCatalogSyncer.runtimeError(); runtimeError != "" {
		resp.ModelSyncLastError = runtimeError
	}
	if GlobalInstructionStatus != nil {
		resp.InstructionStatus = GlobalInstructionStatus()
	}
	return resp, nil
}

// validateAgentsPaths 校验全局指令路径：单个路径仍是 4096 字符的合法路径约束，
// 不再是内容长度限制；全局文件数量与总字节不再设上限。
func validateAgentsPaths(paths []string) error {
	for _, path := range paths {
		if len(path) > 4096 || strings.ContainsAny(path, "\x00\r\n") || !(filepath.IsAbs(path) || strings.HasPrefix(path, "~/")) {
			return ErrInvalidSystemInfo
		}
	}
	return nil
}

// UpdateAgentsPaths 保存全局指令路径列表并在提交后通知 Manager 重建 watch 集合。
// 旧的整体保存接口继续保留；本接口避免极大路径列表受通用 body 限制。
func (s *SystemSvc) UpdateAgentsPaths(ctx context.Context, paths []string) error {
	if err := validateAgentsPaths(paths); err != nil {
		return err
	}
	if paths == nil {
		paths = []string{}
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if _, err := db.EntClient.KaguyaSystemInfo.UpdateOneID(consts.SystemInfoID).
		SetGlobalAgentsPaths(paths).Save(ctx); err != nil {
		return err
	}
	if ReloadGlobalInstructions != nil {
		if err := ReloadGlobalInstructions(paths); err != nil {
			// 保存已提交；关停期间 Manager 不再接收通知，下次启动加载已保存配置。
			global.Logger.Warn("reload global instructions after path update failed", zap.Error(err))
		}
	}
	return nil
}

func (s *SystemSvc) InfoUpdate(ctx context.Context, req *dtosystem.SystemInfoSaveReq) (*dtosystem.SystemInfoResp, error) {
	if req.ContextCompactionPercent != nil && (*req.ContextCompactionPercent < 10 || *req.ContextCompactionPercent > 95) {
		return nil, ErrInvalidSystemInfo
	}
	if utf8.RuneCountInString(req.SystemPrompt) > 20000 || req.GlobalSystemPrompt != nil && utf8.RuneCountInString(*req.GlobalSystemPrompt) > 20000 || len(req.DefaultModelID) > 64 || len(req.TaskModelID) > 64 {
		return nil, ErrInvalidSystemInfo
	}
	if req.MemoryContextTokens != nil && (*req.MemoryContextTokens < 0 || *req.MemoryContextTokens > 100000) {
		return nil, ErrInvalidSystemInfo
	}
	if req.AgentMaxSteps != nil && (*req.AgentMaxSteps < 0 || *req.AgentMaxSteps > 1000) || req.CommandTimeoutSeconds != nil && (*req.CommandTimeoutSeconds < 1 || *req.CommandTimeoutSeconds > 86400) || req.ChatMaxRetries != nil && (*req.ChatMaxRetries < 0 || *req.ChatMaxRetries > 20) || req.ModelSyncIntervalHours != nil && (*req.ModelSyncIntervalHours < 1 || *req.ModelSyncIntervalHours > 720) {
		return nil, ErrInvalidSystemInfo
	}
	if (req.ModelSyncURL != "" && validateModelSyncURL(req.ModelSyncURL) != nil) || (req.ProviderSyncURL != "" && validateModelSyncURL(req.ProviderSyncURL) != nil) {
		return nil, ErrInvalidSystemInfo
	}
	if err := validateAgentsPaths(req.GlobalAgentsPaths); err != nil {
		return nil, err
	}
	if req.KeepAwakeMode != nil && kaguyasysteminfo.KeepAwakeModeValidator(kaguyasysteminfo.KeepAwakeMode(*req.KeepAwakeMode)) != nil {
		return nil, ErrInvalidSystemInfo
	}
	powerChanged := req.KeepAwakeMode != nil || req.KeepAwakeOnBattery != nil
	if !power.Supported && powerChanged {
		return nil, ErrInvalidSystemInfo
	}
	if req.GlobalAgentsPaths != nil || powerChanged {
		settingsMu.Lock()
		defer settingsMu.Unlock()
	}
	current, err := s.Info(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := db.EntClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// 先取得单例行的写锁，再检查模型；与删除时清空选择的事务串行化。
	// 校验失败时整体回滚，未提交配置不会对其他请求可见。
	update := tx.KaguyaSystemInfo.UpdateOneID(consts.SystemInfoID).
		SetSystemPrompt(req.SystemPrompt).SetModelSyncEnabled(req.ModelSyncEnabled).
		SetDefaultModelID(req.DefaultModelID).SetTaskModelID(req.TaskModelID).
		SetMemoryEnabled(req.MemoryEnabled).SetMemoryAutoCapture(req.MemoryAutoCapture)
	if req.GlobalSystemPrompt != nil {
		update.SetGlobalSystemPrompt(*req.GlobalSystemPrompt)
	}
	if req.ModelSyncIntervalHours != nil {
		update.SetModelSyncIntervalHours(*req.ModelSyncIntervalHours)
	}
	if req.ModelSyncURL != "" {
		update.SetModelSyncURL(req.ModelSyncURL)
	}
	if req.ProviderSyncURL != "" {
		update.SetProviderSyncURL(req.ProviderSyncURL)
	}
	if req.AgentMaxSteps != nil {
		update.SetAgentMaxSteps(*req.AgentMaxSteps)
	}
	if req.ContextCompactionPercent != nil {
		update.SetContextCompactionPercent(*req.ContextCompactionPercent)
	}
	if req.CommandTimeoutSeconds != nil {
		update.SetCommandTimeoutSeconds(*req.CommandTimeoutSeconds)
	}
	if req.KeepAwakeMode != nil {
		update.SetKeepAwakeMode(kaguyasysteminfo.KeepAwakeMode(*req.KeepAwakeMode))
	}
	update.SetNillableKeepAwakeOnBattery(req.KeepAwakeOnBattery)
	if req.ChatMaxRetries != nil {
		update.SetChatMaxRetries(*req.ChatMaxRetries)
	}
	if req.GlobalAgentsPaths != nil {
		update.SetGlobalAgentsPaths(req.GlobalAgentsPaths)
	}
	if req.MemoryContextTokens != nil {
		update.SetMemoryContextTokens(*req.MemoryContextTokens)
	}
	// 记忆隐私开关变化同事务提升策略版本，使在途提案不能再发布。
	if current.MemoryEnabled != req.MemoryEnabled || current.MemoryAutoCapture != req.MemoryAutoCapture {
		update.AddMemoryPolicyEpoch(1)
	}
	row, err := update.Save(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range []string{req.DefaultModelID, req.TaskModelID} {
		if id == "" {
			continue
		}
		exists, err := modelQuery(tx.Client()).Where(kaguyamodelsinfo.IDEQ(id)).Exist(ctx)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrModelNotFound
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if powerChanged {
		power.Desktop.Configure(row.KeepAwakeMode.String(), row.KeepAwakeOnBattery)
	}
	DefaultModelCatalogSyncer.Notify()
	// 路径提交后只通知 Manager；加载失败由其保留旧版本并在后台重试。
	if req.GlobalAgentsPaths != nil && ReloadGlobalInstructions != nil {
		if err := ReloadGlobalInstructions(req.GlobalAgentsPaths); err != nil {
			global.Logger.Warn("reload global instructions after info update failed", zap.Error(err))
		}
	}
	resp := systemInfoResponse(row)
	if GlobalInstructionStatus != nil {
		resp.InstructionStatus = GlobalInstructionStatus()
	}
	return resp, nil
}

func systemInfoResponse(row *ent.KaguyaSystemInfo) *dtosystem.SystemInfoResp {
	resp := &dtosystem.SystemInfoResp{
		ChannelsEnabled: global.Cfg.ChannelsEnabled(),
		SystemInfoSaveReq: dtosystem.SystemInfoSaveReq{
			ContextCompactionPercent: &row.ContextCompactionPercent,
			GlobalSystemPrompt:       &row.GlobalSystemPrompt, SystemPrompt: row.SystemPrompt,
			AgentMaxSteps: &row.AgentMaxSteps, CommandTimeoutSeconds: &row.CommandTimeoutSeconds, ChatMaxRetries: &row.ChatMaxRetries, GlobalAgentsPaths: defaultAgentsPaths(row.GlobalAgentsPaths),
			ModelSyncEnabled: row.ModelSyncEnabled, ModelSyncURL: row.ModelSyncURL, ProviderSyncURL: row.ProviderSyncURL, ModelSyncIntervalHours: &row.ModelSyncIntervalHours,
			DefaultModelID: row.DefaultModelID, TaskModelID: row.TaskModelID,
			MemoryEnabled: row.MemoryEnabled, MemoryAutoCapture: row.MemoryAutoCapture,
			MemoryContextTokens: &row.MemoryContextTokens,
		},
		MemoryPolicyEpoch:     row.MemoryPolicyEpoch,
		ModelSyncCatalogCount: row.ModelCatalogCount, ProviderCatalogCount: row.ProviderCatalogCount,
		ModelSyncLastAttemptAt: row.ModelSyncLastAttemptAt,
		ModelSyncLastSuccessAt: row.ModelSyncLastSuccessAt, ModelSyncLastError: row.ModelSyncLastError,
	}
	if power.Supported {
		mode := row.KeepAwakeMode.String()
		resp.KeepAwakeMode = &mode
		resp.KeepAwakeOnBattery = &row.KeepAwakeOnBattery
	}
	return resp
}

func validateModelSyncURL(raw string) error {
	if len(raw) > 2048 || strings.TrimSpace(raw) != raw {
		return ErrInvalidSystemInfo
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
		return ErrInvalidSystemInfo
	}
	return nil
}

// ChatSystemPrompt 将可编辑的基础提示词与附加提示词拼接。
func ChatSystemPrompt(base, custom string) string {
	base = strings.TrimSpace(base)
	custom = strings.TrimSpace(custom)
	if base == "" {
		return custom
	}
	if custom == "" {
		return base
	}
	return base + "\n\n" + custom
}

// 删除模型/提供商时，在同一事务内取消相关全局选择。
func clearModelSelections(ctx context.Context, client *ent.Client, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	if err := client.KaguyaSystemInfo.Update().Where(kaguyasysteminfo.DefaultModelIDIn(ids...)).SetDefaultModelID("").Exec(ctx); err != nil {
		return err
	}
	return client.KaguyaSystemInfo.Update().Where(kaguyasysteminfo.TaskModelIDIn(ids...)).SetTaskModelID("").Exec(ctx)
}

func defaultAgentsPaths(paths []string) []string {
	if paths == nil {
		return []string{"~/.config/agents/AGENTS.md", "~/.codex/AGENTS.md"}
	}
	return paths
}
