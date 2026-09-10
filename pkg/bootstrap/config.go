package bootstrap

import (
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strings"
	"sync"

	"github.com/go-kratos/kratos/v3/config"
	"github.com/go-kratos/kratos/v3/config/env"
	"github.com/go-kratos/kratos/v3/config/file"
	"gopkg.in/yaml.v3"
)

// Load reads deployment files and an environment snapshot into an application-owned
// protobuf message or struct. path can name one YAML/JSON file or a config directory.
// ${ENV:default} uses default only when ENV is unset; ${ENV} requires a nonempty value.
// Quoted YAML values stay strings; unquoted placeholders can become scalars.
// Expansion after parsing prevents environment values from injecting YAML keys.
// The returned cleanup is idempotent. Every load/scan failure closes immediately.
func Load(path string, target any) (cleanup func(), err error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("bootstrap: config path is required")
	}
	if isNil(target) || reflect.ValueOf(target).Kind() != reflect.Pointer {
		return nil, errors.New("bootstrap: config target must be a nonnil pointer")
	}
	environment, err := env.NewSource().Load()
	if err != nil {
		return nil, errors.New("bootstrap: load environment failed")
	}
	values := make(map[string]string, len(environment))
	for _, kv := range environment {
		values[kv.Key] = string(kv.Value)
	}
	c := config.New(
		config.WithSource(file.NewSource(path)),
		config.WithDecoder(configDecoder(values)),
		// The default resolver would expand literal placeholders in secret values again.
		config.WithResolver(func(map[string]any) error { return nil }),
	)
	return loadConfig(c, target)
}

func loadConfig(c config.Config, target any) (func(), error) {
	cleanup := sync.OnceFunc(func() { _ = c.Close() })
	if err := c.Load(); err != nil {
		cleanup()
		var safe *configurationError
		if errors.As(err, &safe) {
			return nil, fmt.Errorf("bootstrap: load configuration: %w", safe)
		}
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return nil, fmt.Errorf("bootstrap: config %s %q: %w", pathErr.Op, pathErr.Path, pathErr.Err)
		}
		return nil, errors.New("bootstrap: load configuration source failed")
	}
	if err := c.Scan(target); err != nil {
		cleanup()
		// Proto/JSON decoding errors can quote secrets; do not wrap them.
		return nil, fmt.Errorf("bootstrap: scan configuration into %T failed: check field names and types", target)
	}
	return cleanup, nil
}

func configDecoder(environment map[string]string) config.Decoder {
	return func(kv *config.KeyValue, target map[string]any) error {
		// Kratos logs KeyValue.Value on decode/merge failure. Scrub the source payload
		// before returning, including on a malformed configuration.
		defer func() { kv.Value = nil }()
		switch kv.Format {
		case "yaml", "yml", "json":
		default:
			return &configurationError{message: "unsupported configuration format"}
		}
		var document yaml.Node
		if err := yaml.Unmarshal(kv.Value, &document); err != nil {
			return &configurationError{message: "invalid configuration syntax"}
		}
		if err := expandNode(&document, environment); err != nil {
			return err
		}
		if err := document.Decode(&target); err != nil {
			return &configurationError{message: "configuration must contain a mapping"}
		}
		return nil
	}
}

func expandNode(node *yaml.Node, environment map[string]string) error {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!str" && strings.Contains(node.Value, "${") {
		value, err := expandEnvironment(node.Value, environment)
		if err != nil {
			return err
		}
		node.Value = value
		if node.Style == 0 {
			// Infer only plain scalar types, never a YAML collection, alias, or tagged value.
			var scalar yaml.Node
			if yaml.Unmarshal([]byte(value), &scalar) == nil && len(scalar.Content) == 1 {
				s := scalar.Content[0]
				if s.Kind == yaml.ScalarNode && s.Style == 0 {
					switch s.Tag {
					case "!!bool", "!!int", "!!float", "!!null":
						node.Tag = s.Tag
					}
				}
			}
		}
	}
	for _, child := range node.Content {
		if err := expandNode(child, environment); err != nil {
			return err
		}
	}
	return nil
}

func expandEnvironment(input string, environment map[string]string) (string, error) {
	var result strings.Builder
	for {
		prefix, rest, found := strings.Cut(input, "${")
		result.WriteString(prefix)
		if !found {
			return result.String(), nil
		}
		expression, suffix, closed := strings.Cut(rest, "}")
		if !closed {
			return "", &configurationError{message: "unclosed environment placeholder"}
		}
		name, fallback, hasDefault := strings.Cut(expression, ":")
		if !validEnvironmentName(name) {
			return "", &configurationError{message: "invalid environment variable name"}
		}
		value, exists := environment[name]
		if !exists && hasDefault {
			value = fallback
		} else if (!exists || value == "") && !hasDefault {
			return "", &configurationError{message: fmt.Sprintf("required environment variable %q is missing or empty", name)}
		}
		result.WriteString(value)
		input = suffix
	}
}

// Only errors created here may carry context through Load; parser errors may contain secrets.
type configurationError struct{ message string }

func (e *configurationError) Error() string { return e.message }

func validEnvironmentName(name string) bool {
	if name == "" {
		return false
	}
	for i, char := range name {
		if char == '_' || char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || i > 0 && char >= '0' && char <= '9' {
			continue
		}
		return false
	}
	return true
}
