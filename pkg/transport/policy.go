package transport

import (
	"context"
	"errors"
	"strings"

	"github.com/gucooing/gateapi/pkg/identity"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// RPCPolicy maps complete /package.Service/Method names to caller service DNS
// identities. No wildcard, prefix match, health-check exception or default allow.
type RPCPolicy map[string][]string

type rpcAuthorizer struct {
	allowed     map[string]map[string]struct{}
	credentials *identity.Credentials
}

func newAuthorizer(policy RPCPolicy, credentials *identity.Credentials) (*rpcAuthorizer, error) {
	if credentials == nil {
		return nil, errors.New("transport: internal identity credentials are required")
	}
	a := &rpcAuthorizer{allowed: make(map[string]map[string]struct{}, len(policy)), credentials: credentials}
	for method, callers := range policy {
		parts := strings.Split(method, "/")
		if len(parts) != 3 || parts[0] != "" || !rpcIdentifier(parts[1], true) || !rpcIdentifier(parts[2], false) {
			return nil, errors.New("transport: policy requires exact /package.Service/Method names")
		}
		entries := make(map[string]struct{}, len(callers))
		for _, caller := range callers {
			if err := identity.ValidateServiceDNS(caller); err != nil {
				return nil, err
			}
			entries[caller] = struct{}{}
		}
		a.allowed[method] = entries
	}
	return a, nil
}

func rpcIdentifier(name string, dots bool) bool {
	if name == "" {
		return false
	}
	for i, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' ||
			(i > 0 && c >= '0' && c <= '9') || (dots && i > 0 && c == '.') {
			continue
		}
		return false
	}
	return !strings.HasSuffix(name, ".") && !strings.Contains(name, "..")
}

func (a *rpcAuthorizer) authenticate(ctx context.Context, method string) (context.Context, error) {
	caller, err := PeerService(ctx)
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, "verified mTLS service required")
	}
	if _, ok := a.allowed[method][caller]; !ok {
		return nil, status.Error(codes.PermissionDenied, "service is not allowed to call this RPC")
	}
	md, _ := metadata.FromIncomingContext(ctx)
	tokens := md.Get(identity.CredentialHeader)
	if len(tokens) != 1 {
		return nil, status.Error(codes.Unauthenticated, "one internal identity credential required")
	}
	subject, err := a.credentials.Verify(tokens[0], caller)
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, "invalid internal identity credential")
	}
	md = sanitizedMetadata(md)
	md.Set(identity.RequestIDHeader, subject.RequestID)
	ctx = metadata.NewIncomingContext(ctx, md)
	return identity.WithSubject(ctx, subject), nil
}

func (a *rpcAuthorizer) unary(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	ctx, err := a.authenticate(ctx, info.FullMethod)
	if err != nil {
		return nil, err
	}
	return next(ctx, req)
}

func (a *rpcAuthorizer) stream(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	ctx, err := a.authenticate(stream.Context(), info.FullMethod)
	if err != nil {
		return err
	}
	return next(srv, &serverStream{ServerStream: stream, ctx: ctx})
}

type serverStream struct {
	grpc.ServerStream
	ctx context.Context // the lifetime and metadata of this RPC stream
}

func (s *serverStream) Context() context.Context { return s.ctx }

func sanitizedMetadata(md metadata.MD) metadata.MD {
	out := md.Copy()
	for key := range out {
		switch strings.ToLower(key) {
		case "authorization", "proxy-authorization", "cookie", "x-api-key":
			delete(out, key)
		default:
			if identity.IsInternalHeader(key) {
				delete(out, key)
			}
		}
	}
	return out
}
