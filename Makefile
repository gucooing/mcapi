GO ?= go
BUF ?= buf
VERSION ?= $(shell git describe --tags --always)
BIN_DIR ?= bin
SERVICES := admin user proxy account billing scheduler operations

# Discover only source files; an application without contracts or schemas has
# nothing to generate. Keep this shell-independent for Windows and Unix hosts.
rwildcard = $(foreach d,$(wildcard $1*),$(call rwildcard,$d/,$2) $(filter $(subst *,%,$2),$d))
API_PROTOS := $(filter-out api/gen/%,$(call rwildcard,api/,*.proto))
ENT_SERVICES := $(foreach app,$(SERVICES),$(if $(wildcard apps/$(app)/data/ent/schema/*.go),$(app)))
CONFIG_TARGETS := $(addprefix config-,$(SERVICES))
WIRE_TARGETS := $(addprefix wire-,$(SERVICES))
BUILD_TARGETS := $(addprefix build-,$(SERVICES))
ENT_TARGETS := $(addprefix ent-,$(ENT_SERVICES))

.PHONY: init api config ent wire generate tidy build all help $(CONFIG_TARGETS) $(WIRE_TARGETS) $(BUILD_TARGETS) $(ENT_TARGETS)

init:
	$(GO) install github.com/google/wire/cmd/wire@v0.7.0
	$(GO) install github.com/bufbuild/buf/cmd/buf@latest
	$(GO) install entgo.io/ent/cmd/ent@v0.14.6

api:
ifneq ($(strip $(API_PROTOS)),)
	$(BUF) generate --template buf.gen.yaml
else
	$(info No public Proto sources; skipping API generation.)
endif

config: $(CONFIG_TARGETS)
$(CONFIG_TARGETS): config-%: apps/%/conf/conf.proto
	cd apps/$*/conf && $(BUF) generate --template ../../../buf.gen.config.yaml

ent: $(ENT_TARGETS)
ifeq ($(strip $(ENT_SERVICES)),)
	$(info No business schemas; skipping Ent generation.)
endif
ifneq ($(strip $(ENT_SERVICES)),)
$(ENT_TARGETS): ent-%:
	$(GO) run -mod=readonly entgo.io/ent/cmd/ent@v0.14.6 generate --target ./apps/$*/data/ent ./apps/$*/data/ent/schema
endif

wire: $(WIRE_TARGETS)
$(WIRE_TARGETS): wire-%:
	$(GO) run -mod=readonly github.com/google/wire/cmd/wire@v0.7.0 ./cmd/$*

generate: ent wire

tidy:
	$(GO) mod tidy

build: $(BUILD_TARGETS)
$(BUILD_TARGETS): build-%:
	$(GO) build -mod=readonly -ldflags "-X main.Version=$(VERSION)" -o $(BIN_DIR)/ ./cmd/$*

all: api config generate

help:
	$(info Usage: make [init|api|config|ent|wire|generate|tidy|build|all])
	$(info Individual targets: config-<service>, wire-<service>, build-<service>.)

.DEFAULT_GOAL := help
