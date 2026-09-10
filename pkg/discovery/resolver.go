package discovery

import (
	"context"
	"errors"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/registry"
	"google.golang.org/grpc/resolver"
)

// NewResolverBuilder is scoped to one gRPC client, without global registration.
// Only grpcs endpoints are consumed; the transport pins the configured TLS DNS.
func NewResolverBuilder(d registry.Discovery) resolver.Builder { return &builder{discovery: d} }

type builder struct{ discovery registry.Discovery }

func (*builder) Scheme() string { return "discovery" }

func (b *builder) Build(target resolver.Target, cc resolver.ClientConn, _ resolver.BuildOptions) (resolver.Resolver, error) {
	if b.discovery == nil {
		return nil, errors.New("discovery: discovery client required")
	}
	name := strings.TrimPrefix(target.URL.Path, "/")
	if name == "" || target.URL.Host != "" {
		return nil, errors.New("discovery: use discovery:///service-name")
	}
	ctx, cancel := context.WithCancel(context.Background())
	watcher, err := b.discovery.Watch(ctx, name)
	if err != nil {
		cancel()
		return nil, err
	}
	r := &serviceResolver{cc: cc, watcher: watcher, name: name, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	go r.watch()
	return r, nil
}

type serviceResolver struct {
	cc      resolver.ClientConn
	watcher registry.Watcher
	name    string
	ctx     context.Context // resolver lifetime, owned by grpc.ClientConn
	cancel  context.CancelFunc
	done    chan struct{}
}

func (r *serviceResolver) watch() {
	defer close(r.done)
	for r.ctx.Err() == nil {
		instances, err := r.watcher.Next()
		if r.ctx.Err() != nil {
			return
		}
		if err != nil {
			// Do not continue routing to stale health data after query failure.
			_ = r.cc.UpdateState(resolver.State{})
			r.cc.ReportError(err)
			timer := time.NewTimer(time.Second)
			select {
			case <-r.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		seen := make(map[string]struct{})
		var addresses []resolver.Address
		for _, instance := range instances {
			if instance == nil || instance.Name != r.name {
				continue
			}
			for _, endpoint := range instance.Endpoints {
				address, ok := secureAddress(endpoint)
				if !ok {
					continue
				}
				if _, exists := seen[address]; !exists {
					seen[address] = struct{}{}
					// Never set ServerName from a Consul registration.
					addresses = append(addresses, resolver.Address{Addr: address})
				}
				break // one transport endpoint per healthy service instance
			}
		}
		sort.Slice(addresses, func(i, j int) bool { return addresses[i].Addr < addresses[j].Addr })
		// An empty state intentionally withdraws the previous healthy addresses.
		if err := r.cc.UpdateState(resolver.State{Addresses: addresses}); err != nil {
			r.cc.ReportError(err)
		}
	}
}

func secureAddress(endpoint string) (string, bool) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "grpcs" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return "", false
	}
	host, port, err := net.SplitHostPort(u.Host)
	n, portErr := strconv.Atoi(port)
	return u.Host, err == nil && host != "" && portErr == nil && n > 0 && n <= 65535
}

func (r *serviceResolver) ResolveNow(resolver.ResolveNowOptions) {}

func (r *serviceResolver) Close() {
	r.cancel()
	_ = r.watcher.Stop()
	<-r.done
}
