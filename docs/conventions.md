# Conventions

Rules every change follows. Each one is checked by `make check` (and by CI on every pull request), so a violation fails in seconds with a message that links back here.

| Convention | Checked by |
|---|---|
| [Dependencies](#dependencies) | golangci-lint · `depguard` (`no-orm-or-http-framework`) |
| [Logging](#logging) | golangci-lint · `depguard` (`slog-only`) |
| [HTTP errors](#http-errors) | golangci-lint · `forbidigo` |
| [Context and I/O](#context-and-io) | golangci-lint · `noctx` |
| [External processes](#external-processes) | golangci-lint · `forbidigo` |
| [Routes](#routes) | `go test` · `TestRoutesDeclareMethod` |
| [Pagination](#pagination) | `go test` · `TestQueriesDoNotUseOffset` |
| [Package names](#package-names) | `go test` · `TestPackageNamesAreLowercase` |

## Dependencies

No ORM and no HTTP framework. SQL is written by hand in `db/queries` and turned into typed Go with `sqlc`; routing uses `net/http`.

**Why**: every query and every route stays visible and explicit.

Checked for: gin, echo, fiber, chi, gorilla/mux, gorm, ent, bun.

## Logging

Log with `log/slog`, never with the `log` package.

**Why**: structured logs (JSON in the API) that can be filtered by field.

## HTTP errors

Write errors with `httpx.WriteError`, never `http.Error`.

**Why**: every error has the same JSON shape, `{"error": {"code": "...", "message": "..."}}`; `http.Error` answers plain text. The router's own 404 and 405 get the same shape from `httpx.RouterErrors`, which wraps the mux in `cmd/api`.

## Context and I/O

Standard library I/O calls use their context variant (`QueryContext`, `NewRequestWithContext`...). Tests are exempt.

**Why**: a cancelled request or a shutdown stops the work it started.

## External processes

Start processes with `exec.CommandContext`, never `exec.Command`.

**Why**: the process is killed when its context ends (timeout, Ctrl+C).

## Routes

Every route pattern starts with its HTTP method: `"GET /items/{id}"`, not `"/items/{id}"`.

**Why**: Go 1.22+ `ServeMux` then rejects other methods with 405, without code in the handler.

## Pagination

Queries paginate with a keyset (`WHERE (value, id) < (@after_value, @after_id)`), never with `OFFSET`.

**Why**: the library changes while the user scrolls; offsets skip or repeat rows, keysets do not. See `db/queries/catalog.sql`.

## Package names

Package names are one lowercase word, with no capitals or underscores.

**Why**: Go convention; short names read well at the call site (`catalog.NewService`).
