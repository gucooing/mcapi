package conf

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/gucooing/gateapi/pkg/discovery"
	"github.com/gucooing/gateapi/pkg/observability"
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

// ClientConfig does not open a connection. Call sites acquire clients only when
// a real internal RPC contract is introduced, and own the returned connection.
func (c *Clients) ClientConfig(target *Clients_Target, security *Security) transport.ClientConfig {
	return transport.ClientConfig{
		Endpoint: target.GetEndpoint(), TargetService: target.GetServiceDns(),
		TLS: security.TLSConfig(), Timeout: c.GetTimeout().AsDuration(),
	}
}

func (c *Observability) TracingConfig() observability.Config {
	return observability.Config{
		Enabled: c.GetTracingEnabled(), Endpoint: c.GetOtlpEndpoint(), Insecure: c.GetOtlpInsecure(),
		SampleRatio: c.GetTraceSampleRatio(), ShutdownTimeout: c.GetShutdownTimeout().AsDuration(),
	}
}

func (c *Server) Endpoint() (*url.URL, error) {
	return advertisedEndpoint("http", c.GetHttp().GetAdvertiseAddr())
}

func (c *Server) ManagementEndpoint() (*url.URL, error) {
	return advertisedEndpoint("http", c.GetManagement().GetAdvertiseAddr())
}

func (c *Bootstrap) Validate() error {
	s := c.GetServer()
	if err := validateListener(s.GetHttp().GetAddr()); err != nil {
		return err
	}
	if err := validateListener(s.GetManagement().GetAddr()); err != nil {
		return err
	}
	if s.GetHttp().GetTimeout().AsDuration() <= 0 || s.GetManagement().GetTimeout().AsDuration() <= 0 {
		return errors.New("admin: positive transport timeouts are required")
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
		return errors.New("admin: listener must be host:port with a valid port")
	}
	return nil
}

func advertisedEndpoint(scheme, address string) (*url.URL, error) {
	if err := validateListener(address); err != nil {
		return nil, err
	}
	host, _, _ := net.SplitHostPort(address)
	if host == "" || (net.ParseIP(host) != nil && net.ParseIP(host).IsUnspecified()) {
		return nil, errors.New("admin: explicit reachable advertise address is required")
	}
	return &url.URL{Scheme: scheme, Host: address}, nil
}
