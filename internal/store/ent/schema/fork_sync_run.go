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

type ForkSyncRun struct {
	ent.Schema
}

func (ForkSyncRun) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.JSON("config", json.RawMessage{}),
		field.String("trigger").Default(""),
		field.String("mode").Default(""),
		field.String("status").Default(""),
		field.String("requested_by").Default(""),
		field.String("claim_token").Default(""),
		field.Time("started_at").Optional().Nillable(),
		field.Time("finished_at").Optional().Nillable(),
		field.Time("cancel_requested_at").Optional().Nillable(),
		field.Time("created_at").Immutable(),
		field.Time("updated_at"),
	}
}

func (ForkSyncRun) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("status", "created_at").StorageKey("fork_sync_runs_status_created_at"),
		index.Fields("finished_at").StorageKey("fork_sync_runs_finished_at"),
		index.Fields("status").Unique().Annotations(entsql.IndexWhere("status = 'running'")).StorageKey("fork_sync_runs_single_running"),
	}
}

func (ForkSyncRun) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "fork_sync_runs"}}
}

func (ForkSyncRun) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("items", ForkSyncRunItem.Type).Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}
