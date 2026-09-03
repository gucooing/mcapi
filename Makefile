GO ?= go
BUF ?= buf

VERSION ?= $(shell git describe --tags --always)
BIN_DIR ?= bin

.PHONY: init
# Install repository generation tools.
init:
	$(GO) install github.com/google/wire/cmd/wire@latest
	$(GO) install github.com/bufbuild/buf/cmd/buf@latest
	$(GO) install entgo.io/ent/cmd/ent@latest

.PHONY: api
# Generate public API code under api/gen.
api:
	$(BUF) generate --template buf.gen.yaml

.PHONY: config
# Generate configuration protobufs for every application.
config:
	cd apps/admin/conf && $(BUF) generate --template ../../../buf.gen.config.yaml
	cd apps/business/conf && $(BUF) generate --template ../../../buf.gen.config.yaml
	cd apps/gateway/conf && $(BUF) generate --template ../../../buf.gen.config.yaml
	cd apps/user/conf && $(BUF) generate --template ../../../buf.gen.config.yaml

.PHONY: ent
# Regenerate Ent clients and schemas for every application.
ent:
	$(GO) generate ./apps/admin/data/ent
	$(GO) generate ./apps/business/data/ent
	$(GO) generate ./apps/gateway/data/ent
	$(GO) generate ./apps/user/data/ent

.PHONY: wire
# Regenerate Wire injectors for every command.
wire:
	$(GO) generate ./cmd/admin
	$(GO) generate ./cmd/business
	$(GO) generate ./cmd/gateway
	$(GO) generate ./cmd/user

.PHONY: generate
# Run all Go generators without changing dependency versions.
generate: ent wire

.PHONY: tidy
# Synchronize go.mod and go.sum with the source tree.
tidy:
	$(GO) mod tidy

.PHONY: build
# Build one binary per command into bin/.
build:
	@mkdir -p $(BIN_DIR)
	$(GO) build -ldflags "-X main.Version=$(VERSION)" -o $(BIN_DIR)/admin ./cmd/admin
	$(GO) build -ldflags "-X main.Version=$(VERSION)" -o $(BIN_DIR)/business ./cmd/business
	$(GO) build -ldflags "-X main.Version=$(VERSION)" -o $(BIN_DIR)/gateway ./cmd/gateway
	$(GO) build -ldflags "-X main.Version=$(VERSION)" -o $(BIN_DIR)/user ./cmd/user

.PHONY: all
# Generate all protobuf, Ent, and Wire artifacts.
all: api config generate

.PHONY: help
# Show available targets.
help:
	$(info )
	$(info Usage:)
	$(info   make [target])
	$(info )
	$(info Targets:)
	$(info   init       Install repository generation tools.)
	$(info   api        Generate public API code under api/gen.)
	$(info   config     Generate configuration protobufs for every application.)
	$(info   ent        Regenerate Ent clients and schemas for every application.)
	$(info   wire       Regenerate Wire injectors for every command.)
	$(info   generate   Run all Go generators without changing dependency versions.)
	$(info   tidy       Synchronize go.mod and go.sum with the source tree.)
	$(info   build      Build one binary per command into bin/.)
	$(info   all        Generate all protobuf, Ent, and Wire artifacts.)

.DEFAULT_GOAL := help
