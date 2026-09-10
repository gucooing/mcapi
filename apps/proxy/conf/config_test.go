package conf_test

import (
	"testing"
	"time"

	"github.com/gucooing/gateapi/apps/proxy/conf"
	"github.com/gucooing/gateapi/pkg/bootstrap"
)

func TestDeploymentConfigUsesSharedEnvironmentNames(t *testing.T) {
	for name, value := range map[string]string{
		"HTTP_ADDR": "127.0.0.1:18002", "HTTP_ADVERTISE_ADDR": "proxy.internal:18002",
		"MANAGEMENT_ADDR": "127.0.0.1:19102", "MANAGEMENT_ADVERTISE_ADDR": "127.0.0.1:19102",
		"POSTGRES_DSN": "postgres://proxy@localhost/proxy", "NATS_URL": "nats://localhost:4222",
		"NATS_CREDENTIALS_FILE": "proxy.creds", "PROXY_MAX_DURATION": "42s",
		"OTLP_ENDPOINT": "collector.internal:4318", "OTLP_INSECURE": "true", "TRACE_SAMPLE_RATIO": "0.25", "TRACING_ENABLED": "true",
	} {
		t.Setenv(name, value)
	}
	var cfg conf.Bootstrap
	cleanup, err := bootstrap.Load("config.yaml", &cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if cfg.GetServer().GetHttp().GetAddr() != "127.0.0.1:18002" || cfg.GetServer().GetHttp().GetAdvertiseAddr() != "proxy.internal:18002" {
		t.Fatal("public HTTP environment not loaded")
	}
	if cfg.GetServer().GetManagement().GetAddr() != "127.0.0.1:19102" {
		t.Fatal("management environment not loaded")
	}
	if cfg.GetData().GetPostgres().GetDsn() != "postgres://proxy@localhost/proxy" || cfg.GetData().GetNats().GetCredentialsFile() != "proxy.creds" {
		t.Fatal("service storage environment not loaded")
	}
	if cfg.GetExecution().GetMaxDuration().AsDuration() != 42*time.Second {
		t.Fatal("execution limit not loaded")
	}
	if cfg.GetObservability().GetOtlpEndpoint() != "collector.internal:4318" || !cfg.GetObservability().GetOtlpInsecure() || cfg.GetObservability().GetTraceSampleRatio() != 0.25 {
		t.Fatal("observability environment not loaded")
	}
}
