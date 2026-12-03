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

## Pre-commit hook

Run the convention rules on changed files before each commit (`golangci-lint run --new-from-rev=HEAD` and `go test ./internal/conventions`). CI already runs the full `make check`; this only gives earlier feedback.
