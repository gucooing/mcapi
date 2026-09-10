package conf_test

import (
	"testing"
	"time"

	"github.com/gucooing/gateapi/apps/account/conf"
	"github.com/gucooing/gateapi/pkg/bootstrap"
	"google.golang.org/protobuf/proto"
)

func TestDeploymentConfigLoadsRuntimeFile(t *testing.T) {
	for name, value := range map[string]string{
		"SERVICE_CERT_FILE": "test-service.pem", "SERVICE_KEY_FILE": "test-service-key.pem", "SERVICE_CA_FILE": "test-ca.pem",
		"IDENTITY_SIGNING_KEY_FILE": "test-signing-key.pem", "NATS_CREDENTIALS_FILE": "test-account.creds",
		"POSTGRES_DSN": "postgres://account@127.0.0.1/account", "GRPC_ADVERTISE_ADDR": "account.internal:9001",
		"MANAGEMENT_ADVERTISE_ADDR": "account.internal:9103",
	} {
		t.Setenv(name, value)
	}
	var c conf.Bootstrap
	cleanup, err := bootstrap.Load("config.yaml", &c)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	endpoint, err := c.GetServer().Endpoint()
	if err != nil {
		t.Fatal(err)
	}
	if endpoint.String() != "grpcs://account.internal:9001" {
		t.Fatalf("unexpected endpoint: %s", endpoint)
	}
	if c.GetServer().GetGrpc().GetTimeout().AsDuration() != 3*time.Second {
		t.Fatal("RPC duration did not survive configuration decoding")
	}
	if len(c.GetSecurity().GetIdentity().GetVerificationKeyFiles()) != 0 {
		t.Fatal("default configuration must not contain placeholder trusted keys")
	}
	if c.GetData().GetPostgres().GetDsn() != "postgres://account@127.0.0.1/account" {
		t.Fatal("deployment DSN was not loaded")
	}
	bad := proto.Clone(&c).(*conf.Bootstrap)
	bad.Server.Management.AdvertiseAddr = "0.0.0.0:9103"
	if err := bad.Validate(); err == nil {
		t.Fatal("unspecified management advertise address accepted")
	}
}
