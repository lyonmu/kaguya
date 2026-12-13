package system

import "time"

// SystemInfoSaveReq 整体保存系统配置；空模型 ID 表示取消选择。
type SystemInfoSaveReq struct {
	ContextCompactionPercent *int     `json:"context_compaction_percent,omitempty" binding:"omitempty,min=10,max=95"`
	AgentMaxSteps            *int     `json:"agent_max_steps,omitempty" binding:"omitempty,min=0,max=1000"`
	CommandTimeoutSeconds    *int     `json:"command_timeout_seconds,omitempty" binding:"omitempty,min=1,max=86400"`
	ChatMaxRetries           *int     `json:"chat_max_retries,omitempty" binding:"omitempty,min=0,max=20"`
	KeepAwakeMode            *string  `json:"keep_awake_mode,omitempty" binding:"omitempty,oneof=off auto always" enums:"off,auto,always"`
	KeepAwakeOnBattery       *bool    `json:"keep_awake_on_battery,omitempty"`
	GlobalAgentsPaths        []string `json:"global_agents_paths"`
	GlobalSystemPrompt       *string  `json:"global_system_prompt,omitempty" binding:"omitempty,max=20000"`
	SystemPrompt             string   `json:"system_prompt" binding:"max=20000"`
	ModelSyncEnabled         bool     `json:"model_sync_enabled"`
	ModelSyncURL             string   `json:"model_sync_url" binding:"omitempty,max=2048"`
	ProviderSyncURL          string   `json:"provider_sync_url" binding:"omitempty,max=2048"`
	ModelSyncIntervalHours   *int     `json:"model_sync_interval_hours,omitempty" binding:"omitempty,min=1,max=720"`
	DefaultModelID           string   `json:"default_model_id" binding:"max=64"`
	TaskModelID              string   `json:"task_model_id" binding:"max=64"`
	MemoryEnabled            bool     `json:"memory_enabled"`
	MemoryAutoCapture        bool     `json:"memory_auto_capture"`
	MemoryContextTokens      *int     `json:"memory_context_tokens,omitempty" binding:"omitempty,min=0,max=100000"`
}

// InstructionStatus 是全局指令 reload 的只读状态，不包含正文。
type InstructionStatus struct {
	Version          int64      `json:"version"`
	Hash             string     `json:"hash,omitempty"`
	LoadedAt         *time.Time `json:"loaded_at,omitempty"`
	Generation       int64      `json:"generation"`
	LoadedGeneration int64      `json:"loaded_generation"`
	LastError        string     `json:"last_error,omitempty"`
}

// AgentsPathsReq 是全局指令路径的专用保存请求；路径列表不受固定 body 大小限制。
type AgentsPathsReq struct {
	Paths []string `json:"paths"`
}

type SystemInfoResp struct {
	ChannelsEnabled bool `json:"channels_enabled"`
	SystemInfoSaveReq
	InstructionStatus      *InstructionStatus `json:"instruction_status,omitempty"`
	MemoryPolicyEpoch      int64              `json:"memory_policy_epoch"`
	ModelSyncCatalogCount  int                `json:"model_sync_catalog_count"`
	ProviderCatalogCount   int                `json:"provider_catalog_count"`
	ModelSyncLastAttemptAt *time.Time         `json:"model_sync_last_attempt_at,omitempty"`
	ModelSyncLastSuccessAt *time.Time         `json:"model_sync_last_success_at,omitempty"`
	ModelSyncLastError     string             `json:"model_sync_last_error"`
}
