package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// User holds the account-service user schema.
//
// Runtime concurrency and RPM counters, wallet balance, sessions and email
// verification codes deliberately live outside this table. This schema stores
// only the durable identity and limit configuration defined by the account
// contract.
type User struct {
	ent.Schema
}

func (User) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").
			Immutable().
			Annotations(entsql.Annotation{Incremental: boolPtr(true)}),
		field.String("username").NotEmpty(),
		field.String("email").NotEmpty(),
		field.String("password_hash").Optional().Nillable(),
		field.Enum("status").
			Values("pending_activation", "active", "banned"),
		field.Int("concurrency_limit").NonNegative(),
		field.Int("rpm_limit").NonNegative(),
		field.String("invite_code").NotEmpty(),
		field.Int64("inviter_id").Optional().Nillable(),
		field.Time("created_at"),
		field.Time("updated_at"),
	}
}

func (User) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("inviter", User.Type).
			Unique().
			Field("inviter_id").
			Annotations(entsql.OnDelete(entsql.Restrict)),
		edge.From("invitees", User.Type).
			Ref("inviter"),
	}
}

func (User) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("username").Unique().StorageKey("users_username_uq"),
		index.Fields("invite_code").Unique().StorageKey("users_invite_code_uq"),
	}
}

func (User) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "users",
			Checks: map[string]string{
				"users_inviter_not_self":    "(inviter_id IS NULL OR inviter_id <> id)",
				"users_password_nonempty":   "(password_hash IS NULL OR password_hash <> '')",
				"users_active_has_password": "(status <> 'active' OR password_hash IS NOT NULL)",
			},
		},
	}
}

func boolPtr(value bool) *bool { return &value }
