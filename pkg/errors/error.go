package errors

import (
	"github.com/go-kratos/kratos/v3/errors"
)

var (
	ErrSystem             = errors.BadRequest("ErrSystem ", "内部服务错误")
	ErrInvalidCredentials = errors.BadRequest("ErrInvalidCredentials", "登录凭据无效")
)
