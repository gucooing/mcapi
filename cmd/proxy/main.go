package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/gucooing/gateapi/apps/proxy/conf"
	"github.com/gucooing/gateapi/pkg/bootstrap"

	_ "go.uber.org/automaxprocs"
)

const Name = "gateapi:proxy"

// Version is supplied by go build -ldflags "-X main.Version=...".
var Version string

func run() error {
	configPath := flag.String("conf", "apps/proxy/conf", "configuration file or directory")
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
	closeConfig, err := bootstrap.Load(*configPath, &cfg)
	if err != nil {
		return err
	}
	defer closeConfig()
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
