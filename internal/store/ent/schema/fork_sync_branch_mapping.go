package schema

import (
	"encoding/json"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type ForkSyncBranchMapping struct{ ent.Schema }

func (ForkSyncBranchMapping) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.Int64("installation_id"),
		field.Int64("github_repo_id"),
		field.String("source_branch"),
		field.String("target_branch"),
		field.Bool("enabled").Default(true),
		field.String("strategy").Default(""),
		field.Int("period_minutes").Default(0),
		field.String("config_version"),
		field.JSON("last_result", json.RawMessage{}).Optional(),
		field.Time("last_synced_at").Optional().Nillable(),
		field.Time("created_at"),
		field.Time("updated_at"),
	}
}

func (ForkSyncBranchMapping) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("github_repo_id", "source_branch", "target_branch").Unique().StorageKey("fork_sync_branch_mappings_pair"),
		index.Fields("github_repo_id", "target_branch").Unique().StorageKey("fork_sync_branch_mappings_enabled_target").Annotations(entsql.IndexWhere("enabled")),
	}
}

func (ForkSyncBranchMapping) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "fork_sync_branch_mappings"}}
}
