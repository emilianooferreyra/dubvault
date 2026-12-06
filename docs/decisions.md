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

## 015 — Media URLs: HMAC token in the path, signature checked before expiry

- **Chosen:** `/media/{token}/{exp}/{item_id}/{file}` with `token = base64url(HMAC-SHA256(MEDIA_SECRET, item_id|exp))`, compared with `hmac.Equal`. The token covers the item and the expiry, not the file, so the relative segment URLs of the manifest (`64k/seg_000.ts`) inherit a valid path. A bad signature is reported before an expired one, so a forged `exp` never reads as "expired". `MEDIA_SECRET` must be at least 32 bytes and the API refuses to start without it.
- **Discarded:** the token in a query string (segments are fetched with relative URLs and lose it); one token per file (the manifest would need rewriting on every request); JWT (a dependency and a header for what one HMAC does).
- **Risk:** anyone holding the URL can play that item until `exp` (1 h by default, `MEDIA_URL_TTL`). Rotating `MEDIA_SECRET` invalidates every URL already handed out; clients ask `/stream` again.

## 016 — `/media` serves through `os.Root`, only HLS files

- **Chosen:** each request opens `{MEDIA_DIR}/{item_id}` with `os.OpenRoot` and the file inside it. `os.Root` rejects any path that leaves that folder, with `..` or through a symlink. Only `.m3u8` and `.ts` regular files are served, with their HLS content types, through `http.ServeContent` (Range requests work). `Access-Control-Allow-Origin: *` lets a web client load the audio; `Cache-Control: private, max-age` lasts until the URL expires.
- **Discarded:** `http.FileServer` (directory listings, any file type) and manual `filepath.Clean` checks (easy to get wrong, and they miss symlinks).
- **Risk:** Go reads every byte from disk; under load this belongs to a CDN (see the README).

## 017 — Absolute `manifest_url` from `PUBLIC_BASE_URL`

- **Chosen:** `/stream` returns `{PUBLIC_BASE_URL}/media/...` (default `http://localhost:8080`). A mobile player needs a full URL.
- **Discarded:** building it from the request's `Host` header: behind a proxy it is the internal host, and a client can send any value.
- **Risk:** a wrong `PUBLIC_BASE_URL` produces URLs the client cannot reach. On a phone, `localhost` is the phone itself: point it to the machine's LAN IP when testing on a device.

## 018 — A play batch is one transaction; unknown items are rejected, not fatal

- **Chosen:** `POST /me/plays` writes the whole batch (up to 500 events) in one transaction. Each event is `INSERT ... ON CONFLICT (event_id) DO NOTHING`: 0 rows means a duplicate from a retry. Only a newly accepted event with a `collection_id` updates `user_library.last_listened_at`, with `GREATEST`, and only for the collection it was played from. Items are looked up once per batch: an event for an item that no longer exists counts as `rejected`, and a deleted collection is stored as `NULL`. The handler depends on a `Recorder` interface, so the direct write can become a queue producer.
- **Discarded:** failing the batch on a foreign key error. An offline client would retry a batch that can never succeed, forever. Also discarded for now: one `INSERT ... SELECT FROM unnest(...)` for the whole batch. Faster, but harder to read; at 500 events the per-row loop is fast enough.
- **Risk:** the response adds `rejected` to the planned `{accepted, duplicates}`. A client that ignores it still works.

## 019 — Client timestamps may be at most 5 minutes in the future

- **Chosen:** `played_at` and `updated_at` come from the client (offline plays happened earlier than they arrive). They are accepted however old, but rejected if more than `MaxClockSkew` (5 min) ahead of the server.
- **Discarded:** trusting any timestamp. With `GREATEST` and last-write-wins, one wrong clock in 2030 would pin a collection at the top of the library, and freeze an episode's progress, until 2030.
- **Risk:** a phone with its clock set ahead by more than 5 minutes gets 400s until it fixes the clock.

## 020 — Episode progress: last write wins, the response is the stored value

- **Chosen:** `INSERT ... ON CONFLICT DO UPDATE ... WHERE stored.updated_at < new.updated_at`. Equal timestamps keep the stored row. The response is what is stored after the write, so a device that sends a stale position learns the newer one from another device. `position_ms` must be within `0..duration_ms`; tracks have no progress (they always start at 0).
- **Discarded:** the server's arrival time as the version: an offline phone syncing later would overwrite a newer position.
- **Risk:** it relies on client clocks; bounded by decision 019.

