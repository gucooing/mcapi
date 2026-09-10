# Repository Guidelines

This repository is a Go multi-application workspace. It contains the public
protocol definitions, seven independently wired applications, and shared
packages. Keep changes aligned with the application that owns the behavior;
do not recreate a repository-wide `internal/` layer.

## Project structure

```
api/<domain>/...            Proto source files (public contracts).
api/gen/<domain>/...       Generated Go, gRPC/HTTP stubs, and OpenAPI output.
apps/<application>/         Application-local code:
  biz/                      Domain objects, usecases, repo interfaces, errors.
  conf/                     Configuration Proto module, generated config, YAML defaults.
  data/                     Storage clients, Ent schemas, repo implementations.
  service/                  Transport adapters and DTO-to-domain conversion.
  server/                   HTTP/gRPC server construction and registration.
cmd/<application>/          Entrypoint, Wire injector, and main.go.
pkg/                        Reusable, application-agnostic libraries.
docs/                       Architecture and protocol documentation.
```

The application names and their command names are:

| Application | Command | Responsibility |
| --- | --- | --- |
| `apps/user` | `cmd/user` | User HTTP entrypoint |
| `apps/admin` | `cmd/admin` | Administration HTTP entrypoint |
| `apps/proxy` | `cmd/proxy` | AI protocol and execution entrypoint |
| `apps/account` | `cmd/account` | Accounts, sessions, roles, and API Key configuration |
| `apps/billing` | `cmd/billing` | Products, subscriptions, accounting, and admission |
| `apps/scheduler` | `cmd/scheduler` | Sources, capacity, and source selection |
| `apps/operations` | `cmd/operations` | Announcements, tickets, and email delivery |

Each application owns its configuration and its actual implementation layers.
Add `biz`, `data`, and `service` only when the corresponding behavior exists;
HTTP entrypoints do not own domain storage. Services with Ent schemas own
their generated clients. Shared code
belongs in `pkg` only when it has no application-specific policy or state.
Each `apps/<application>/conf` directory is an independent Buf module because
the applications own separate configuration contracts.

## Layering and dependencies

Within an application, data flows through explicit boundaries:

```
client -> api/gen DTO -> service -> biz DO -> data repo -> Ent/storage PO
                                      ^          ^
                                      | declares | implements
                                      +-- repo interface
```

| Layer | Owns | May import | Must not import |
| --- | --- | --- | --- |
| `service` | DTO/DO conversion and transport validation | `api/gen`, sibling `biz`, `pkg` | `data`, Ent, storage clients |
| `biz` | Domain objects, usecases, repo interfaces, typed errors | `pkg`, API error enums when needed | `service`, `data`, Ent, storage clients |
| `data` | Ent schemas/generated client, PO mapping, repositories | sibling `biz`, `conf`, `pkg` | `service`, transport DTOs |
| `server` | HTTP/gRPC options and registration | `api/gen`, `service`, `conf` | `biz` rules, `data` clients |
| `cmd` | Wiring and process lifecycle | all packages for its application | business logic and storage implementation details |

The repo interface is declared in `apps/<application>/biz` and implemented by
`apps/<application>/data`. A repository constructor returns the interface. Ent
builder types and persistent objects stay inside `data`; translate them to the
domain object before returning to `biz`.

Do not import one application's `biz`, `data`, `service`, or `server` from
another application. Extract genuinely shared behavior to `pkg` instead.

### Service responsibilities

- Embed the generated `Unimplemented<Resource>ServiceServer` when using gRPC.
- Parse and validate request DTOs at the transport boundary.
- Convert DTOs to domain objects before calling the usecase, and convert the
  result back to the generated response type at the return site.
- Keep filtering, ordering, pagination, and field-mask handling at this
  boundary when the API contract requires it.
- Return typed errors from `biz`; do not access Ent or storage directly.

### Biz responsibilities

- Define storage-independent domain objects and usecases.
- Declare the repository interface and list option types.
- Own business validation and typed API errors.
- Never depend on protobuf request/response types except for error reason
  enums that are part of the public contract.

### Data responsibilities

- Keep long-lived clients in the application `data.Data` object.
- Define Ent schemas in `data/ent/schema`; generated Ent files remain in
  `data/ent` and must not be edited manually.
- Map Ent/driver errors to `biz` errors so upper layers do not branch on
  storage-specific errors.
- Keep PO shapes and driver-specific query builders private to `data`.

### Server and command responsibilities

`server` creates transports, middleware, and generated API registrations. The
corresponding `cmd/<name>` package loads `apps/<application>/conf`, invokes
Wire, starts the application, and owns process-level flags and lifecycle.

## Adding a resource

1. Add or update the Proto contract under `api/<domain>/`, then run `make api`.
   Generated files must appear under `api/gen/<domain>/...`.
2. Add the domain object, repo interface, usecase, validation, and errors in
   the owning application's `biz` package.
3. Add the Ent schema and repository in that application's `data` package;
   regenerate Ent with `make ent`.
4. Add the service adapter and server registration in the same application.
5. Update the application's Wire providers and regenerate with `make wire`.
6. Build the affected command with `make build` when implementation is ready.

## Generation and generated files

Use the Makefile targets from the repository root:

| Target | Effect |
| --- | --- |
| `make api` | Generate public API stubs into `api/gen`. |
| `make config` | Generate `conf.pb.go` for every `apps/*/conf/conf.proto`. |
| `make ent` | Regenerate Ent code for every application. |
| `make wire` | Regenerate all `cmd/*/wire_gen.go` files. |
| `make generate` | Run both application and command generators. |
| `make all` | Run API, config, Ent, and Wire generation. |

Never hand-edit `*.pb.go`, `*_grpc.pb.go`, `*_http.pb.go`, OpenAPI output,
`wire_gen.go`, or files under `apps/*/data/ent` that are marked generated.
Change the Proto, schema, or injector source and regenerate instead.

## Configuration and secrets

Each application reads its own `apps/<application>/conf/config.yaml`. Runtime
secrets belong in environment variables or deployment configuration; never
commit credentials or production DSNs to the repository.

## Commits and review

Use Conventional Commits (`feat:`, `fix:`, `refactor:`, `chore:`, `docs:`,
`test:`). Include regenerated artifacts in the same commit as their source
change, and call out any generated or migration changes in the commit body.
