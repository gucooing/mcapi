package mixins

import (
	"context"
	"entgo.io/ent/dialect/sql"
	"fmt"
	"github.com/gucooing/gateapi/apps/business/data/ent/intercept"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"
)

type TimeMixin struct {
	mixin.Schema
}

func (TimeMixin) Fields() []ent.Field {
	return []ent.Field{
		field.Time("create_time").
			Default(time.Now).
			Immutable().
			Comment("创建时间"),

		field.Time("update_time").
			Default(time.Now).
			UpdateDefault(time.Now).
			Comment("更新时间"),
	}
}

type SoftDeleteMixin struct {
	mixin.Schema
}

func (SoftDeleteMixin) Fields() []ent.Field {
	return []ent.Field{
		field.Time("deleted_at").
			Optional().
			Nillable().
			Comment("删除时间"),
	}
}

type softDeleteContextKey struct{}

// SkipSoftDelete 禁用软删除逻辑
func SkipSoftDelete(ctx context.Context) context.Context {
	return context.WithValue(ctx, softDeleteContextKey{}, true)
}

func isSkipSoftDelete(ctx context.Context) bool {
	v, _ := ctx.Value(softDeleteContextKey{}).(bool)
	return v
}

// 查询自动过滤 deleted_at IS NULL
func (SoftDeleteMixin) Interceptors() []ent.Interceptor {
	return []ent.Interceptor{
		intercept.TraverseFunc(
			func(ctx context.Context, q intercept.Query) error {
				if isSkipSoftDelete(ctx) {
					return nil
				}
				if w, ok := q.(interface {
					WhereP(...func(*sql.Selector))
				}); ok {
					w.WhereP(
						sql.FieldIsNull("deleted_at"),
					)
				}
				return nil
			},
		),
	}
}

// 删除转换成更新
func (SoftDeleteMixin) Hooks() []ent.Hook {
	return []ent.Hook{
		func(next ent.Mutator) ent.Mutator {
			return ent.MutateFunc(
				func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
					if m.Op() != ent.OpDelete && m.Op() != ent.OpDeleteOne {
						return next.Mutate(ctx, m)
					}
					if isSkipSoftDelete(ctx) {
						return next.Mutate(ctx, m)
					}
					mutation, ok := m.(interface {
						SetOp(ent.Op)
						SetDeletedAt(time.Time)
						WhereP(...func(*sql.Selector))
					})
					if !ok {
						return nil, fmt.Errorf("soft delete unsupported mutation %T", m)
					}
					// 防止重复删除
					mutation.WhereP(
						sql.FieldIsNull("deleted_at"),
					)
					// DELETE -> UPDATE
					mutation.SetOp(ent.OpUpdate)
					// 设置删除时间
					mutation.SetDeletedAt(func() time.Time { return time.Now() }())
					return next.Mutate(ctx, m)
				},
			)
		},
	}
}
