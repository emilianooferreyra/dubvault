# Dubvault

A music streaming backend in Go: a user's library, collections and items, play history, and HLS audio behind short-lived signed URLs.

*Dubplate* (an exclusive acetate cut for one DJ) + *vault*: it stores audio and gives controlled access to it.

It implements the backend that the mobile client from the mock interview ["Spotify App System Design"](https://www.youtube.com/watch?v=7To_oZqqWis) needs: a Library screen, a collection detail screen and a Player. The original diagram is in [`docs/reference/`](docs/reference/spotify-system-design-interview.excalidraw) (open it on excalidraw.com).

## Quick start

Requires Go 1.27+, Docker (Docker Desktop or colima), [`goose`](https://github.com/pressly/goose), `ffmpeg` and, to change queries, [`sqlc`](https://sqlc.dev).

```sh
cp .env.example .env   # then set MEDIA_SECRET: openssl rand -base64 48
make up                # Postgres 18 in Docker
make migrate           # apply db/migrations
make seed              # wipe the DB and load demo data
make run               # API on :8080
```

The seed creates one user, `00000000-0000-0000-0000-000000000001`, with two albums, a playlist and a podcast (50 items).

## A tour of the API

Every route except `/healthz`, `/media` and `/artwork` needs an `X-User-ID` header. `U` below is the demo user.

```sh
U="X-User-ID: 00000000-0000-0000-0000-000000000001"

# 1. Library, most recently played first. Pass next_cursor as cursor= for the next page.
curl -H "$U" "localhost:8080/me/library?sort=recent&limit=2"

# 2. A collection and its first items.
curl -H "$U" "localhost:8080/collections/<collection id>?limit=5"

# 3. Import a song (title and artist from its tags, or TITLE= and ARTIST=),
#    then ask for a signed stream URL and play it. The log prints the new item_id.
make import IN=~/Music/song.mp3 COLLECTION=<collection id>
curl -H "$U" localhost:8080/items/<item id>/stream
ffplay "<manifest_url from the response>"

# 4. Report a play. The collection moves to the top of the library.
curl -H "$U" -X POST localhost:8080/me/plays -d '{"events":[
  {"event_id":"<new uuid>","item_id":"<item id>","collection_id":"<collection id>","played_at":"2026-12-04T10:00:00Z"}]}'

# 5. Save an episode's position.
curl -H "$U" -X PUT localhost:8080/me/episodes/<episode id>/progress \
  -d '{"position_ms":120000,"updated_at":"2026-12-04T10:05:00Z"}'
```

| Method | Path | Returns |
|---|---|---|
| GET | `/healthz` | `{"status":"ok"}`, or 503 if Postgres is down |
| GET | `/me/library?sort=recent\|added&cursor=&limit=` | `{items: LibraryItem[], next_cursor}` |
| GET | `/collections/{id}?cursor=&limit=&from_position=` | `{summary, detail, items: PlayableItem[], next_cursor}`. `from_position` starts the first page at that position; each item carries its `position` and `artwork_url` |
| GET | `/items/{id}` | `PlayableItem`, with `progress_ms` for episodes and `artwork_url` (the item's own cover, or `null`) |
| GET | `/items/{id}/stream` | `{type: "hls", manifest_url, expires_at}` |
| GET | `/items/{id}/download?rendition=128k` | `{type: "hls", rendition, version, playlist_url, segments: [{path, url}], expires_at}`. URLs for an offline copy of one rendition |
| GET | `/media/{token}/{exp}/{item_id}/{file}` | HLS manifest and segments; the signed URL is the authorization |
| GET | `/artwork/{item_id}` | The item's 600x600 JPEG cover, `Cache-Control: public, max-age=86400`. No `X-User-ID`: lock screens fetch it without headers. `404 not_found` when the item has no cover |
| POST | `/me/plays` | Up to 500 play events, idempotent: `{accepted, duplicates, rejected}` |
| PUT | `/me/episodes/{id}/progress` | Last write wins; returns the stored `{position_ms, updated_at}` |

Errors always use one shape: `{"error": {"code": "...", "message": "..."}}`, including an unknown route (`404 route_not_found`) and a wrong method (`405 method_not_allowed`, with an `Allow` header). `limit` defaults to 20, max 100.

## How it works

### Library: keyset pagination, sorted on the server

The library changes while the user scrolls (a play moves a collection to the top), so pages use an opaque cursor, `base64url({sort, value, id})`, and `WHERE (value, id) < (cursor)`, never `OFFSET`. A row that moves never shows up twice, and the rows that don't move are never skipped. `sort=recent` lists listened collections first, then never-listened ones by `added_at` (two indexed queries, see decision 009).

### Playback: signed URLs, token in the path

`/items/{id}/stream` signs `HMAC-SHA256(MEDIA_SECRET, item_id|exp)` and returns `/media/{token}/{exp}/{item_id}/master.m3u8`. The player then fetches `64k/index.m3u8` and `64k/seg_000.ts` relative to the manifest, and those URLs keep the token because it is in the path (a query string would be lost). `/media` checks the signature and expiry, and reads files only inside `{MEDIA_DIR}/{item_id}` through `os.Root`.

```
client ── GET /items/{id}/stream ──▶ API: assets row + HMAC ──▶ {manifest_url, expires_at}
client ── GET /media/{token}/{exp}/{id}/master.m3u8 ──▶ API: verify, serve file
player ── GET .../{id}/128k/seg_000.ts (relative, same token) ──▶ API: verify, serve file
```

### Offline: download one rendition, play the local files

`/items/{id}/download?rendition=128k` returns the rendition's playlist and every segment it lists, signed with `DOWNLOAD_URL_TTL` (6 h by default, longer than streaming so a whole song downloads on a slow network). The client:

1. Saves `playlist_url` as `index.m3u8` and each segment under its `path`, all in one folder per item, and keeps `version`. The playlist names its segments relatively, so the local copy plays as it is.
2. If a URL answers `403 url_expired` (the download started near the expiry, or stalled), asks `/download` again. With the same `version`, it fetches only the segments it does not have yet. With another `version`, the audio was published again under the same segment names, so it deletes what it saved and starts over.
3. Plays the local `index.m3u8` and queues play events while offline; `/me/plays` accepts them late, in batches and out of order.

An unknown or missing `rendition` answers `400 invalid_rendition` with the ones the item has. The audio is not encrypted and downloads have no expiry or device limit: see decision 025.

### Plays: late, batched, out of order

A phone that was offline sends its plays later, in a batch, maybe twice. Each event has a client-made `event_id`: `ON CONFLICT DO NOTHING` makes retries harmless. `last_listened_at` only moves forward (`GREATEST`), and only for the collection the play came from, not every collection that has the track. Episode progress is last-write-wins by the client's `updated_at`. Client timestamps more than 5 minutes in the future are rejected.

### Audio: transcoded once, ahead of time

`cmd/transcoder` runs ffmpeg into three AAC renditions (64k, 128k, 256k) with 6-second segments and a master playlist, writes them to a temporary folder, swaps it into `media/{item_id}/`, and records it in `assets`. The player picks the rendition that fits the network. When the file has an embedded cover, it also writes `cover.jpg` next to the HLS files: the center of the picture cropped to a square and scaled to 600x600. `artwork_url` points to it through `/artwork/{item_id}`; a file without a cover leaves the item without artwork.

Without `-item` it imports a new song: ffprobe reads the duration and the title and artist tags (`-title` and `-artist` override them), and the item, its asset and, with `-collection`, its place at the end of that collection are saved in one transaction after ffmpeg succeeds. Audio files stay outside the repository; `media/` is ignored by git.

## Architecture

A modular monolith: one Go module, two binaries (`cmd/api` and `cmd/transcoder`), plus `cmd/seed`.

```
cmd/            api, transcoder, seed
internal/
  catalog/      library, collections, items (read side)
  playback/     signed stream URLs, the /media file server and /artwork
  plays/        play ingestion and episode progress (write side)
  pagination/   cursor encode/decode, limit parsing
  transcode/    ffmpeg wrapper: audio to HLS, embedded cover to a square JPEG
  db/           code generated by sqlc (do not edit)
  platform/     config, database pool, auth, HTTP helpers, health, test database
  conventions/  tests that enforce the repository's conventions
db/
  migrations/   goose
  queries/      hand-written SQL for sqlc
```

Each domain package has a `handler.go` (HTTP) and its service, and talks to the database through the generated `sqlc` code. Interfaces are small and defined by the consumer, so services can be tested with fakes.

| Choice | Why |
|---|---|
| `net/http` only, no framework | Go 1.22+ routes by method and path params; nothing hidden |
| Postgres + hand-written SQL with `sqlc` | Typed code, no ORM |
| `last_listened_at` in `user_library` | It is per user; a public playlist is shared by many users |
| Token in the media URL path, not the query | Relative segment URLs inherit the path |
| Plays written directly, behind a `Recorder` interface | v1 needs no queue; the interface lets a NATS/Kafka producer replace it |

Every trade-off has a short entry in [`docs/decisions.md`](docs/decisions.md): what was chosen, what was discarded and what can go wrong.

**In production**, a CDN would serve the media (CloudFront signed cookies, Cloudflare token auth) and audio would never go through the Go servers. v1 serves it from Go to keep the whole flow in one place. Auth is a placeholder (`X-User-ID`) isolated in `internal/platform/auth`, to be replaced by real tokens.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `DATABASE_URL` | required | Postgres connection |
| `MEDIA_SECRET` | required by the API | Signs media URLs; at least 32 bytes |
| `PUBLIC_BASE_URL` | `http://localhost:8080` | Base of `manifest_url` and `artwork_url`. On a phone, use the machine's LAN IP |
| `MEDIA_URL_TTL` | `1h` | How long a signed URL works |
| `DOWNLOAD_URL_TTL` | `6h` | How long the URLs of an offline download work |
| `CORS_ALLOWED_ORIGINS` | `http://localhost:8081` | Browser origins allowed to call the API, comma-separated, written as browsers send them (lowercase `scheme://host[:port]`, punycode for non-ASCII hosts, no default port). The default is the Expo web dev server |
| `MEDIA_DIR` | `./media` | HLS output, one folder per item |
| `FFMPEG_PATH` | `ffmpeg` | ffmpeg binary for the transcoder |
| `FFPROBE_PATH` | `ffprobe` | ffprobe binary the transcoder reads tags and duration with |
| `HTTP_ADDR` | `:8080` | Listen address |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `SHUTDOWN_TIMEOUT` | `10s` | Grace period for in-flight requests |

## Development

| Command | What it does |
|---|---|
| `make check` | Lint (convention rules) and tests. CI runs it on every pull request |
| `make test` | All tests. Integration tests use the local Postgres |
| `make lint` | `golangci-lint run` (2.15+) with `.golangci.yml` |
| `make import IN=<file> [TITLE=] [ARTIST=] [KIND=episode] [COLLECTION=<uuid>]` | Create a new item from a song (tags and duration via ffprobe), transcode it, and optionally append it to a collection |
| `make transcode ITEM=<uuid> IN=<file>` | Transcode audio for an existing item in `media/{item_id}/` and record it in `assets`. Also extracts the cover again, so running it on items imported before covers existed gives them one |
| `make sqlc` | Regenerate `internal/db` from `db/queries` |
| `make migrate-down` | Roll back the last migration |
| `make down` | Stop Postgres (data stays in the volume) |

### Tests

| Kind | What it covers | Needs |
|---|---|---|
| Unit | Cursors, limits, URL signing, config, handlers with fakes, ffmpeg arguments | Nothing |
| Integration | Library order and pagination with no duplicates or gaps (also while a collection moves up), collection paging, play idempotency, late and out-of-order plays, progress last-write-wins | Postgres (`make up`) |
| Transcode | A real ffmpeg run on a generated tone, and ffprobe reading its tags and duration | `ffmpeg`, `ffprobe` |
| Conventions | Rules a linter cannot check (no `OFFSET`, routes declare their method, package names) | Nothing |

Each integration test runs in its own throwaway schema, so it never touches the seeded data. They are skipped locally when `TEST_DATABASE_URL` is unset (`make test` sets it), and fail in CI if it is missing.

The [conventions](docs/conventions.md) (no ORM, `log/slog`, JSON errors, keyset pagination...) are checked, not only written: `make check` fails when code breaks one, and the message links to the rule.

## Status

All seven planned phases of v1 are done: setup, schema and seed, catalog, transcoder, playback, plays, and tests and docs. Agreed work that is not scheduled yet (offline licenses, the transcoder Docker image...) is in [`docs/roadmap.md`](docs/roadmap.md). The mobile client is next, in a separate repository.

## Out of scope for v1

DRM, a real CDN, real auth, search, recommendations, queues (Kafka/NATS), playlist editing through the API, and uploads over HTTP (audio is loaded with the CLI).
