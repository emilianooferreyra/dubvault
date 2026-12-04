# Dubvault

Backend de streaming de música en Go. Proyecto propio de Emiliano (fullstack, 5 años, TS/Node/NestJS/Postgres, aprendiendo Go).

**Nombre:** *dubplate* (acetato exclusivo que se cortaba un DJ) + *vault* (bóveda). El sistema guarda audio y da acceso controlado con URLs firmadas que expiran.

## Origen

Inspirado en el mock interview "Senior iOS Engineer Mock Interview – Spotify App System Design" (Andrey Tech, YouTube `7To_oZqqWis`). En el video se diseña el **cliente iOS** de un Spotify simplificado con tres pantallas: Library, detalle de colección y Player. Este repo implementa **el backend** que ese cliente necesita.

Conceptos que vienen del video y hay que respetar:
- Library con dos órdenes: `recent` (último escuchado) y `added` (fecha de agregado).
- **Paginación por cursor**, no por offset, porque la library cambia mientras el usuario scrollea.
  Enforced by: go test · TestQueriesDoNotUseOffset (only in db/queries)
- **El sort se hace en el backend.** Ordenar en el cliente sobre una lista paginada rompe el orden.
- `CollectionSummary` liviano (sin tracks) separado de `CollectionDetail`.
- `PlayableItem` genérico: `track` (siempre arranca de 0) o `episode` (retoma el progreso).
- Streaming con **HLS** y adaptive bitrate. El cliente recibe `manifest_url` + `expires_at`, con URLs de vida corta.
- "Last listened" se actualiza **solo en la colección desde la que se reprodujo**, no en todas las que contienen el tema.
- Soporte offline del lado del cliente: los plays llegan **en batch, tarde y desordenados**.

## Cómo trabajar en este repo

- Emiliano quiere **entender y controlar todo**: nada de magia, nada de ORM, nada de frameworks opacos. Explicá las decisiones no obvias.
  Enforced by: golangci-lint · depguard no-orm-or-http-framework (only the ORMs and HTTP frameworks it lists)
- Trabajá **por fases** (ver Plan). Al terminar cada fase: que compile, que pasen los tests, y un resumen corto de qué se hizo.
- Go idiomático: paquetes cortos en minúscula, errores explícitos, `context.Context` en todo lo que toque I/O, `log/slog`.
  Enforced by: go test · TestPackageNamesAreLowercase (only lowercase package names)
  Enforced by: golangci-lint · depguard slog-only (only log/slog over the log package)
  Enforced by: golangci-lint · noctx (only stdlib I/O calls that have a context variant, outside tests)
- Config por variables de entorno. Sin secretos en el repo (`.env.example` sí).
- Comunicación con Emiliano en español rioplatense. El código y los comentarios, en inglés.
- **Al cerrar cada fase, recorré el data flow de punta a punta** con un request real (por ejemplo: `POST /me/plays` → transacción → `GREATEST` → `GET /me/library?sort=recent` devuelve el nuevo orden). Fue la mejora principal del feedback de la entrevista: recorriendo el flujo aparecen las piezas que faltan.
- Cada decisión con trade-off va como entrada corta en `docs/decisions.md` (qué se eligió, qué alternativa se descartó y por qué, qué puede fallar). Ejemplos: token en el path vs en la query, Go sirviendo media vs CDN, escritura directa vs cola.
- **Backlog en `docs/roadmap.md`.** Al arrancar y al cerrar cada fase, revisalo: si lo que se hizo toca alguna entrada, mencionala (o resolvela y sacala en el mismo PR). Lo nuevo que se acuerde y no se haga ahora va ahí, no solo en memoria.

## Referencia visual

`docs/reference/spotify-system-design-interview.excalidraw` es el diagrama original de la entrevista (cliente iOS + feedback). Se abre en excalidraw.com → Abrir. Sirve para ver qué espera el cliente de esta API. **No es la arquitectura del backend.**

## Stack

- Go (última estable), un solo módulo.
- HTTP: `net/http` stdlib con routing por método y path params (Go 1.22+). Sin framework.
  Enforced by: go test · TestRoutesDeclareMethod (only the HTTP method in literal route patterns)
- Postgres 18 con `pgx/v5` y **`sqlc`** (SQL escrito a mano, código tipado generado).
- Migraciones: `goose`.
- `ffmpeg` para transcodear a HLS.
- `docker compose` para Postgres local.
- Tests: `testing` stdlib e integración contra Postgres real (docker).

## Arquitectura

**Monolito modular**: un módulo y dos binarios. No hay microservicios en la v1.

