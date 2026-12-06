package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ModuleCapabilityPolicy 保存按稳定 GitHub Account ID（及可选仓库覆盖）键控的模块能力策略。
type ModuleCapabilityPolicy struct {
	ent.Schema
}

func (ModuleCapabilityPolicy) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.Int64("account_id"),
		field.String("repository_id").Default(""),
		field.String("module"),
		field.Bool("enabled").Default(true),
		field.Bool("auto_enabled").Default(true),
		field.Bool("manual_read_enabled").Default(true),
		field.Bool("write_enabled").Default(false),
		field.String("updated_by").Default(""),
		field.Time("created_at").Immutable(),
		field.Time("updated_at"),
	}
}

func (ModuleCapabilityPolicy) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("account_id", "repository_id", "module").Unique(),
		index.Fields("account_id", "module"),
	}
}

// Annotations 固定物理表名，与 Atlas 迁移保持一致。
func (ModuleCapabilityPolicy) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "module_capability_policies"},
	}
}
