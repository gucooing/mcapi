// Package bootstrap assembles application-owned configuration and Kratos servers.
package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/registry"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/google/uuid"
)

// Info identifies a process instance. An empty ID uses one random ID per process.
// Explicit IDs must be unique across simultaneously running instances.
type Info struct {
	Name    string
	Version string
	ID      string
}

var processID = sync.OnceValues(func() (string, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", errors.New("bootstrap: generate instance ID failed")
	}
	return id.String(), nil
})

// ResolveInfo validates the service name and supplies a process-unique ID.
// Pass the result to the app, logger and tracing provider for consistent identity.
func ResolveInfo(info Info) (Info, error) {
	if strings.TrimSpace(info.Name) == "" {
		return Info{}, errors.New("bootstrap: service name is required")
	}
	if info.ID == "" {
		var err error
		info.ID, err = processID()
		if err != nil {
			return Info{}, err
		}
	} else if strings.TrimSpace(info.ID) == "" {
		return Info{}, errors.New("bootstrap: instance ID cannot be whitespace")
	}
	return info, nil
}

// Hooks are application-owned lifecycle actions. BeforeStop drains readiness and
// stops admitting work before discovery deregistration. main owns storage cleanup
// after Run returns, in reverse acquisition order.
type Hooks struct {
	AfterStart []func(context.Context) error
	BeforeStop []func(context.Context) error
	AfterStop  []func(context.Context) error
}

// NewApp assembles servers without acquiring business clients or storage.
func NewApp(info Info, logger *slog.Logger, registrar registry.Registrar, servers ...transport.Server) (*App, error) {
	return NewAppWithHooks(info, logger, registrar, Hooks{}, servers...)
}

// NewAppWithHooks assembles an app with explicit lifecycle hooks. Graceful stop
// has no automatic deadline; servers retain responsibility for draining their work.
func NewAppWithHooks(info Info, logger *slog.Logger, registrar registry.Registrar, hooks Hooks, servers ...transport.Server) (*App, error) {
	info, err := ResolveInfo(info)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		return nil, errors.New("bootstrap: logger is required")
	}
	for _, server := range servers {
		if isNil(server) {
			return nil, errors.New("bootstrap: server cannot be nil")
		}
	}
	if isNil(registrar) {
		registrar = nil
	}
	safeRegistry := &safeRegistrar{delegate: registrar}
	wrapped := make([]transport.Server, 0, len(servers))
	managed := make([]*managedServer, 0, len(servers))
	for _, server := range servers {
		tracked := &managedServer{server: server, startDone: make(chan struct{}), startEntered: make(chan struct{})}
		managed = append(managed, tracked)
		if endpoint, ok := server.(transport.Endpointer); ok {
			wrapped = append(wrapped, &managedEndpointer{managedServer: tracked, Endpointer: endpoint})
		} else {
			wrapped = append(wrapped, tracked)
		}
	}
	safeRegistry.servers = managed
	app := kratos.New(
		kratos.ID(info.ID), kratos.Name(info.Name), kratos.Version(info.Version),
		kratos.Metadata(map[string]string{"started_at": time.Now().UTC().Format(time.RFC3339)}),
		kratos.Logger(logger), kratos.Registrar(safeRegistry), kratos.Server(wrapped...),
		kratos.StopTimeout(0),
		kratos.AfterStart(runHooks(hooks.AfterStart)),
		kratos.BeforeStop(onceHooks(hooks.BeforeStop)),
		kratos.AfterStop(onceHooks(hooks.AfterStop)),
	)
	return &App{App: app, servers: managed, registrar: safeRegistry}, nil
}

func onceHooks(hooks []func(context.Context) error) func(context.Context) error {
	var once sync.Once
	var result error
	run := runHooks(hooks)
	return func(ctx context.Context) error {
		once.Do(func() { result = run(ctx) })
		return result
	}
}

func runHooks(hooks []func(context.Context) error) func(context.Context) error {
	hooks = append([]func(context.Context) error(nil), hooks...)
	return func(ctx context.Context) error {
		var result error
		for _, hook := range hooks {
			if hook != nil {
				result = errors.Join(result, hook(ctx))
			}
		}
		return result
	}
}

func isNil(value any) bool {
	if value == nil {
		return true
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}