## 021 — Integration tests run in a throwaway schema

- **Chosen:** `internal/platform/dbtest` creates a schema per test in `TEST_DATABASE_URL` (the Makefile defaults it to `DATABASE_URL`), applies the `-- +goose Up` part of every migration, and drops the schema at the end. Tests never touch the dev tables and can run in parallel.
- **Discarded:** a separate test database (one more thing to create and migrate) and truncating the dev tables (it would wipe the seed).
- **Risk:** without `TEST_DATABASE_URL` the integration tests are skipped, and CI does not set it yet: phase 7 adds Postgres to CI.

## 022 — Deep starts in a collection use from_position, not OFFSET

- **Chosen:** `GET /collections/{id}?from_position=N` starts the first page at the first item whose `position` is at least `N` (`WHERE position > N-1`, the same keyset query as every page). Each item in a collection page now carries its `position`, so the client knows what to pass. Later pages use `next_cursor`; sending both is a `400 cursor_with_from_position`, and a value that is not plain digits is a `400 invalid_from_position`.
- **Discarded:** an index (`OFFSET N`): positions can have gaps, and `OFFSET` reads and drops every earlier row (the convention tests forbid it). Also discarded: letting the client build a cursor from a position: cursors are opaque.
- **Risk:** `position` is a sort key, not an index: with gaps, the 150th item is not at position 150. A deep link must store the item's `position`, not its row number.

## 023 — Imported songs: the item is created after ffmpeg, in one transaction

- **Chosen:** without `-item`, the transcoder reads duration, title and artist with ffprobe (flags override the tags), makes the item ID in Go (UUID v7, like the column default) because the HLS folder is named after it, transcodes, and only then creates the item, its asset and its collection entry in one transaction. A new collection entry goes after the last `position`, with the collection row locked so two imports cannot take the same one. If the save fails before `COMMIT`, the transaction rolled back and the HLS folder is removed. If `COMMIT` itself fails, the outcome is unknown (the server may have committed, or may still be committing), so the folder is kept and logged.
- **Discarded:** creating the item first and transcoding after: a failed or cancelled ffmpeg run would leave an item with no audio in the catalog. Also discarded: typing the duration by hand, which drifts from the audio.
- **Discarded:** checking whether the item exists after a failed `COMMIT` to decide the cleanup: a commit still in flight is not visible yet, so the check could delete the audio of an item that is saved a moment later.
- **Risk:** a crash between ffmpeg and the commit, a failed `COMMIT` that did roll back, or a failed cleanup (all logged with the folder path) leaves an HLS folder that no row points at. It is harmless (nothing serves it) and the next run with a new ID does not reuse it.

## 024 — Collection subtitle: two nullable columns, the date as YYYY-MM-DD

- **Chosen:** `collections.artist` (albums and podcasts) and `collections.release_date` (albums), both nullable because playlists have neither. `CollectionSummary` carries them on both screens, so the client builds "Album - Nirvana" or "Album - 26 Sep 1991" itself. `release_date` is a `date` and goes out as `"1991-09-26"`, never as a timestamp, so no time zone can move it to the day before. A `CHECK` refuses `infinity`, which pgx cannot scan.
- **Discarded:** a preformatted `subtitle` string: the two screens show different parts, and the format belongs to the client's locale. Also discarded: taking the artist from the tracks, which can have several.
- **Risk:** nothing forces a playlist to keep them empty. Only the seed and SQL write collections today; a `CHECK` is the next step if an API starts editing them.

## 025 — Offline downloads: one rendition, signed URLs, no DRM in v1

- **Chosen:** `GET /items/{id}/download?rendition=` reads the item's master playlist to find the rendition and its playlist to list the segments, and signs them all with one expiry from `DOWNLOAD_URL_TTL` (6 h). It uses the same `MEDIA_SECRET` as streaming, so `/media` serves the files unchanged. The client picks the rendition, like the quality setting of large streaming apps, and resumes an expired download by asking again.
- **Discarded:** a download that copies the whole folder (it would include renditions the client does not want) and a zip of the rendition (one stalled request restarts everything; segments resume one by one). Also discarded for v1: encrypted segments, offline licenses that expire unless the app checks in, and device limits. With the `X-User-ID` placeholder anyone can claim any user, so those limits would protect nothing.
- **Resume:** the response carries a `version`, the time the rendition playlist was written. Publishing again replaces the files under the same segment names, so a client that resumes with another `version` starts over instead of mixing old and new segments. A playlist over 1 MiB fails instead of coming back cut.
- **Risk:** a downloaded file is plain AAC in MPEG-TS and plays anywhere. Licenses and encryption are in the roadmap, after real authentication. The `version` relies on file times: a copy tool that keeps them could hide a new publish.

