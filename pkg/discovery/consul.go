package discovery

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/registry"
	"github.com/hashicorp/consul/api"
)

// Config explicitly owns Consul connection settings. Address is host:port.
// The same API/HTTP client is used for registration and healthy-instance queries.
type Config struct {
	Address             string
	Scheme              string
	Token               string
	Datacenter          string
	Timeout             time.Duration
	HealthCheckInterval time.Duration
	HealthCheckURL      string // absolute URL of this instance readiness endpoint (/readyz)
}

type Client struct {
	api            *api.Client
	healthURL      string
	healthInterval time.Duration
	http           *http.Client
	timeout        time.Duration
	lifetime       context.Context // lifetime of this owned infrastructure client
	cancel         context.CancelFunc
}

var _ registry.Registrar = (*Client)(nil)
var _ registry.Discovery = (*Client)(nil)

func New(cfg Config) (*Client, error) {
	if _, _, err := net.SplitHostPort(cfg.Address); err != nil {
		return nil, fmt.Errorf("discovery: Consul address must be host:port: %w", err)
	}
	if cfg.Scheme != "http" && cfg.Scheme != "https" {
		return nil, errors.New("discovery: Consul scheme must be explicitly http or https")
	}
	if cfg.Timeout <= 0 || cfg.HealthCheckInterval < time.Second || cfg.HealthCheckInterval%time.Second != 0 {
		return nil, errors.New("discovery: positive timeout and whole-second health interval required")
	}
	if strings.ContainsAny(cfg.Token, "\r\n") {
		return nil, errors.New("discovery: invalid Consul token")
	}
	healthURL, err := url.Parse(cfg.HealthCheckURL)
	if err != nil || healthURL.Hostname() == "" || healthURL.User != nil || healthURL.Path != "/readyz" || healthURL.RawQuery != "" || healthURL.Fragment != "" || (healthURL.Scheme != "http" && healthURL.Scheme != "https") {
		return nil, errors.New("discovery: explicit HTTP(S) /readyz health URL required")
	}
	transport := &http.Transport{
		Proxy:             http.ProxyFromEnvironment,
		DialContext:       (&net.Dialer{Timeout: cfg.Timeout, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2: true,
		MaxIdleConns:      32, MaxIdleConnsPerHost: 16, MaxConnsPerHost: 32, IdleConnTimeout: 90 * time.Second,
		TLSHandshakeTimeout: cfg.Timeout, ResponseHeaderTimeout: cfg.Timeout,
	}
	httpClient := &http.Client{Transport: &tokenTransport{base: transport, token: cfg.Token}, Timeout: cfg.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	// The SDK otherwise reads ambient token files when Config.Token is empty.
	// This bootstrap value is never sent; tokenTransport installs exactly the
	// configured token on every request, including an explicitly empty token.
	apiClient, err := api.NewClient(&api.Config{
		Address: cfg.Address, Scheme: cfg.Scheme, Token: "gateapi-config-" + rand.Text(),
		Datacenter: cfg.Datacenter, HttpClient: httpClient, Transport: transport,
	})
	if err != nil {
		httpClient.CloseIdleConnections()
		return nil, fmt.Errorf("discovery: create Consul client: %w", err)
	}
	lifetime, cancel := context.WithCancel(context.Background())
	return &Client{
		api: apiClient, http: httpClient, timeout: cfg.Timeout, lifetime: lifetime, cancel: cancel,
		healthURL: cfg.HealthCheckURL, healthInterval: cfg.HealthCheckInterval,
	}, nil
}

type tokenTransport struct {
	base  *http.Transport
	token string
}

func (t *tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Del("X-Consul-Token")
	if t.token != "" {
		req.Header.Set("X-Consul-Token", t.token)
	}
	return t.base.RoundTrip(req)
}

func (t *tokenTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }

// Close cancels discovery watches and closes idle HTTP connections. Applications
// deregister first and close gRPC clients before closing the shared client.
func (c *Client) Close() error {
	c.cancel()
	c.http.CloseIdleConnections()
	return nil
}

func (c *Client) requestContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	stop := context.AfterFunc(c.lifetime, cancel)
	if c.lifetime.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

func (c *Client) Register(ctx context.Context, instance *registry.ServiceInstance) error {
	if instance == nil || instance.ID == "" || instance.Name == "" || len(instance.Endpoints) == 0 {
		return errors.New("discovery: instance ID, service name and endpoints are required")
	}
	addresses := make(map[string]api.ServiceAddress, len(instance.Endpoints))
	var host string
	var port int
	for _, endpoint := range instance.Endpoints {
		u, err := url.Parse(endpoint)
		if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
			(u.Scheme != "grpcs" && u.Scheme != "http" && u.Scheme != "https") {
			return errors.New("discovery: invalid endpoint or plaintext internal gRPC endpoint")
		}
		n, err := strconv.Atoi(u.Port())
		if err != nil || n < 1 || n > 65535 {
			return errors.New("discovery: invalid endpoint port")
		}
		if host == "" {
			host, port = u.Hostname(), n
		}
		addresses[u.Scheme] = api.ServiceAddress{Address: endpoint, Port: n}
	}
	registration := &api.AgentServiceRegistration{
		ID: instance.ID, Name: instance.Name, Address: host, Port: port,
		Meta: instance.Metadata, Tags: []string{"version=" + instance.Version}, TaggedAddresses: addresses,
		Check: &api.AgentServiceCheck{
			HTTP: c.healthURL, Method: http.MethodGet, Status: api.HealthCritical,
			Interval: c.healthInterval.String(), Timeout: c.timeout.String(),
		},
	}
	ctx, cancel := c.requestContext(ctx)
	defer cancel()
	return c.api.Agent().ServiceRegisterOpts(registration, api.ServiceRegisterOpts{ReplaceExistingChecks: true}.WithContext(ctx))
}

func (c *Client) Deregister(ctx context.Context, instance *registry.ServiceInstance) error {
	if instance == nil || instance.ID == "" {
		return errors.New("discovery: instance ID required")
	}
	ctx, cancel := c.requestContext(ctx)
	defer cancel()
	err := c.api.Agent().ServiceDeregisterOpts(instance.ID, new(api.QueryOptions).WithContext(ctx))
	var statusError api.StatusError
	if errors.As(err, &statusError) && statusError.Code == http.StatusNotFound {
		return nil
	}
	return err
}

func (c *Client) GetService(ctx context.Context, name string) ([]*registry.ServiceInstance, error) {
	instances, _, err := c.query(ctx, name, 0)
	return instances, err
}

func (c *Client) query(ctx context.Context, name string, index uint64) ([]*registry.ServiceInstance, uint64, error) {
	if name == "" {
		return nil, 0, errors.New("discovery: service name required")
	}
	ctx, cancel := c.requestContext(ctx)
	defer cancel()
	// Consul may add jitter to blocking waits; leave room inside the HTTP deadline.
	opts := (&api.QueryOptions{WaitIndex: index, WaitTime: c.timeout / 2}).WithContext(ctx)
	entries, meta, err := c.api.Health().Service(name, "", true, opts)
	if err != nil {
		return nil, 0, err
	}
	instances := make([]*registry.ServiceInstance, 0, len(entries))
	for _, entry := range entries {
		if entry == nil || entry.Service == nil || entry.Service.Service != name {
			continue
		}
		healthy := true
		for _, check := range entry.Checks {
			if check == nil || check.Status != api.HealthPassing {
				healthy = false
				break
			}
		}
		if !healthy {
			continue
		}
		service := entry.Service
		endpoints := make([]string, 0, len(service.TaggedAddresses))
		for _, address := range service.TaggedAddresses {
			u, err := url.Parse(address.Address)
			if err == nil && u.Host != "" && (u.Scheme == "grpcs" || u.Scheme == "https" || u.Scheme == "http") {
				endpoints = append(endpoints, address.Address)
			}
		}
		sort.Strings(endpoints)
		version := ""
		for _, tag := range service.Tags {
			if strings.HasPrefix(tag, "version=") {
				version = strings.TrimPrefix(tag, "version=")
				break
			}
		}
		instances = append(instances, &registry.ServiceInstance{
			ID: service.ID, Name: service.Service, Version: version,
			Metadata: service.Meta, Endpoints: endpoints,
		})
	}
	sort.Slice(instances, func(i, j int) bool { return instances[i].ID < instances[j].ID })
	return instances, meta.LastIndex, nil
}

// Watch owns no polling goroutine. Next uses Consul's blocking health query and
// returns empty sets too, allowing the resolver to withdraw all unhealthy peers.
func (c *Client) Watch(ctx context.Context, name string) (registry.Watcher, error) {
	if name == "" {
		return nil, errors.New("discovery: service name required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := c.lifetime.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.lifetime, cancel)
	return &watcher{client: c, name: name, ctx: ctx, cancel: cancel, stop: stop}, nil
}

type watcher struct {
	client *Client
	name   string
	ctx    context.Context // watcher lifetime, canceled by Stop or Client.Close
	cancel context.CancelFunc
	stop   func() bool
	index  uint64 // Next is serialized by its single resolver consumer
}

func (w *watcher) Next() ([]*registry.ServiceInstance, error) {
	instances, index, err := w.client.query(w.ctx, w.name, w.index)
	if err != nil {
		return nil, err
	}
	w.index = index
	// Consul returns at least index 1 for subsequent blocking queries, including
	// an empty catalog. Handle an unexpected zero without a tight request loop.
	if w.index == 0 {
		w.index = 1
	}
	return instances, nil
}

func (w *watcher) Stop() error { w.stop(); w.cancel(); return nil }
