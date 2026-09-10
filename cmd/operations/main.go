package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gucooing/gateapi/apps/operations/conf"
	"github.com/gucooing/gateapi/pkg/bootstrap"
)

const Name = "gateapi:operations"

// Version is supplied by go build -ldflags "-X main.Version=...".
var Version string

func run() error {
	configPath := flag.String("conf", "apps/operations/conf", "configuration file or directory")
	flag.Parse()
	info, err := bootstrap.ResolveInfo(bootstrap.Info{Name: Name, Version: Version})
	if err != nil {
		return err
	}
	logger, err := bootstrap.NewLogger(info, nil)
	if err != nil {
		return err
	}
	var cfg conf.Bootstrap
	configFile := *configPath
	if fileInfo, err := os.Stat(configFile); err == nil && fileInfo.IsDir() {
		// The application conf directory also owns Buf, Proto and Go source files.
		configFile = filepath.Join(configFile, "config.yaml")
	}
	closeConfig, err := bootstrap.Load(configFile, &cfg)
	if err != nil {
		return err
	}
	defer closeConfig()
	if err := cfg.Validate(); err != nil {
		return err
	}
	app, cleanup, err := wireApp(context.Background(), info, &cfg, logger)
	if err != nil {
		return err
	}
	defer cleanup()
	return app.Run()
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
