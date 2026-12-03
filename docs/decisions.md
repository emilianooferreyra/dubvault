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

## 005 — `uuidv7()` as default ID, deterministic UUIDv5 in the seed

- **Chosen:** primary keys default to `uuidv7()` (native in Postgres 18). The seed passes its own IDs built with UUIDv5 (`uuid.NewSHA1(namespace, key)`).
- **Discarded:** `gen_random_uuid()` (v4). Random IDs land on random index pages; v7 is time-ordered, so inserts append to the end of the B-tree. `bigserial` was discarded because IDs show up in public URLs and would leak counts.
- **Why UUIDv5 in the seed:** re-running the seed keeps the same item IDs, so `./media/{item_id}` folders from the transcoder stay valid.
- **Risk:** v7 IDs embed their creation time. Not sensitive here.

## 006 — `collections.item_count` is denormalized

- **Chosen:** a stored `item_count` column, refreshed by `RefreshCollectionItemCount` after items change.
- **Discarded:** `count(*)` per row on every library page. The library list is the hottest read and `CollectionSummary` is meant to be light.
- **Risk:** the column can drift if someone writes `collection_items` without refreshing it. v1 has no API to edit collections (only the seed), so the only writer is under control. A trigger is the next step if that changes.

## 007 — `description` and `notes` live in `collections`

- **Chosen:** two `text NOT NULL DEFAULT ''` columns on `collections`, which back `CollectionDetail`.
- **Discarded:** a separate `collection_details` table. Two short text columns do not justify a join; the API keeps them apart by only selecting them for the detail screen.
- **Risk:** none relevant for v1.

## 008 — The seed wipes the database

- **Chosen:** `make seed` runs `TRUNCATE users, playable_items, collections CASCADE` and reloads everything in one transaction. The demo user is fixed: `00000000-0000-0000-0000-000000000001`.
- **Discarded:** an upsert-based seed. It must handle leftovers from previous runs; starting from zero is simpler and deterministic.
- **Risk:** it also empties `plays`, `episode_progress` and `assets`. After re-seeding, re-run the transcoder (the files on disk stay valid thanks to 005).

## 009 — `sort=recent` with never-listened collections: two queries

- **Chosen:** `sort=recent` walks two groups: listened collections by `last_listened_at DESC`, then never-listened ones (`NULL`) by `added_at DESC`. Each group is its own keyset query backed by its own index (`user_library_recent_idx` and the partial `user_library_never_listened_idx`). The service fills a page from the first group and tops it up from the second. The cursor carries `p: "never"` once it is inside the second group.
- **Discarded:** a single query with `ORDER BY last_listened_at DESC NULLS LAST, added_at DESC`. The keyset `WHERE` then needs an `OR` across both groups, and no index matches that order, so Postgres sorts the whole library on every page.
- **Risk:** more code in the service. Covered by a unit test that walks every page size from 1 to 8 and checks for gaps and duplicates.

## 010 — First page uses sentinel values instead of a separate query

- **Chosen:** the first page passes `(9999-12-31, ffffffff-...)` as the "after" pair, so the first and next pages run the same SQL.
- **Discarded:** a nullable cursor (`$2 IS NULL OR (...) < (...)`). The `OR` can stop Postgres from using the index for the range condition, especially with prepared statements.
- **Risk:** a row dated after 9999-12-31 would be skipped. Not a real case.

## 011 — Cursors carry their sort; `limit` above 100 is capped

- **Chosen:** library cursors include `s` (the sort) and are rejected with `400 invalid_cursor` if reused with another sort. `limit > 100` is silently capped to 100; `limit < 1` or non-numeric is `400 invalid_limit`. Timestamps in cursors and responses are UTC.
- **Discarded:** a bare `{v, id}` cursor. Reusing a `recent` cursor with `sort=added` would compare a `last_listened_at` against `added_at` and silently return wrong pages.
- **Risk:** none relevant.

## 012 — Transcode into a temporary folder, then swap it in

- **Chosen:** the transcoder writes into `{MEDIA_DIR}/.tmp-{item_id}-*` and only renames it to `{MEDIA_DIR}/{item_id}` when ffmpeg succeeds. Re-running replaces the previous package; the `assets` row is upserted.
- **Discarded:** writing straight into `{MEDIA_DIR}/{item_id}`. A failed or cancelled run would leave a half-written package that `/media` could serve, and would destroy the previous good one.
- **Risk:** between removing the old folder and the rename there is a short moment with no package. Acceptable for a CLI run by hand; a CDN deploy would upload a new versioned path instead.

## 013 — `assets.manifest_path` is relative to `MEDIA_DIR`

- **Chosen:** the row stores `{item_id}/master.m3u8`; `MEDIA_DIR` (default `./media`) says where that lives.
- **Discarded:** an absolute path. Moving the media folder, or running in a container, would break every row.
- **Risk:** the API and the transcoder must agree on `MEDIA_DIR`. Both read it from the same config.

## 014 — Rendition folders named by bitrate, first audio stream only

- **Chosen:** `-var_stream_map "a:0,name:64k ..."` gives `64k/`, `128k/`, `256k/` instead of `0/`, `1/`, `2/`, and `-map 0:a:0` maps only the first audio stream. ffmpeg runs with `-loglevel error` and the tail of stderr goes into the error.
- **Discarded:** the reference command's `-map 0:a`, which maps every audio stream: an input with two audio tracks would produce six renditions.
- **Risk:** the AAC encoder in some ffmpeg builds differs in quality; v1 accepts the native `aac` encoder.
