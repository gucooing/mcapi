package conf

import (
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/gucooing/gateapi/pkg/discovery"
	"github.com/gucooing/gateapi/pkg/identity"
	"github.com/gucooing/gateapi/pkg/messaging"
	"github.com/gucooing/gateapi/pkg/observability"
	"github.com/gucooing/gateapi/pkg/storage"
	"github.com/gucooing/gateapi/pkg/transport"
)

// DiscoveryConfig maps this application's deployment contract to the shared client.
func (c *Discovery) DiscoveryConfig(healthURL string) discovery.Config {
	return discovery.Config{
		Address: c.GetAddress(), Scheme: c.GetScheme(), Token: c.GetToken(), HealthCheckURL: healthURL,
		Datacenter: c.GetDatacenter(), Timeout: c.GetTimeout().AsDuration(),
		HealthCheckInterval: c.GetHealthCheckInterval().AsDuration(),
	}
}

func (c *Security) TLSConfig() transport.TLSConfig {
	t := c.GetTls()
	return transport.TLSConfig{CertFile: t.GetCertFile(), KeyFile: t.GetKeyFile(), CAFile: t.GetCaFile(), ServiceDNS: t.GetServiceDns()}
}

func NewCredentials(c *Security) (*identity.Credentials, error) {
	i := c.GetIdentity()
	return identity.LoadCredentials(identity.FileConfig{
		Service: c.GetTls().GetServiceDns(), SigningKeyFile: i.GetSigningKeyFile(),
		VerificationKeyFiles: i.GetVerificationKeyFiles(), TTL: i.GetTtl().AsDuration(),
	})
}

func (c *Server) GRPCConfig(security *Security) transport.ServerConfig {
	g := c.GetGrpc()
	policy := make(transport.RPCPolicy, len(g.GetMethods()))
	for method, callers := range g.GetMethods() {
		policy[method] = callers.GetServices()
	}
	return transport.ServerConfig{
		Address: g.GetAddr(), Timeout: g.GetTimeout().AsDuration(),
		TLS: security.TLSConfig(), Policy: policy,
	}
}

func (c *Data) PostgresConfig() *storage.PostgresConfig {
	p := c.GetPostgres()
	return &storage.PostgresConfig{
		DSN: p.GetDsn(), MaxOpenConns: int(p.GetMaxOpenConns()), MaxIdleConns: int(p.GetMaxIdleConns()),
		ConnMaxIdleTime: p.GetConnMaxIdleTime().AsDuration(), ConnMaxLifetime: p.GetConnMaxLifetime().AsDuration(),
		PingTimeout: p.GetPingTimeout().AsDuration(),
	}
}

func (c *Data) RedisConfig() *storage.RedisConfig {
	r := c.GetRedis()
	cfg := &storage.RedisConfig{
		Addr: r.GetAddr(), Username: r.GetUsername(), Password: r.GetPassword(), DB: int(r.GetDb()),
		PoolSize: int(r.GetPoolSize()), MinIdleConns: int(r.GetMinIdleConns()),
		DialTimeout: r.GetDialTimeout().AsDuration(), ReadTimeout: r.GetReadTimeout().AsDuration(),
		WriteTimeout: r.GetWriteTimeout().AsDuration(), PoolTimeout: r.GetPoolTimeout().AsDuration(),
		ConnMaxIdleTime: r.GetConnMaxIdleTime().AsDuration(), ConnMaxLifetime: r.GetConnMaxLifetime().AsDuration(),
		PingTimeout: r.GetPingTimeout().AsDuration(),
	}
	if r.GetTlsEnabled() {
		cfg.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: r.GetTlsServerName()}
	}
	return cfg
}

func (c *Data) NATSConfig(name string) (*messaging.Config, error) {
	n := c.GetNats()
	// Every service uses its own credential file and server-enforced subject ACLs.
	if n.GetCredentialsFile() == "" {
		return nil, errors.New("scheduler: NATS credentials file is required")
	}
	return &messaging.Config{
		URLs: n.GetServers(), Name: name, CredentialsFile: n.GetCredentialsFile(),
		ConnectTimeout: n.GetConnectTimeout().AsDuration(), DrainTimeout: n.GetDrainTimeout().AsDuration(),
		ReconnectWait: n.GetReconnectWait().AsDuration(), MaxReconnects: int(n.GetMaxReconnects()),
		ReconnectBufferSize: int(n.GetReconnectBufferSize()),
	}, nil
}

func (c *Observability) TracingConfig() observability.Config {
	return observability.Config{
		Enabled: c.GetTracingEnabled(), Endpoint: c.GetOtlpEndpoint(), Insecure: c.GetOtlpInsecure(),
		SampleRatio: c.GetTraceSampleRatio(), ShutdownTimeout: c.GetShutdownTimeout().AsDuration(),
	}
}

func (c *Server) Endpoint() (*url.URL, error) {
	return advertisedEndpoint("grpcs", c.GetGrpc().GetAdvertiseAddr())
}

func (c *Server) ManagementEndpoint() (*url.URL, error) {
	return advertisedEndpoint("http", c.GetManagement().GetAdvertiseAddr())
}

func (c *Bootstrap) Validate() error {
	s := c.GetServer()
	if err := validateListener(s.GetGrpc().GetAddr()); err != nil {
		return err
	}
	if err := validateListener(s.GetManagement().GetAddr()); err != nil {
		return err
	}
	if s.GetGrpc().GetTimeout().AsDuration() <= 0 || s.GetManagement().GetTimeout().AsDuration() <= 0 {
		return errors.New("scheduler: positive transport timeouts are required")
	}
	if _, err := s.Endpoint(); err != nil {
		return err
	}
	if _, err := s.ManagementEndpoint(); err != nil {
		return err
	}
	return nil
}

func validateListener(address string) error {
	host, port, err := net.SplitHostPort(address)
	n, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || n < 1 || n > 65535 || strings.ContainsAny(host, "/?#@ \t\r\n") {
		return errors.New("scheduler: listener must be host:port with a valid port")
	}
	return nil
}

func advertisedEndpoint(scheme, address string) (*url.URL, error) {
	if err := validateListener(address); err != nil {
		return nil, err
	}
	host, _, _ := net.SplitHostPort(address)
	if host == "" || (net.ParseIP(host) != nil && net.ParseIP(host).IsUnspecified()) {
		return nil, errors.New("scheduler: explicit reachable advertise address is required")
	}
	return &url.URL{Scheme: scheme, Host: address}, nil
}
