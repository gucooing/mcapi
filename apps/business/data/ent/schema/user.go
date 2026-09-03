package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"github.com/gucooing/gateapi/apps/business/data/ent/schema/mixins"
)

// 用户表
type User struct {
	ent.Schema
}

func (User) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.TimeMixin{},
		mixins.SoftDeleteMixin{},
	}
}

func (User) Fields() []ent.Field {
	return []ent.Field{
		field.String("username").
			MaxLen(100).
			Default("").
			Comment("用户名"),

		field.String("email").
			MaxLen(255).
			NotEmpty().
			Comment("邮箱"),

		field.String("password_hash").
			MaxLen(255).
			NotEmpty().
			Comment("密码"),

		// 注册 管理员添加 迁移
		field.Enum("source").
			Values("register", "admin", "migrate").
			Default("register").
			Comment("账号来源"),

		// 待激活 正常 冻结 封禁‘
		field.Enum("status").
			Values("pending", "active", "frozen", "banned").
			Default("pending").
			Comment("账号状态"),

		field.Time("last_login_at").
			Optional().
			Nillable().
			Comment("最后登录时间"),

		field.String("last_login_ip").
			Optional().
			Nillable().
			Comment("最后登录IP"),

		field.Int("role_id").
			Optional().
			Nillable().
			Comment("角色ID"),
	}
}

func (User) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("role", Role.Type).
			Ref("users").
			Field("role_id").
			Unique().
			Comment("用户-角色绑定关系 用户如果有角色就只能拥有一个角色"),
	}
}
