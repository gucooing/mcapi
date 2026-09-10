package conf_test

import (
	"testing"

	"github.com/gucooing/gateapi/apps/operations/conf"
	"github.com/gucooing/gateapi/pkg/bootstrap"
)

// The applications have independent Proto modules and processes. Decode each
// shipped configuration in its own test binary; no service connection is opened.
func TestDeploymentConfigLoadsRuntimeFile(t *testing.T) {
	for name, value := range map[string]string{
		"SERVICE_CERT_FILE": "test-cert.pem", "SERVICE_KEY_FILE": "test-key.pem",
		"SERVICE_CA_FILE": "test-ca.pem", "IDENTITY_SIGNING_KEY_FILE": "test-signing.pem",
		"POSTGRES_DSN": "postgres://test@127.0.0.1/test", "NATS_CREDENTIALS_FILE": "test.creds",
		"HTTP_ADDR": "127.0.0.1:8000", "HTTP_ADVERTISE_ADDR": "127.0.0.1:8000",
		"GRPC_ADDR": "127.0.0.1:9000", "GRPC_ADVERTISE_ADDR": "127.0.0.1:9000",
		"MANAGEMENT_ADDR": "127.0.0.1:9100", "MANAGEMENT_ADVERTISE_ADDR": "127.0.0.1:9100",
		"TRACING_ENABLED": "false", "OTLP_ENDPOINT": "", "OTLP_INSECURE": "false", "TRACE_SAMPLE_RATIO": "0.1",
		"REDIS_DB": "0", "REDIS_TLS_ENABLED": "false",
	} {
		t.Setenv(name, value)
	}
	var config conf.Bootstrap
	cleanup, err := bootstrap.Load("config.yaml", &config)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := config.Validate(); err != nil {
		t.Fatal(err)
	}
	if config.GetSecurity().GetIdentity().GetTtl().AsDuration() <= 0 {
		t.Fatal("internal credential TTL must be positive")
	}
}
