package bootstrap

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/go-kratos/kratos/v3/config"
	"github.com/go-kratos/kratos/v3/log"
	"google.golang.org/protobuf/types/descriptorpb"
)

func writeConfiguration(t *testing.T, directory, content string) string {
	t.Helper()
	name := filepath.Join(directory, "config.yaml")
	if err := os.WriteFile(name, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestLoadEnvironmentDefaultsAndSecretContents(t *testing.T) {
	secret := "secret: # comment\nnew_key: true $" + "{DO_NOT_EXPAND}"
	t.Setenv("GATEAPI_TEST_SECRET", secret)
	t.Setenv("GATEAPI_TEST_PORT", "9000")
	directory := t.TempDir()
	filename := writeConfiguration(t, directory, "secret: \"${GATEAPI_TEST_SECRET}\"\nport: ${GATEAPI_TEST_PORT:8080}\nendpoint: ${GATEAPI_TEST_UNSET_ENDPOINT:http://localhost:8500}\nenabled: ${GATEAPI_TEST_UNSET_BOOL:false}\nquoted: \"${GATEAPI_TEST_UNSET_NUMBER:001}\"\n")
	for _, name := range []string{"file", "directory"} {
		t.Run(name, func(t *testing.T) {
			var got struct {
				Secret   string
				Port     int
				Endpoint string
				Enabled  bool
				Quoted   string
			}
			source := filename
			if name == "directory" {
				source = directory
			}
			cleanup, err := Load(source, &got)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanup()
			if got.Secret != secret || got.Port != 9000 || got.Endpoint != "http://localhost:8500" || got.Enabled || got.Quoted != "001" {
				t.Fatalf("configuration values/types were not preserved")
			}
			cleanup() // idempotence
		})
	}
}

func TestLoadProtoTargetAndRequiredVariable(t *testing.T) {
	t.Setenv("GATEAPI_TEST_EMPTY_SECRET", "")
	for _, tc := range []struct {
		name, content string
		fail          bool
	}{
		{"proto bool", "java_multiple_files: ${GATEAPI_TEST_UNSET_BOOL:false}\n", false},
		{"missing secret", "value: ${GATEAPI_TEST_MISSING_SECRET}\n", true},
		{"empty secret", "value: ${GATEAPI_TEST_EMPTY_SECRET}\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := writeConfiguration(t, t.TempDir(), tc.content)
			target := new(descriptorpb.FileOptions)
			cleanup, err := Load(file, target)
			if !tc.fail {
				if err != nil {
					t.Fatal(err)
				}
				defer cleanup()
				if target.GetJavaMultipleFiles() {
					t.Fatal("false placeholder became true")
				}
				return
			}
			if err == nil || cleanup != nil || !strings.Contains(err.Error(), "GATEAPI_TEST_") {
				t.Fatalf("missing safe variable diagnostic: %v", err)
			}
		})
	}
}

// A synchronized sink also covers the file watcher's cancellation log.
type safeLogBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *safeLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}
func (b *safeLogBuffer) text() string { b.mu.Lock(); defer b.mu.Unlock(); return b.Buffer.String() }

func TestConfigFailuresDoNotExposeSecrets(t *testing.T) {
	const secret = "unique-private-config-value"
	t.Setenv("GATEAPI_TEST_SECRET", secret)
	var logs safeLogBuffer
	previous := log.Default()
	log.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer log.SetDefault(previous)
	for _, tc := range []struct{ name, content string }{
		{"syntax", "secret: " + secret + "\nvalue: [unterminated\n"},
		{"scan", "value: \"${GATEAPI_TEST_SECRET}\"\n"},
		{"missing variable with another secret", "secret: \"${GATEAPI_TEST_SECRET}\"\nvalue: ${GATEAPI_TEST_MISSING_SECRET}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := writeConfiguration(t, t.TempDir(), tc.content)
			var target struct{ Value int }
			cleanup, err := Load(file, &target)
			if err == nil || cleanup != nil {
				t.Fatal("expected configuration failure")
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(logs.text(), secret) {
				t.Fatal("configuration secret leaked into diagnostics")
			}
		})
	}
}

type failingConfig struct {
	config.Config
	loadErr, scanErr error
	closes           int
}

func (c *failingConfig) Load() error    { return c.loadErr }
func (c *failingConfig) Scan(any) error { return c.scanErr }
func (c *failingConfig) Close() error   { c.closes++; return nil }

func TestLoadClosesOnEveryFailure(t *testing.T) {
	failure := errors.New("private-value")
	for _, tc := range []struct {
		name             string
		loadErr, scanErr error
	}{
		{"load", failure, nil}, {"scan", nil, failure}, {"success", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &failingConfig{loadErr: tc.loadErr, scanErr: tc.scanErr}
			cleanup, err := loadConfig(c, &struct{}{})
			if tc.name == "success" {
				if err != nil || c.closes != 0 {
					t.Fatal("unexpected eager cleanup")
				}
				cleanup()
				cleanup()
			} else if err == nil || cleanup != nil || strings.Contains(err.Error(), failure.Error()) {
				t.Fatal("unsafe failure")
			}
			if c.closes != 1 {
				t.Fatalf("Close count = %d", c.closes)
			}
		})
	}
}
