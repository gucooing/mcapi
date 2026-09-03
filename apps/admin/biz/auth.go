package biz

import (
	"context"
	v1 "github.com/gucooing/gateapi/api/gen/admin"
	businessV1 "github.com/gucooing/gateapi/api/gen/business"
	"github.com/gucooing/gateapi/pkg/errors"
	"github.com/gucooing/gateapi/pkg/grpc"
	"github.com/gucooing/gateapi/pkg/utils"
)

type AuthRepo interface {
}

type AuthUsecase struct {
	ar AuthRepo
	bu *grpc.BusinessClient
}

func NewAuthUsecase(ar AuthRepo, bu *grpc.BusinessClient) *AuthUsecase {
	return &AuthUsecase{
		ar: ar,
		bu: bu,
	}
}

func (a *AuthUsecase) GetUserInfo(ctx context.Context, userID *int64, username, email *string) (*businessV1.GetUserInfoResponse, error) {
	resp, err := a.bu.User.GetUserInfo(ctx, &businessV1.GetUserInfoRequest{
		UserId:   userID,
		Username: username,
		Email:    email,
	})
	if err != nil {
		return nil, errors.ErrSystem
	}
	return resp, nil
}

func (a *AuthUsecase) GenerateTokenPair(ctx context.Context, user *businessV1.GetUserInfoResponse) (*v1.LoginResponse, error) {
	sessionID := utils.GenerateRandomString(16)

}
