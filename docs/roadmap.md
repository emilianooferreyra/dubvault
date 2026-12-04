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

## Transcoding as a service (cloud)

**Today**: `cmd/transcoder` is a CLI run by hand, and media is served from local disk by Go.

**Goal**: upload → object storage → queue event → workers running the transcoder image → HLS to storage → CDN with signed URLs. Workers scale with the amount of incoming audio; the API never runs ffmpeg.

ffmpeg and ffprobe are not a cloud concern: they travel inside the transcoder image (previous entry), so any container service runs them at the pinned version. Storage only holds the generated HLS files.

**Recommendation (December 2026, check the prices again before starting):**

| Need | Recommended | Why |
|---|---|---|
| Store and serve audio | Cloudflare R2 | Egress is free on every plan, and egress is the cost that grows with every play. 10 GB/month free, with no expiry |
| Run the ffmpeg workers | Google Cloud Run | Runs the transcoder image as is and scales to zero: no cost while nothing is being transcoded |

| Provider | Strengths | Weaknesses |
|---|---|---|
| Cloudflare R2 | Free egress, permanent free tier, cheap storage | Cannot run ffmpeg. Native presigned URLs do not work on a custom domain and WAF HMAC validation needs a paid plan, so a Worker validates our `/media/{token}/{exp}/{item_id}/...` scheme (a port of `internal/playback/signer.go`) and reads from R2 |
| AWS (S3, SQS, ECS or Lambda, CloudFront, MediaConvert) | Everything in one place, native CloudFront signed URLs and cookies, most asked for in job offers | Egress is paid. New accounts get credits that expire after 6–12 months; set a budget alert on day one |
| Google Cloud (Storage, Pub/Sub, Cloud Run, Transcoder API) | Cloud Run fits the image, permanent free tier | Egress is paid (about USD 0.12/GB; only about 1 GB/month free) and Cloud CDN is not free |

Open decision: R2 plus Cloud Run is two providers (two accounts, two bills). All-AWS is one provider and more relevant for jobs, at a higher and less predictable cost.

To confirm before starting: whether R2 asks for a payment method on the free tier, the Workers free plan limits, and the current AWS free plan.

Depends on the transcoder image and on real uploads (out of scope for v1).

## Pre-commit hook

Run the convention rules on changed files before each commit (`golangci-lint run --new-from-rev=HEAD` and `go test ./internal/conventions`). CI already runs the full `make check`; this only gives earlier feedback.
