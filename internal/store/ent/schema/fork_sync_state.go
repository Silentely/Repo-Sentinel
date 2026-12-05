package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type ForkSyncState struct {
	ent.Schema
}

func (ForkSyncState) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").StorageKey("github_repo_id").Positive().Immutable(),
		field.Int64("installation_id"),
		field.Int64("parent_repo_id").Default(0),
		field.Int64("source_repo_id").Default(0),
		field.String("full_name").Default(""),
		field.String("default_branch").Default(""),
		field.String("parent_full_name").Default(""),
		field.String("parent_default_branch").Default(""),
		field.String("source_full_name").Default(""),
		field.String("source_default_branch").Default(""),
		field.String("visibility").Default(""),
		field.String("status").Default(""),
		field.String("error_code").Default(""),
		field.String("error_message").Default(""),
		field.String("fork_sha").Default(""),
		field.String("upstream_sha").Default(""),
		field.Bool("archived").Default(false),
		field.Bool("disabled").Default(false),
		field.Bool("authorized").Default(false),
		field.Bool("contents_read").Default(false),
		field.Bool("contents_write").Default(false),
		field.Bool("pull_requests_read").Default(false),
		field.Bool("pull_requests_write").Default(false),
		field.Bool("workflows_read").Default(false),
		field.Bool("workflows_write").Default(false),
		field.Int("ahead").Default(0),
		field.Int("behind").Default(0),
		field.Int("pr_number").Default(0),
		field.String("pr_url").Default(""),
		field.Time("last_checked_at").Optional().Nillable(),
		field.Time("last_synced_at").Optional().Nillable(),
		field.Time("updated_at"),
	}
}

func (ForkSyncState) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("installation_id").StorageKey("fork_sync_states_installation_id"),
		index.Fields("status", "id").StorageKey("fork_sync_states_status_id"),
	}
}

func (ForkSyncState) Annotations() []schema.Annotation {
	incremental := false
	return []schema.Annotation{entsql.Annotation{Table: "fork_sync_states", Incremental: &incremental}}
}
