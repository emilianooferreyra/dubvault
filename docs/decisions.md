# Decisions

Short log of non-obvious choices: what was chosen, what was discarded and why, and what can go wrong.

## 001 — Standard library router instead of a framework

- **Chosen:** `net/http` with Go 1.22+ method and path patterns (`GET /items/{id}`).
- **Discarded:** chi, gin, echo. The stdlib now covers method routing and path params, which is all v1 needs, and it keeps every behavior explicit.
- **Risk:** no built-in middleware chaining or route groups. Middleware is plain `func(http.Handler) http.Handler` wrapping; if the list grows, a tiny helper is enough.

## 002 — `/healthz` checks the database

- **Chosen:** `/healthz` pings Postgres (2s timeout) and returns 503 `database_unavailable` if it fails.
- **Discarded:** a pure liveness endpoint that always returns 200. Without the database the API cannot serve anything useful, so reporting "healthy" would be misleading.
- **Risk:** in an orchestrator, a DB outage would mark every instance unhealthy at once. At that point split into `/livez` (process only) and `/readyz` (dependencies).

## 003 — No `WriteTimeout` on the HTTP server

- **Chosen:** `ReadHeaderTimeout`, `ReadTimeout` and `IdleTimeout` set; `WriteTimeout` left at zero.
- **Discarded:** a global `WriteTimeout`. It would cut long responses, and `/media` (phase 5) streams HLS files.
- **Risk:** a slow client can hold a connection open. Acceptable for v1; in production the CDN serves media, not Go.

## 004 — Postgres 18 instead of 16

- **Chosen:** `postgres:18-alpine`, the current major release.
- **Discarded:** Postgres 16. Postgres has no LTS releases: every major gets about 5 years of fixes, so 16 is only older, not more stable. Upgrading a major later needs `pg_upgrade` or a dump/restore; today there is no data, so switching is free. 18 also ships native `uuidv7()` (time-ordered UUIDs).
- **Risk:** the 18 image stores data in `/var/lib/postgresql/18/docker` and declares the volume at `/var/lib/postgresql`. A 16-style mount at `.../data` makes the container refuse to start.