```
dubvault/
├── cmd/
│   ├── api/            # HTTP server
│   ├── transcoder/     # CLI: audio -> HLS (multi-bitrate)
│   └── seed/           # datos de prueba
├── internal/
│   ├── catalog/        # library, collections, items (lectura)
│   ├── playback/       # stream info + firma/verificación de tokens + serving de /media
│   ├── plays/          # ingesta de escuchas + progreso de episodios
│   ├── transcode/      # wrapper de ffmpeg
│   ├── platform/       # db pool, config, http helpers, middleware (auth, logging, errors)
│   └── pagination/     # encode/decode de cursores
├── db/
│   ├── migrations/
│   ├── queries/        # .sql para sqlc
│   └── sqlc.yaml
├── media/              # salida HLS local (gitignored)
├── docker-compose.yml
├── Makefile
└── .env.example
```

Cada paquete de dominio tiene su `handler.go` (HTTP), `service.go` (lógica) y usa el código de `sqlc` directamente. Si un service necesita testearse sin DB, usá interfaces chicas definidas **en el consumidor**.

## Modelo de datos (v1)

```sql
users            (id uuid pk, created_at)
playable_items   (id uuid pk, kind text check (kind in ('track','episode')),
                  title, artist, duration_ms int, created_at)
collections      (id uuid pk, type text check (type in ('playlist','album','podcast')),
                  title, description, notes, artwork_url, owner_id uuid null, item_count int, updated_at)
collection_items (collection_id, item_id, position int, added_at,
                  pk (collection_id, position))
user_library     (user_id, collection_id, added_at, last_listened_at null,
                  pk (user_id, collection_id))
assets           (item_id pk, manifest_path text, renditions jsonb, created_at)
plays            (event_id uuid pk, user_id, item_id, collection_id null,
                  played_at timestamptz, received_at)
episode_progress (user_id, item_id, position_ms int, updated_at,
                  pk (user_id, item_id))
```

Índices clave:
```sql
CREATE INDEX ON user_library (user_id, last_listened_at DESC NULLS LAST, collection_id DESC);
CREATE INDEX ON user_library (user_id, added_at DESC, collection_id DESC);
```

`last_listened_at` vive en `user_library` (relación usuario ↔ colección), **no** en `collections`, porque una playlist pública la comparten muchos usuarios.

## API (v1)

Auth en la v1: **placeholder**. Un middleware lee `X-User-ID` (uuid) y lo pone en el context. Dejalo aislado para reemplazarlo después por JWT.

| Método | Path | Qué hace |
|---|---|---|
| GET | `/me/library?sort=recent\|added&cursor=&limit=` | Library paginada: `{items: LibraryItem[], next_cursor}` |
| GET | `/collections/{id}?cursor=&limit=&from_position=` | `{summary, detail, items: PlayableItem[], next_cursor}`. `from_position` arranca la primera página en esa posición |
| GET | `/items/{id}` | Metadata del ítem (para deep links). Si es episode, incluye `progress_ms` |
| GET | `/items/{id}/stream` | `{type: "hls", manifest_url, expires_at}` |
| GET | `/media/{token}/{exp}/{item_id}/...` | Sirve el manifest y los segmentos si el token es válido |
| POST | `/me/plays` | Batch de eventos de escucha (idempotente) |
| PUT | `/me/episodes/{id}/progress` | `{position_ms, updated_at}`, last-write-wins por `updated_at` |
| GET | `/healthz` | Health check |

Formas de respuesta (alineadas con el diagrama de la entrevista):
- `LibraryItem = {collection: CollectionSummary, added_at, last_listened_at}`
- `CollectionSummary = {id, type, title, item_count, artwork_url}`. Liviano, sin tracks. Se reusa en library y en detalle.
- `CollectionDetail = {description, notes}`. Metadata extra solo para la pantalla de detalle.
- `PlayableItem = {id, kind: "track"|"episode", title, artist, duration_ms, progress_ms?, position?}` (`position` solo en las páginas de una colección)

Diferencia deliberada con el diagrama: allá `lastListenAt` estaba en `CollectionSummary`. Acá vive en `LibraryItem`/`user_library`, porque es un dato **por usuario** y no de la colección.

Errores con formato JSON consistente: `{"error": {"code": "...", "message": "..."}}`.
Enforced by: golangci-lint · forbidigo http.Error (only handlers that answer with http.Error)

