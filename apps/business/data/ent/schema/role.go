package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/gucooing/gateapi/apps/business/data/ent/schema/mixins"
)

// 用户角色表
type Role struct {
	ent.Schema
}

func (Role) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.TimeMixin{},
		mixins.SoftDeleteMixin{},
	}
}

func (Role) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").
			Comment("角色名称"),

		// 正常 冻结
		field.Enum("status").
			Values("active", "frozen").
			Default("active").
			Comment("角色状态"),
	}
}

func (Role) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("name").
			Unique(),
	}
}

func (Role) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("users", User.Type).
			Comment("角色-用户绑定关系 一个角色可以属于多个用户"),
	}
}
