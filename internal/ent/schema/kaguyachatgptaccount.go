package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"github.com/lyonmu/kaguya/pkg"
)

// ID 与所属提供商的本地 ID 一致，每个注册独占一个提供商。
type KaguyaChatGPTAccount struct{ ent.Schema }

func (KaguyaChatGPTAccount) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.String("client_id").NotEmpty().Unique().Immutable(),
		field.String("subject").NotEmpty().Immutable(),
		field.String("email").Optional(),
		field.String("status").NotEmpty(),
		field.String("scope").Optional(),
		field.String("credentials_enc").Sensitive().Optional(),
		field.Time("expires_at").Optional(),
		field.Int64("revision").Default(1),
	}
}
func (KaguyaChatGPTAccount) Mixin() []ent.Mixin { return []ent.Mixin{pkg.TimeMixin{}} }
func (KaguyaChatGPTAccount) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "kaguya_chatgpt_account"}}
}
