package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type KaguyaChannelBinding struct{ ent.Schema }

func (KaguyaChannelBinding) Mixin() []ent.Mixin { return chatHistoryMixins() }
func (KaguyaChannelBinding) Annotations() []schema.Annotation {
	return chatHistoryAnnotations("kaguya_channel_binding", "消息渠道绑定")
}
func (KaguyaChannelBinding) Fields() []ent.Field {
	return []ent.Field{
		field.String("kind").NotEmpty(), field.String("account_hint"), field.String("model_record_id").NotEmpty(),
		field.String("conversation_id").Default(""), field.Bool("auto_connect").Default(true), field.Bool("manual_pause").Default(false),
		field.Bool("auth_expired").Default(false), field.String("last_error_code").Default(""),
		field.Int64("credential_revision").Default(1), field.Int64("generation").Default(0),
		field.Int64("revision").Default(1), field.Int64("session_revision").Default(1), field.Int64("next_ordinal").Default(0),
	}
}
func (KaguyaChannelBinding) Indexes() []ent.Index { return []ent.Index{index.Fields("kind")} }

type KaguyaChannelExchange struct{ ent.Schema }

func (KaguyaChannelExchange) Mixin() []ent.Mixin { return chatHistoryMixins() }
func (KaguyaChannelExchange) Annotations() []schema.Annotation {
	return chatHistoryAnnotations("kaguya_channel_exchange", "渠道收发记录")
}
func (KaguyaChannelExchange) Fields() []ent.Field {
	return []ent.Field{
		field.String("binding_id"), field.String("external_id").Sensitive(), field.String("peer_key"), field.Int64("ordinal"),
		field.Int64("generation"), field.Int64("credential_revision"), field.Int64("session_revision"),
		field.String("model_record_id"), field.String("conversation_id").Default(""), field.String("turn_id").Optional().Unique(),
		field.Text("input_enc").Default("").Sensitive(), field.Text("output_enc").Default("").Sensitive(), field.String("client_id").Optional().Unique(),
		field.String("status").Default("accepted"), field.Int("attempts").Default(0), field.String("reason_code").Default(""),
		field.Time("received_at"), field.Time("expires_at"), field.Time("sent_at").Optional().Nillable(),
	}
}
func (KaguyaChannelExchange) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("binding_id", "peer_key", "external_id").Unique(), index.Fields("binding_id", "ordinal").Unique(),
		index.Fields("binding_id", "status", "ordinal"),
	}
}

type KaguyaWechatBinding struct{ ent.Schema }

func (KaguyaWechatBinding) Mixin() []ent.Mixin { return chatHistoryMixins() }
func (KaguyaWechatBinding) Annotations() []schema.Annotation {
	return chatHistoryAnnotations("kaguya_wechat_binding", "微信授权")
}
func (KaguyaWechatBinding) Fields() []ent.Field {
	return []ent.Field{
		field.String("binding_id").Unique(), field.Int("slot").Unique(), field.String("bot_id").Sensitive(), field.String("owner_id").Sensitive(),
		field.Text("bot_token_enc").Sensitive(), field.String("base_url"), field.Text("cursor_enc").Default("").Sensitive(),
		field.Int64("cursor_version").Default(0), field.Time("last_poll_at").Optional().Nillable(), field.Time("authorized_at"),
	}
}

type KaguyaWechatReply struct{ ent.Schema }

func (KaguyaWechatReply) Mixin() []ent.Mixin { return chatHistoryMixins() }
func (KaguyaWechatReply) Annotations() []schema.Annotation {
	return chatHistoryAnnotations("kaguya_wechat_reply", "微信单条回复凭据")
}
func (KaguyaWechatReply) Fields() []ent.Field {
	return []ent.Field{
		field.String("exchange_id").Unique(), field.Text("context_token_enc").Sensitive(),
	}
}
