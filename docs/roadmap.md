# Roadmap

Work that is agreed but not scheduled yet. When a phase or a feature touches one of these topics, check its entry here: it may be the moment to do it. When an entry is done, remove it in the same pull request.

For the phases already planned, see **Status** in the [README](../README.md).

## Import real songs with their metadata

**Today**: `make transcode ITEM=<uuid> IN=<file>` only attaches audio to an item that already exists, such as a seed item. The title, artist and duration the client shows come from the seed, not from the audio.

**Goal**: load a real song so that what the app shows matches what it plays.

- The transcoder creates the playable item: title and artist from flags (`-title`, `-artist`) or from the file's tags.
- `duration_ms` comes from the audio itself (`ffprobe`), never typed by hand.
- Optionally, add the new item to a collection (`-collection <uuid>`).
- Audio files never enter git: the source stays outside the repository and `media/` is ignored.

## Collection subtitle: artist and release date

The interview mock shows "Album - Nirvana" in the library and "Album - 26 Sep 1991" on the detail screen. `collections` has no artist or release date, so the client cannot build that line. "Playlist - 393 songs" already works from `item_count`.

- Add `artist` (albums and podcasts) and `release_date` (albums) to `collections`, nullable because playlists have neither.
- Expose them in `CollectionSummary` (both screens use the subtitle). Keep it light: two short fields, no tracks.

## Offline downloads (save button)

The interview lists "Offline support (via save button)" as a non-functional requirement. The backend already handles the offline side of plays (late, batched, out of order). Downloading the audio itself is not designed or tested yet.

- Likely enough today: the client downloads one rendition (manifest and every segment) with the signed URLs from `/items/{id}/stream`, then plays the local files. Confirm that a full song downloads well within `MEDIA_URL_TTL`, and document the flow in the README.
- A download that starts close to expiry, or stalls, gets `403 url_expired` on the remaining segments. The client then asks `/items/{id}/stream` again and resumes with the new URLs, skipping the segments it already has. Document this recovery with the flow.
- Decide whether the client picks the rendition to download (for example 128k) or the API offers a download-specific response.
- Out of scope for v1: download limits per user and DRM for downloaded files.

## Start a collection from any position

"Play a collection from start/any index" works today: the client taps an item it already loaded and fetches the following pages with `next_cursor` to fill the queue. `PlayableItem` does not carry its `position`, so the client relies on the order of what it loaded.

- Open question: starting deep in a long collection without loading the earlier pages (a deep link, resuming a playlist, shuffle over every item). An optional `from_position` on `GET /collections/{id}` would cover it: the server starts the page there. Returning `position` on each item is not enough by itself, because cursors are opaque and only come from `next_cursor`, so a client cannot build one for a page it never loaded.
- Do it only if the client needs it.

## JSON bodies for router 404 and 405

`net/http` answers unknown routes (404) and wrong methods (405) with plain text. Every other error uses `{"error": {"code", "message"}}`. Wrap the mux so these two follow the same shape.

## CORS for a web client

`/media` allows any origin (the signed URL is the authorization). The JSON API does not send CORS headers yet, and `X-User-ID` is a custom header, so browsers send a preflight `OPTIONS` request first. Needed before the web build of the client calls the API.

## Client: confirm HLS playback per platform

For the Expo client (`dubvault-app`), test HLS early with a signed `manifest_url`:

| Platform | First option | If it fails |
|---|---|---|
| iOS | `expo-audio` (AVPlayer underneath) | `expo-video` (documents `contentType: 'hls'`) |
| Android | `expo-audio` (ExoPlayer underneath) | `expo-video`, or `react-native-audio-api` `StreamerNode` (Software Mansion, mobile only) |
| Web, Safari | native HLS in `<audio>` | |
| Web, Chrome and Firefox | not confirmed natively | `hls.js` |

## Transcoder Docker image (pinned ffmpeg)

**Today**: CI installs ffmpeg with `apt-get` on every run, and each machine has whatever ffmpeg version it has. A slow package mirror once held CI for minutes.

**Goal**: one image, built from a `Dockerfile` in this repository, with fixed ffmpeg and ffprobe versions and the transcoder binary. Published to GitHub Container Registry and used the same way in three places: locally, as the CI job container (no install per run), and by production workers.

- Rebuild and publish only when the `Dockerfile` changes.
- Needs no cloud account: GitHub Container Registry is enough.
- The cloud workers below run this same image.

## Cloud: uploads processed by workers (Cloudflare)

**Decision (December 2026):** Cloudflare for storage, delivery and workers, with Postgres hosted outside Cloudflare (Neon or Supabase). Scheduled after the mobile client.

**Why Cloudflare:** egress is free on every plan, and in streaming egress is the cost that grows with every play. R2 includes 10 GB/month free, with no expiry. Discarded: AWS (most complete, but egress is paid and the credits for new accounts expire) and Google Cloud (Cloud Run fits well, but egress is paid and Cloud SQL has no free tier).

**Goal:** the user uploads a song from the app and everything runs in the cloud. Nothing is transcoded on a developer machine.

```
1. App       → asks to upload → API (Go) returns a signed upload URL for R2
2. App       → uploads the file straight to R2 (it never goes through the API)
3. R2        → "new object" event → Queue
4. Queue     → consumer Worker → starts a Container from the transcoder image (ffmpeg + ffprobe)
5. Container → reads title, artist and duration with ffprobe, writes the HLS package to R2
6. Container → tells the API → item and assets rows created in Postgres
7. App       → plays through the usual signed URL; a Worker validates it and reads from R2
```

| Piece | Where | Cost |
|---|---|---|
| Audio storage and delivery | R2 | 10 GB/month free, free egress |
| Signed URL validation | Worker (a port of `internal/playback/signer.go`) | Free plan |
| "New audio" events | Queues, read by a consumer Worker | Free plan: 10,000 operations/day, 24 h retention |
| ffmpeg workers | Containers running the transcoder image | Workers Paid plan, USD 5/month with included usage. The one piece Cloudflare cannot run for free |
| API in Go | Containers (same plan) or another host | Decide when the API goes online |
| Postgres | Neon or Supabase, connected directly or through Hyperdrive | Free tiers. Cloudflare has no Postgres; D1 is SQLite and would mean rewriting every query |
| Transcoder image | GitHub Container Registry | Free |

**Code changes this needs:**

- Upload endpoint that returns a signed R2 upload URL (R2 speaks the S3 API).
- The transcoder reads from and writes to R2 instead of `MEDIA_DIR`, and creates the item from ffprobe metadata (see "Import real songs with their metadata").
- Queue consumer Worker: a queue cannot start a container by itself, it only delivers messages to a consumer Worker (or an HTTP pull consumer). The Worker receives each "new object" message and starts the transcoder Container for it.
- `/media` moves from the Go API to the Worker; the API only signs. `MEDIA_SECRET` is set as a secret on both.
- Migrations run with `goose` from CI against the hosted Postgres.

**To confirm against the official docs before starting:**

- R2 event notifications can feed a Queue (steps 3 and 4).
- Whether R2 asks for a payment method on the free tier.
- Containers limits (instance size, how long a job may run) for a full song.
- Current prices: these figures are from December 2026.

**Until then (no cost):** R2 for media, the Worker for signed URLs, Neon for Postgres, and the API on a developer machine is enough to build and test the client.

## Pre-commit hook

Run the convention rules on changed files before each commit (`golangci-lint run --new-from-rev=HEAD` and `go test ./internal/conventions`). CI already runs the full `make check`; this only gives earlier feedback.