### Paginación keyset
- Cursor **opaco**: `base64url(json{v: <valor del sort>, id: <uuid>})`.
- `sort=recent`: `WHERE (last_listened_at, collection_id) < ($v, $id) ORDER BY last_listened_at DESC, collection_id DESC`. Hay que resolver los `NULL` (colecciones nunca escuchadas): van al final, ordenadas por `added_at`. Documentá la decisión.
- `sort=added`: lo mismo sobre `added_at`.
- `limit` por defecto 20, máximo 100.
- El cursor no se guarda en la DB, es efímero (igual que en el video).

### Playback y URLs firmadas
- Sin CDN en la v1: los archivos HLS están en `./media/{item_id}/` y los sirve el propio Go.
- **El token va en el PATH, no en la query.** Los segmentos HLS se piden con URLs relativas al manifest, y una query string no se hereda; el path sí. Esquema:
  - `exp` = unix timestamp (TTL configurable, por defecto 1h)
  - `token` = `base64url(HMAC-SHA256(secret, item_id + "|" + exp))`
  - URL: `/media/{token}/{exp}/{item_id}/master.m3u8`
- El handler de `/media` valida el token con `hmac.Equal`, valida que `exp` no esté vencido, previene path traversal y sirve el archivo con el `Content-Type` correcto (`application/vnd.apple.mpegurl` para `.m3u8`).
- Nota para el README: en producción esto lo haría la CDN (signed cookies de CloudFront o token auth de Cloudflare) y **el audio nunca pasaría por los servers de Go**.

### Ingesta de plays
```json
POST /me/plays
{"events": [{"event_id": "uuid", "item_id": "uuid", "collection_id": "uuid|null", "played_at": "RFC3339"}]}
```
- `INSERT ... ON CONFLICT (event_id) DO NOTHING`, porque el cliente reintenta.
- Si viene `collection_id` y está en la library del usuario: `UPDATE user_library SET last_listened_at = GREATEST(COALESCE(last_listened_at, '-infinity'), $played_at)`. Así los eventos viejos que llegan tarde no pisan a los nuevos.
- Todo el batch en una transacción. Respuesta: `{accepted, duplicates}`.
- Tope de batch: 500 eventos.
- A escala esto iría a una cola (NATS/Kafka) con un consumer que escriba por lotes. En la v1 se escribe directo, pero dejá el service con una interfaz que permita cambiarlo.

## Transcoder

`cmd/transcoder -item <uuid> -in <archivo.mp3>`:
1. Corre ffmpeg y genera HLS VOD con 3 renditions AAC (64k / 128k / 256k), segmentos de unos 6s y un `master.m3u8`.
2. Escribe en `./media/{item_id}/`.
3. Hace upsert en `assets`.

Comando de referencia (ajustalo si hace falta y explicá los cambios):
```sh
ffmpeg -i in.mp3 -vn \
  -map 0:a -map 0:a -map 0:a \
  -c:a aac -b:a:0 64k -b:a:1 128k -b:a:2 256k \
  -f hls -hls_time 6 -hls_playlist_type vod \
  -hls_segment_filename "out/%v/seg_%03d.ts" \
  -master_pl_name master.m3u8 \
  -var_stream_map "a:0 a:1 a:2" \
  out/%v/index.m3u8
```
Usá `exec.CommandContext` y capturá stderr para los errores.
Enforced by: golangci-lint · forbidigo exec.Command

## Plan para hoy (en fases)

1. **Setup**: `go mod init`, docker-compose con Postgres, Makefile (`up`, `migrate`, `sqlc`, `run`, `test`), config, `/healthz`.
2. **Migraciones + sqlc + seed**: el seed crea 1 usuario, 3–4 colecciones (playlist, álbum, podcast) y unos 50 ítems.
3. **Catalog**: library con keyset (los dos sorts), collections paginadas, items.
4. **Transcoder**: CLI funcionando con un mp3 de prueba.
5. **Playback**: `/items/{id}/stream` y `/media/...` con firma. Probar que el HLS reproduzca, por ejemplo con `ffplay` o Safari sobre la URL firmada.
6. **Plays**: ingesta idempotente, `GREATEST`, progreso de episodios.
7. **Tests + README**: unit tests de cursor y de firma/verificación de tokens; integración de library (orden y paginación sin duplicados ni huecos) y de plays (idempotencia y eventos fuera de orden). El README explica la arquitectura y las decisiones.

## Fuera de alcance (v1)

DRM (FairPlay), CDN real, auth real, búsqueda, recomendaciones, colas (Kafka/NATS), likes y creación de playlists desde la API, uploads por HTTP (se carga por CLI).

## Después (mañana)

Cliente mobile con **Expo** (React Native): Library → Collection → Player, consumiendo esta API y reproduciendo el HLS firmado. Fuera del scope de este repo, que irá en `dubvault-app`.
