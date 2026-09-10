package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/gucooing/gateapi/pkg/identity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
)

// TLSConfig identifies this process. CertFile must have exactly one DNS SAN,
// equal to ServiceDNS. CAFile is mandatory; system roots are never substituted.
// Files are reread on each new handshake. Replace files atomically; a partial or
// invalid update fails new handshakes instead of retaining stale credentials.
type TLSConfig struct {
	CertFile   string
	KeyFile    string
	CAFile     string
	ServiceDNS string
}

func loadTLS(cfg TLSConfig, usage x509.ExtKeyUsage) (*tls.Config, error) {
	if err := identity.ValidateServiceDNS(cfg.ServiceDNS); err != nil {
		return nil, err
	}
	if cfg.CertFile == "" || cfg.KeyFile == "" || cfg.CAFile == "" {
		return nil, errors.New("transport: certificate, key and CA files are required for mTLS")
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("transport: load certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("transport: parse certificate: %w", err)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != cfg.ServiceDNS {
		return nil, errors.New("transport: certificate must have exactly the configured service DNS SAN")
	}
	caPEM, err := os.ReadFile(cfg.CAFile)
	if err != nil {
		return nil, fmt.Errorf("transport: load CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("transport: CA file has no certificates")
	}
	intermediates := x509.NewCertPool()
	for _, raw := range cert.Certificate[1:] {
		intermediate, err := x509.ParseCertificate(raw)
		if err != nil {
			return nil, fmt.Errorf("transport: parse intermediate: %w", err)
		}
		intermediates.AddCert(intermediate)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots: roots, Intermediates: intermediates, DNSName: cfg.ServiceDNS,
		KeyUsages: []x509.ExtKeyUsage{usage},
	}); err != nil {
		return nil, fmt.Errorf("transport: verify local certificate: %w", err)
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      roots, ClientCAs: roots,
		NextProtos: []string{"h2"},
		// Resumption must not skip verification after certificate/CA rotation.
		SessionTicketsDisabled: true,
	}, nil
}

// NewServerTLSConfig requires verified client certificates and reloads all TLS
// material at new handshakes. Existing connections retain their established TLS.
func NewServerTLSConfig(cfg TLSConfig) (*tls.Config, error) {
	load := func() (*tls.Config, error) {
		conf, err := loadTLS(cfg, x509.ExtKeyUsageServerAuth)
		if err != nil {
			return nil, err
		}
		conf.ClientAuth = tls.RequireAndVerifyClientCert
		conf.VerifyConnection = func(state tls.ConnectionState) error {
			_, err := serviceFromTLS(state)
			return err
		}
		return conf, nil
	}
	conf, err := load()
	if err != nil {
		return nil, err
	}
	conf.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) { return load() }
	return conf, nil
}

// NewClientTLSCredentials reloads the client certificate and roots for each new
// handshake. The authenticated target is configuration, never a discovery hint.
func NewClientTLSCredentials(cfg TLSConfig, targetService string) (credentials.TransportCredentials, error) {
	if err := identity.ValidateServiceDNS(targetService); err != nil {
		return nil, err
	}
	if _, err := loadTLS(cfg, x509.ExtKeyUsageClientAuth); err != nil {
		return nil, err
	}
	return &reloadingCredentials{config: cfg, target: targetService}, nil
}

type reloadingCredentials struct {
	config TLSConfig
	target string
}

func (c *reloadingCredentials) ClientHandshake(ctx context.Context, _ string, raw net.Conn) (net.Conn, credentials.AuthInfo, error) {
	conf, err := loadTLS(c.config, x509.ExtKeyUsageClientAuth)
	if err != nil {
		_ = raw.Close()
		return nil, nil, err
	}
	conf.ServerName = c.target
	conf.VerifyConnection = func(state tls.ConnectionState) error {
		service, err := serviceFromTLS(state)
		if err != nil {
			return err
		}
		if service != c.target {
			return errors.New("transport: peer is not the configured target service")
		}
		return nil
	}
	// grpc-go uses the authority argument as ServerName; pin it as well as the
	// TLS config so resolver.Address.ServerName cannot change the trust target.
	return credentials.NewTLS(conf).ClientHandshake(ctx, c.target, raw)
}

func (*reloadingCredentials) ServerHandshake(net.Conn) (net.Conn, credentials.AuthInfo, error) {
	return nil, nil, errors.New("transport: client credentials cannot serve connections")
}

func (c *reloadingCredentials) Info() credentials.ProtocolInfo {
	return credentials.ProtocolInfo{SecurityProtocol: "tls", SecurityVersion: "1.3", ServerName: c.target}
}

func (c *reloadingCredentials) Clone() credentials.TransportCredentials {
	return &reloadingCredentials{config: c.config, target: c.target}
}

func (c *reloadingCredentials) OverrideServerName(name string) error {
	if name != c.target {
		return errors.New("transport: cannot override the configured service DNS identity")
	}
	return nil
}

// PeerService returns the DNS identity of a certificate verified by TLS.
// Metadata and certificate common names are never accepted as service identity.
func PeerService(ctx context.Context) (string, error) {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return "", errors.New("transport: missing mTLS peer")
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || !info.State.HandshakeComplete {
		return "", errors.New("transport: peer is not authenticated with TLS")
	}
	return serviceFromTLS(info.State)
}

func serviceFromTLS(state tls.ConnectionState) (string, error) {
	if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return "", errors.New("transport: missing verified peer certificate")
	}
	names := state.PeerCertificates[0].DNSNames
	if len(names) != 1 {
		return "", errors.New("transport: peer must have exactly one service DNS SAN")
	}
	if err := identity.ValidateServiceDNS(names[0]); err != nil {
		return "", err
	}
	return names[0], nil
}
