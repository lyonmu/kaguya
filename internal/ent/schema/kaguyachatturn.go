package schema

import (
	"charm.land/fantasy"
	"entgo.io/ent"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	dtochat "github.com/lyonmu/kaguya/internal/dto/chat"
	dtomemory "github.com/lyonmu/kaguya/internal/dto/memory"
)

// KaguyaChatTurn 一次问答；状态区分进行中、已提交与中断/失败的轮次。
type KaguyaChatTurn struct{ ent.Schema }

func (KaguyaChatTurn) Fields() []ent.Field {
	return []ent.Field{
		field.String("channel_delivery").Default(""), field.String("conversation_id").MaxLen(64).NotEmpty(),
		field.Int64("turn_index").Positive(),
		field.Text("user_content"),
		field.String("provider_id"), field.String("provider_name"),
		field.String("model_id"), field.String("model_name"), field.String("api_protocol"),
		field.Enum("status").Values("running", "completed", "interrupted", "canceled", "failed").Default("completed").
			Comment("running 生成中；completed 完整提交；interrupted 断联/超时；canceled 用户主动停止；failed 生成失败；旧记录默认 completed"),
		field.Time("started_at"), field.Time("finished_at"),
		field.Int64("duration_ms").NonNegative(), field.Int64("tool_calls").NonNegative(),
		field.String("finish_reason"),
		field.Int64("input_tokens").NonNegative(), field.Int64("output_tokens").NonNegative(),
		field.Int64("total_tokens").NonNegative(), field.Int64("cached_tokens").NonNegative(),
		field.Int64("reasoning_tokens").NonNegative(),
		field.Int64("cache_creation_tokens").Default(0).NonNegative().Comment("本轮缓存写入 token；旧记录0仅作兼容，不能反推历史真实用量"),
		field.JSON("preparation_usage", &dtochat.TurnPreparationUsage{}).Optional().Comment("摘要调用已知与未知用量审计；不重复加入成功轮总量"),
		field.Int64("context_tokens").Optional().Nillable().NonNegative().Comment("最后一次模型调用输入（含缓存）及输出，用于估算整段上下文；旧记录未知"),
		field.Int("context_window").Default(0).NonNegative().Comment("本轮模型 token_context_window 快照，0 表示未知"),
		field.Int("context_fingerprint_version").Default(0).NonNegative().Comment("0 表示旧记录无完整指纹，不复用实际上下文基线"),
		field.String("context_fingerprint").Optional().Nillable().Comment("执行模型、系统指令与工具等非秘密配置的完整上下文指纹"),
		// 不使用展示块重建上下文：工具消息、推理签名和 provider metadata 必须无损保留。
		field.JSON("context_messages", []fantasy.Message{}).Optional().Comment("发生压缩后的完整续聊快照；原始 messages 始终保留"),
		field.Int("compaction_count").Default(0).NonNegative(),
		field.JSON("memory_refs", dtomemory.TurnMemorySelection{}).Optional().Comment("本轮自动召回选择的页面版本与检索器版本；不复制正文，失败轮次为空"),
		field.Enum("permission_mode").Values("full_approval", "auto_approval", "full_access").Default("full_access").Comment("本轮实际使用的权限模式；旧记录按兼容默认，不代表过去审批过"),
		field.String("global_instruction_hash").Optional().Nillable().Comment("本轮动态全局指令内容哈希；只用于排障，不是全文归档"),
		field.Int64("global_instruction_version").Optional().Nillable().NonNegative().Comment("本轮全局指令版本；进程内单调递增，跨重启只保证哈希可比"),
		field.JSON("skill_selections", []dtochat.SkillSelection{}).Optional().Comment("本轮显式加载的 Skill 标识与版本"),
		field.JSON("reference_summary", dtochat.TurnReferenceSummary{}).Optional().Comment("本轮引用选择与包含范围摘要；不保存第二份正文"),
		field.JSON("messages", []fantasy.Message{}).Comment("仅本轮用户/模型/工具上下文，不含历史前缀；不直接返回前端"),
	}
}
func (KaguyaChatTurn) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("conversation", KaguyaConversation.Type).Ref("turns").Field("conversation_id").Unique().Required(),
		edge.To("blocks", KaguyaChatBlock.Type),
	}
}
func (KaguyaChatTurn) Mixin() []ent.Mixin { return chatHistoryMixins() }
func (KaguyaChatTurn) Indexes() []ent.Index {
	return []ent.Index{index.Fields("conversation_id", "turn_index").Unique(), index.Fields("finished_at")}
}
func (KaguyaChatTurn) Annotations() []schema.Annotation {
	return chatHistoryAnnotations("kaguya_chat_turn", "已完整提交的问答及累计用量")
}
