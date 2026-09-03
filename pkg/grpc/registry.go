package grpc

import (
	"context"
	"github.com/go-kratos/kratos/v3/registry"
	kratosGrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	businessV1 "github.com/gucooing/gateapi/api/gen/business"
	"google.golang.org/grpc"
)

func NewGrpcClientConn(discovery registry.Discovery, endpoint string) (*grpc.ClientConn, error) {
	conn, err := kratosGrpc.NewClient(
		context.Background(),
		kratosGrpc.WithEndpoint(endpoint),
		kratosGrpc.WithDiscovery(
			discovery,
		),
	)
	return conn, err
}

type BusinessClient struct {
	User businessV1.UserServiceClient
}

func NewBusinessGrpcClient(discovery registry.Discovery) (*BusinessClient, error) {
	conn, err := NewGrpcClientConn(discovery, "discovery:///gateapi:business")
	if err != nil {
		return nil, err
	}
	c := &BusinessClient{
		User: businessV1.NewUserServiceClient(conn),
	}
	return c, nil
}
