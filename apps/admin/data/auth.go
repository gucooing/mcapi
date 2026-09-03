package data

import (
	"context"
	"github.com/gucooing/gateapi/apps/admin/biz"
)

type authRepo struct {
	data *Data
}

func NewAuthRepo(data *Data) biz.AuthRepo {
	return &authRepo{
		data: data,
	}
}

func (a *authRepo) StoreRefreshToken(ctx context.Context) {}