## 026 — CORS: an allowlist of origins, answered before the router

- **Chosen:** `httpx.CORS` wraps the router. A preflight from an origin in `CORS_ALLOWED_ORIGINS` gets 204 with `GET, POST, PUT`, `Content-Type, X-User-ID` and a 10-minute max age; the routes only declare GET, POST and PUT, so the mux alone would answer 405. Requests from an allowed origin get `Access-Control-Allow-Origin` with that origin, errors included, so the app can read the JSON error. The default is the Expo web dev server, `http://localhost:8081`.
- **Discarded:** `*` for the JSON API (any site could call it from a visitor's browser; with real authentication that matters) and a CORS library (about 50 lines of `net/http` do the job, and the conventions forbid HTTP frameworks). No `Access-Control-Allow-Credentials`: the API uses no cookies.
- **Errors:** a preflight from another origin gets 403 `origin_not_allowed` naming the setting, so a developer on a new port sees what to change in the API log. Other requests from unknown origins are served without the header, and the browser hides the response. Requests with no `Origin` (mobile apps, curl) are not affected.
- **Config:** the middleware compares the `Origin` header as text, so each entry must already be written the way browsers send it: lowercase scheme and host, an ASCII host (punycode for other letters), IP addresses in their shortest form, a plain port left out when it is the default, nothing after the host. The API refuses to start on any other spelling instead of blocking the client later. Checked against the URL parser of a browser engine (WHATWG `URL`) over 2,239 generated origins: both agree on all of them except hosts no page can have, such as invalid punycode (`xn--a.com`); those are left to the operator, like a misspelled domain. Every response carries `Vary: Origin`, even without an `Origin`, so no cache hands a response without the header to an allowed origin.
- **Media:** `/media` keeps `Access-Control-Allow-Origin: *`: the signed URL is the authorization, and players fetch segments without custom headers, so no preflight.

## 027 — Track covers: extracted at import, square, on a public route

- **Chosen:** each item gets its own cover. The transcoder (import and `-item`) finds the file's embedded picture with ffprobe (`attached_pic`), crops the center to a square, scales it to 600x600 and writes `cover.jpg` into the staging folder of the HLS package, before that folder replaces the live one: a failed or cancelled run leaves the previous audio and cover in place. `assets.artwork_path` stores it relative to `MEDIA_DIR`, like `manifest_path`. `PlayableItem` carries `artwork_url`, `{PUBLIC_BASE_URL}/artwork/{item_id}`, or `null` without a cover. A file without a cover is not an error, and a cover that fails to extract is logged and skipped: the audio still imports. `make transcode ITEM= IN=` extracts it again for items imported before.
- **Square crop:** the songs come with 16:9 or 4:3 video thumbnails, and lock screens and list rows show covers square. Cropping the center keeps the subject; letterboxing would add bars, and stretching would distort it. Done once at import, so the API only serves a file.
- **Public route:** `GET /artwork/{item_id}` needs no `X-User-ID`. The iOS lock screen (and the web client's `<img>`) fetch artwork on their own and cannot add headers, and a cover is not sensitive: it is the same picture for everyone. It answers `Cache-Control: public, max-age=86400` and reads only inside `{MEDIA_DIR}/{item_id}` through `os.Root`, like `/media`.
- **Discarded:** signed URLs like `/media` (they expire, so a cached URL on the lock screen or in the client's store breaks after an hour, for a file nobody needs to protect). Also discarded: serving the embedded picture on each request (ffmpeg per request) and reusing the collection's `artwork_url` (a playlist mixes songs with different covers).
- **Risk:** the URL does not change when a cover does, so after re-transcoding a client can show the old cover for up to a day. Anyone who knows an item ID can fetch its cover; IDs are UUID v7, and covers are not private.
