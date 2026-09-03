package service

import (
	"context"
	v1 "github.com/gucooing/gateapi/api/gen/admin"
	"github.com/gucooing/gateapi/apps/admin/biz"
	"github.com/gucooing/gateapi/pkg/errors"
	"github.com/gucooing/gateapi/pkg/utils"
)

type AuthService struct {
	v1.UnimplementedAuthServiceServer

	au *biz.AuthUsecase
}

func NewAuthService(au *biz.AuthUsecase) *AuthService {
	return &AuthService{
		au: au,
	}
}

func (a *AuthService) Login(ctx context.Context, req *v1.LoginRequest) (*v1.LoginResponse, error) {
	// ip := utils.ClientIPFromContext(ctx)
	user, err := a.au.GetUserInfo(ctx, nil, &req.Username, nil)
	if err != nil {
		return nil, err
	}
	if !utils.CheckPassword(req.Password, user.PasswordHash) {
		return nil, errors.ErrInvalidCredentials
	}

	return nil, nil
}
