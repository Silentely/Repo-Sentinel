package schema

import (
	"encoding/json"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type ForkSyncRunItem struct {
	ent.Schema
}

func (ForkSyncRunItem) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("run_id").Immutable(),
		field.Int64("github_repo_id").Positive().Immutable(),
		field.String("mapping_id").Default("").Immutable(),
		field.String("mapping_version").Default("").Immutable(),
		field.String("source_branch").Default(""),
		field.String("target_branch").Default(""),
		field.String("repository").Default(""),
		field.String("parent_full_name").Default(""),
		field.String("strategy").Default(""),
		field.String("status").Default(""),
		field.String("error_code").Default(""),
		field.String("error_message").Default(""),
		field.String("fork_sha").Default(""),
		field.String("upstream_sha").Default(""),
		field.String("after_sha").Default(""),
		field.String("pr_url").Default(""),
		field.Int("attempts").Default(0),
		field.JSON("attempt_history", json.RawMessage{}).Optional(),
		field.Int("ahead").Default(0),
		field.Int("behind").Default(0),
		field.Int("pr_number").Default(0),
		field.Time("started_at").Optional().Nillable(),
		field.Time("finished_at").Optional().Nillable(),
		field.Time("created_at").Immutable(),
		field.Time("updated_at"),
	}
}

func (ForkSyncRunItem) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("run_id", "github_repo_id", "mapping_id").Unique().StorageKey("fork_sync_run_items_run_repo_mapping"),
		index.Fields("mapping_id").StorageKey("fork_sync_run_items_mapping_id"),
		index.Fields("run_id", "status").StorageKey("fork_sync_run_items_run_id_status"),
	}
}

func (ForkSyncRunItem) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "fork_sync_run_items"}}
}

func (ForkSyncRunItem) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("run", ForkSyncRun.Type).
			Ref("items").
			Field("run_id").
			Unique().
			Required().
			Immutable(),
	}
}
