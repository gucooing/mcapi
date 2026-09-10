// Package messaging owns a NATS connection and exposes its native JetStream API.
package messaging

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrInvalidConfig  = errors.New("messaging: invalid config")
	ErrInvalidMessage = errors.New("messaging: invalid message")
	ErrNilContext     = errors.New("messaging: nil context")
	ErrClosed         = errors.New("messaging: client is not initialized or is closed")
)

// Config has no application configuration dependencies. Timeouts and
// ReconnectWait must be positive. Zero MaxReconnects disables reconnection;
// zero ReconnectBufferSize disables buffering during a disconnect. Negative
// limits are rejected. CredentialsFile and Token are mutually exclusive.
// URLs accepts nats:// and tls:// endpoints without embedded credentials.
// TLSConfig is cloned; server verification cannot be disabled.
type Config struct {
	URLs                []string
	Name                string
	CredentialsFile     string
	Token               string
	TLSConfig           *tls.Config
	ConnectTimeout      time.Duration
	ReconnectWait       time.Duration
	MaxReconnects       int
	ReconnectBufferSize int
	DrainTimeout        time.Duration
}

func validateConfig(cfg *Config) error {
	var field string
	switch {
	case cfg == nil:
		field = "config is nil"
	case len(cfg.URLs) == 0:
		field = "URLs must contain at least one NATS server"
	case cfg.CredentialsFile != "" && cfg.Token != "":
		field = "CredentialsFile and Token are mutually exclusive"
	case cfg.CredentialsFile != "" && strings.TrimSpace(cfg.CredentialsFile) == "":
		field = "CredentialsFile cannot be blank"
	case cfg.Token != "" && strings.TrimSpace(cfg.Token) == "":
		field = "Token cannot be blank"
	case cfg.ConnectTimeout <= 0 || cfg.ReconnectWait <= 0 || cfg.DrainTimeout <= 0:
		field = "ConnectTimeout, ReconnectWait and DrainTimeout must be positive"
	case cfg.MaxReconnects < 0 || cfg.ReconnectBufferSize < 0:
		field = "MaxReconnects and ReconnectBufferSize must not be negative"
	case cfg.TLSConfig != nil && (cfg.TLSConfig.InsecureSkipVerify || (cfg.TLSConfig.MinVersion != 0 && cfg.TLSConfig.MinVersion < tls.VersionTLS12) || (cfg.TLSConfig.MaxVersion != 0 && cfg.TLSConfig.MaxVersion < max(tls.VersionTLS12, cfg.TLSConfig.MinVersion))):
		field = "TLS must verify the server and allow TLS 1.2 or newer"
	default:
		for i, address := range cfg.URLs {
			if !validURL(address) {
				return fmt.Errorf("%w: URLs[%d] must be a nats:// or tls:// host[:port] without credentials, path, query or fragment", ErrInvalidConfig, i)
			}
		}
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalidConfig, field)
}

func validURL(address string) bool {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "nats" && u.Scheme != "tls") || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(u.Host, ", \t\r\n") {
		return false
	}
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	if u.Port() != "" {
		port, err := strconv.Atoi(u.Port())
		return err == nil && port > 0 && port <= 65535
	}
	return true
}

// operationError keeps authentication and server-supplied text out of logs.
// errors.Is still recognizes the original failure; raw causes are not unwrapped.
type operationError struct {
	op    string
	cause error
}

func (e *operationError) Error() string {
	return fmt.Sprintf("messaging: %s failed (%T); check server availability, permissions and connection settings", e.op, e.cause)
}
func (e *operationError) Is(target error) bool { return errors.Is(e.cause, target) }
