# Architecture

VVMDM is a self-hosted media data management (MDM) system: it indexes video
files on local storage and plays them back in a browser. This document is the
map of its parts, their boundaries and the rules that hold across them; the
detail of each part lives in the document the [subsystem map](#subsystem-map)
links. The stack choice is in
[tech-stack-selection.md](docs/design-docs/tech-stack-selection.md).

## System and where it runs

One Go process serves the embedded React SPA, the JSON API and byte-range video
streaming, backed by SQLite and by video files on a mounted volume, and ships
as one container. `ffmpeg`/`ffprobe` run as child processes, started by a job
worker or by the request that needs them. Multi-user support is not built yet.
The same binary also ships as the Windows desktop app `VVMDM.exe`
([windows-app.md](docs/design-docs/windows-app.md)).

The diagram shows the parts of the process and what each one reads or writes.

```mermaid
flowchart LR
  browser[Browser SPA] -->|/api and SSE| http[HTTP layer]
  ext[External clients] -->|/api/v1 and MCP| http
  http --> app[Application layer]
  http -->|merged reads, forwarding| peer[Peer client]
  app --> peer
  peer -->|/api with peer credential| other[Paired VVMDM]
  http --> store[Store]
  http --> mediafs[File access]
  http -->|live transcoding| media[Media and ffmpeg]
  app --> scanner[Scanner]
  app --> watcher[Folder watcher]
  app --> media
  app --> artifacts[Generated files]
  app --> store
  workers[Job workers] -->|claim and run| app
  scanner --> store
  store --> sqlite[(SQLite)]
  store -->|after commit| bus[Event bus]
  app --> bus
  bus --> http
  bus --> workers
  bus -->|artifact removal| app
  scanner --> disk[(Media files)]
  watcher -->|directory entries| disk
  mediafs --> disk
  media --> disk
  artifacts --> gendisk[(Data directory)]
```

## Intended dependency direction

Imports point one way, from `cmd` through the `internal/` packages to
`internal/domain`, which depends on nothing in the repository.

```mermaid
flowchart LR
  cmd[cmd/mdm] --> app[internal/app]
  cmd --> adapters[Adapters]
  cmd --> bus[internal/eventbus]
  cmd --> desktop[internal/desktop]
  app --> domain[internal/domain]
  adapters --> domain
  bus --> domain
  desktop --> domain
```

| Layer | Packages | Owns | Must not import |
| --- | --- | --- | --- |
| Domain | `internal/domain` | Value types and pure rules, including the business rules the store enforces | `net/http`, `database/sql`, `os`, `os/exec`, the SQLite driver, any other `internal/*` package |
| Application | `internal/app` | The use cases (scans, auto-import, ingest, catalog, media folders, encoder choice, authentication, auto-tagging, duplicate judging, the assistant) | `net/http`, `database/sql`, `os/exec`, the SQLite driver, any `internal/*` package except `internal/domain` and `internal/faceproto` |
| Adapters | `internal/httpapi`, `store`, `media`, `artifacts`, `mediafs`, `opener`, `scanner`, `watcher`, `jobs`, `password`, `ollama`, `comfyui`, `wasmplugin`, `faceruntime`, `peer` | Talking to the outside world | Each other and `internal/app` |
| Beside the adapters | `internal/eventbus`, `internal/desktop` | In-process event delivery; the desktop app's OS side | Imported by `cmd/mdm` only |
| Shared protocol | `internal/faceproto` | The messages `mdm` and the face helper exchange; `internal/app` and `internal/faceruntime` import it | Anything outside the standard library |
| Face helper | `cmd/mdm-face`, `internal/faceinfer` | The second binary ([face-recognition.md](docs/design-docs/face-recognition.md)) | Any package of this repository except `internal/faceinfer` and `internal/faceproto` |

`internal/app` reaches storage, `ffmpeg` and generated files only through
interfaces it declares, so its unit tests run without SQLite, `ffmpeg` or an
HTTP server.

golangci-lint enforces these rules in CI ([.golangci.yml](.golangci.yml)), and
each rule's message names its reason and document, so a violation explains
itself in the `task lint` output. depguard denies the whole `internal/` prefix
and allows the packages above, so a new package or subpackage is covered
without a config change. Sibling packages' test files are exempt, because an
external `package x_test` imports its own package; the `internal/domain` and
`internal/app` rules cover their tests too, except the tests of the domain's
test-only subpackages, which read fixture files. Three adapters also import a
subpackage, and the rest of the repository has rules of its own.

| Rule | Files | Allowed |
| --- | --- | --- |
| Generated code | `internal/httpapi` | `internal/httpapi/gen`, `internal/httpapi/extgen` |
| Peer decoding | `internal/peer` | `internal/httpapi/gen` (below) |
| Broadcast metadata | `internal/media` | `internal/media/arib` |
| SQL stays in the store | Every file except the composition tests in `cmd/mdm` | `database/sql` and the SQLite driver only in `internal/store` |
| Password hashing | Every file | `crypto/pbkdf2` and `golang.org/x/crypto/{argon2,bcrypt,scrypt,pbkdf2}` only in `internal/password` |
| Logging | Non-test files outside `scripts/` | The `log` package only in `cmd/mdm-face`; the rest use `log/slog` |

forbidigo keeps calls with the package that owns them in product code, which
excludes tests and `scripts/`.

| Call | Allowed in |
| --- | --- |
| `exec.Command`, `exec.CommandContext` | `media.Command`, `internal/opener` |
| `os.Getenv`, `os.LookupEnv`, `os.Environ` | The `cmd/mdm` server and desktop entry points, `internal/opener` |
| `http.DefaultTransport` | `internal/faceruntime`, which clones it for downloads |
| `http.DefaultClient`, `http.Get`, `http.Head`, `http.Post`, `http.PostForm` | Nowhere |
| `eventbus.On`, `Bus.Subscribe` | `cmd/mdm/events.go`, `internal/eventbus` |
| `os` functions that create, write or remove files | Any package but `internal/app` |

`web/embed.go` is the one deliberate exception: Go's embed directive cannot
reference a parent directory, so the declaration that pulls `web/dist` into the
binary lives next to the SPA, and `internal/httpapi` consumes it as an `fs.FS`.
`internal/peer` imports the generated types under `internal/httpapi/gen`, never
`internal/httpapi` itself: it decodes the paired VVMDM's answers in the screen
API's own shapes ([peer-library.md](docs/design-docs/peer-library.md)).

## Composition root

`cmd/mdm` reads the configuration, creates the adapters and the
application-layer values, wires them together, and starts and stops them; it
holds no use case of its own. Its host commands are thin compositions of the
same packages: `mdm account` over `internal/store`, and `mdm plugin pack` and
`mdm plugin run` over `internal/wasmplugin` and the `internal/domain` rules,
which open no database. Each consuming package declares the interfaces it
needs, and the values crossing them (`domain.VideoFile`, `domain.Job`,
`domain.VideoQuery`, …) live in `internal/domain`, so neither side imports the
other. [`cmd/mdm/events.go`](cmd/mdm/events.go) is the only place that
registers event subscribers, so adding one touches only the subscriber and that
file.

Startup prepares storage and background work before the listener opens; the
order, the recovery of an interrupted run and the shutdown order are in
[process-lifecycle.md](docs/design-docs/process-lifecycle.md).

```mermaid
flowchart LR
  cfg[Check settings and ffmpeg] --> db[Open and migrate SQLite]
  db --> keys[Refresh derived keys]
  keys --> rec[Recover interrupted run]
  rec --> work[Start workers]
  work --> http[Listen for HTTP]
```

## Cross-cutting invariants

**The domain decides, the store enforces.** `internal/domain` holds rules such
as which queued job may be claimed or whether a media folder may be added;
`internal/store` translates them into SQL and re-reads their inputs inside its
transaction. Database constraints (one running scan, one unfinished job per
kind and video) are the final guard against races.

**Store roles.** `store.DB` opens SQLite, runs migrations and hands out role
types (`IngestStore`, `LibraryStore`, `TagStore`, `CreditStore`, `AuthStore`,
…). Each business operation belongs to exactly one role, so calling it through
the wrong role does not compile. No role calls another role's public methods; work that
spans roles runs in one transaction through package-private helpers. SQL never
leaves `internal/store`. Writes go through one writer connection; reads that
every request makes (the session, the peer credential and links, a video by
id) use the read pool with prepared statements kept per query text, so they
neither queue behind a write nor parse their SQL again.

**Events after commit.** The store publishes a domain event only after its
transaction commits, never from one that rolled back. Publishers do not know
their subscribers, and `internal/eventbus` gives each subscriber its own
goroutine and queue, so a slow or panicking subscriber never stalls a commit, a
worker or a scan.

**One owner for opening files.** `internal/mediafs` alone decides whether a
file may be opened: inside a registered media folder, after resolving symbolic
links, and a regular file. Streaming, live transcoding, subtitles, opening in
the default app, the directory picker, the import stages, the backfills, the
search index's keyframe read (`frame_index`) and face analysis all go through it, and a location that fails the check is
answered like a missing file.

**One owner for generated files.** `internal/artifacts` alone places, publishes,
opens and removes thumbnails, seek sprites and hover previews. A file becomes
visible only when complete (it is generated under `.tmp` and renamed into
place), and it is removed only when the last video referencing its content goes.
It also holds image search uploads, each removed when its request ends.

**User data survives a rebuild.** Playback positions, watch history, tags,
public flags, favorites, playlist items, groups and their items, smart
folders, owner edits, applied thumbnail images, work information, the pairs of
videos the owner marked as different, removed from a version bundle or held
back from automatic judging, and the activity log are keyed by values a rescan
reproduces (the content key, a version bundle's key, a folder's absolute path,
a virtual video's key) or by their own ids, never by `videos.id`, and carry no
foreign key to `videos`. A virtual video, a video with no file, is user data;
its location-less `videos` row is recreated from it at startup and is never
swept as an orphan
([catalog organization](docs/design-docs/catalog-organization.md#identity-and-recovery)).
People and organizations are entities with ids of their own that
work information refers to. Which tables are rebuildable is in
[Data and recovery](docs/how-to/running-vv.md#data-and-recovery).

**Every read knows its viewer.** Each store read that returns videos, locations
or folders takes a `domain.Audience`: a role and a folder scope, whose zero
value is the guest with this node's media-folder switches. Lists, searches,
counts and folder reads leave a switched-off folder's videos out; reads by id,
scans and jobs do not
([media-folder-switches.md](docs/design-docs/media-folder-switches.md)). The HTTP
layer classifies every request at its outermost layer, before routing, by path
into bearer, anyone, guests too or owner only, matching each operation's
`security` in `api/openapi.yaml` (a Go test checks that). Hidden videos answer
the same `404` as missing ones. A paired VVMDM's request carries the peer
credential and the viewer's audience, so the paired node filters before paging
too ([authentication.md](docs/design-docs/authentication.md#paired-vvmdm)).

**Remote ids carry an offset.** An id at or above `2^40` in the screen API
names an entity of a VVMDM this node reads: `id div 2^40` is the slot of that
link, and the link's own id is the value minus `slot × 2^40`. Local ids stay
below `2^40`, and the HTTP layer forwards such a request to the link of that
slot instead of reading the store, or answers `404` when no link holds the
slot ([peer-library.md](docs/design-docs/peer-library.md#remote-ids)). The one
local table naming a link's entities is `peer_media_folders`, the snapshot of
its media folders with this node's switches, deleted with the link
([media-folder-switches.md](docs/design-docs/media-folder-switches.md#a-links-folders-keep-their-switches-on-the-reading-node));
pairing and unpairing change no other user data.

**Only a scan walks the media folders.** Only a scan reads the media folders'
trees and identifies their files, and only a user-started scan walks them
whole. Outside a scan a file is opened only for one known video, through
`internal/mediafs`: playback, live transcoding, the import stages that read
the file (probe, thumbnail, seek sprites, preview), the backfills that re-read
it and face analysis, which needs full frames. The folder watcher (`internal/watcher`) reads directory entries
only, to place a watch on each directory, and never opens a file. The folder index (the
folder names above each video), the folder members of automatic groups, folder
browsing and the import status are derived from SQLite, never from the
filesystem.

## Queue workers

Ingest, auto-tagging, face, duplicate-judging and backfill jobs run under one
scheduler that grants each job its kind's CPU, classifier and face lane slots
and read slots of its disk, taking disks in turn, so several jobs and disks run
at once, and skips the kinds of a feature that is off
([job-scheduling.md](docs/design-docs/job-scheduling.md)). Every other
background queue has one worker that takes one item at a time. The waiting is
shared: `jobs.Loop` runs a worker's or the scheduler's step, then sleeps as the
step asks (`domain.WorkerWait`) until a wakeup ends the wait. A job handler
(`AutoTagger.HandleJob`, `FaceRecognizer.HandleJob`, `VersionJudge.HandleJob`)
does the work and wakes its loop through the `Wake`
function `cmd/mdm` passes in, so the application layer never imports the loop.


| Step result | The loop |
| --- | --- |
| `WorkerNext` | Steps again at once |
| `WorkerIdle` (an empty queue, the feature off) | Waits for a wakeup |
| `WorkerRetry` (a failure that may pass) | Waits 5 seconds or for a wakeup |
| Any other positive wait (the next scheduled retry) | Waits that long or for a wakeup |

The loop steps once at startup, so work left from before a restart resumes,
and stops when its context ends.

## Subsystem map

| Package | Owns | Detail |
| --- | --- | --- |
| `internal/scanner` | Walking the media folders and identifying files by content, so a move or rename keeps the video | [catalog-organization.md](docs/design-docs/catalog-organization.md) |
| `internal/watcher`, `internal/app` (`AutoImport`) | Folder change notifications as changed directories; the dirty set, the quiet and settle waits and the watch scans that import them | [folder-watching.md](docs/design-docs/folder-watching.md) |
| `internal/jobs`, `internal/app` (`Ingest`, `Scans`) | One scheduler that grants every ingest stage from shared CPU slots and per-disk read slots over the persistent job queue, and the wait loop every queue worker runs on; import progress and issues | [import-pipeline.md](docs/design-docs/import-pipeline.md), [job-scheduling.md](docs/design-docs/job-scheduling.md), [Queue workers](#queue-workers) |
| `internal/app` (`BackgroundPause`), `internal/jobs` (`Hold`, `Release`) | The owner's switch that pauses and resumes the scheduled jobs and the scans, saved across restarts | [background-pause.md](docs/design-docs/background-pause.md) |
| `internal/media` | `ffprobe`/`ffmpeg` runs: metadata, thumbnails, seek sprites, previews, fingerprints | [seek-sprite-generation.md](docs/design-docs/seek-sprite-generation.md), [catalog-organization.md](docs/design-docs/catalog-organization.md) |
| `internal/artifacts` | Paths, publication and removal of generated files under `MDM_DATA_DIR/thumbnails` | [`internal/artifacts`](internal/artifacts) |
| `internal/app` (`ImageSearch`), `internal/store` (`video_search_index`), `internal/media`, `internal/artifacts` (`SearchUploads`) | Image search: a keyframe hash index per content, matching an uploaded image or video against it in memory under the owner's audience, and holding a video query under `MDM_DATA_DIR/search-uploads` only for its request | [image-search.md](docs/design-docs/image-search.md) |
| Live transcoding (`internal/media`, `internal/httpapi`) | Request-scoped fragmented MP4, seek, encoder choice and quality | [live-transcode-seek.md](docs/design-docs/live-transcode-seek.md), [hardware-encoding.md](docs/design-docs/hardware-encoding.md), [playback-quality.md](docs/design-docs/playback-quality.md) |
| `internal/store` | SQLite schema, migrations, role types, search keys | [catalog-organization.md](docs/design-docs/catalog-organization.md) |
| `internal/httpapi` | Screen API, `/api/events`, authentication boundary, gzip for JSON and screen files when the client accepts it | [authentication.md](docs/design-docs/authentication.md), [i18n.md](docs/design-docs/i18n.md) |
| External API and MCP (`internal/httpapi`) | `/api/v1` and `/mcp` behind bearer tokens | [external-api.md](docs/how-to/external-api.md) |
| Sidecar subtitles (`internal/httpapi`, `internal/media`) | Finding sidecar files per request and converting them to WebVTT | [sidecar-subtitles.md](docs/design-docs/sidecar-subtitles.md) |
| `internal/app` (`Classifier`, `ClassifierWire`, `ToolChat`, `OllamaConnection`), `internal/ollama` | The AI layer: task-agnostic classifier, classifier wire and tool-calling chat ports, and the Ollama provider behind them with its connection settings | [ai-layer.md](docs/design-docs/ai-layer.md) |
| `internal/app` (`Assistant`), `internal/store` (`AssistantStore`), `internal/httpapi` (`ActionRunner`) | The in-app assistant: each request a server-side turn that loops over the tool-calling chat port, calling the screen API's operations as read tools and turning write calls into the steps of one proposal; names resolved by the server, a grounding check on the answer, proposals that a worker runs step by step through the screen API's handlers after the owner approves them, and review runs judged through the classifier port | [assistant.md](docs/design-docs/assistant.md) |
| `internal/app` (`ComfyUIConnection`), `internal/comfyui` | The image-edit provider: one adapter for a self-hosted ComfyUI and Comfy Cloud, with its connection settings and test | [ai-layer.md](docs/design-docs/ai-layer.md#image-edit-provider) |
| `internal/app` (`WorkInfoPluginRuntime`, `WorkInfoPlugins`), `internal/store` (`WorkInfoPluginStore`, `OverrideStore.ApplyFetchedWorkInfo`), `internal/wasmplugin` | Work-info plugins: inspecting a WebAssembly module without running it, running it in a wazero sandbox with no files or environment and fixed limits, performing its HTTP requests so that only public internet addresses are reached, the owner's plugin rows with an approval bound to the module's digest and per-plugin setting values, and searching, fetching into a 10-minute in-memory result, and applying the selected title, tags and work details in one transaction that re-checks the plugin's approval, matches the fetched people and organizations again and creates only the entities the merge keeps | [work-info-plugins.md](docs/design-docs/work-info-plugins.md) |
| `internal/app` (`AutoTagger`) | Asking the classifier port which existing tags fit a video, and its queue | [auto-tagging.md](docs/design-docs/auto-tagging.md) |
| `internal/app` (`VersionJudge`), `internal/store` (`version_judge` jobs, `VersionStore.ApplyJudgement`) | Judging possible duplicates from their per-frame fingerprints and, for a differing run, the classifier port; bundling or dismissing the pair as the owner's actions do | [duplicate-judging.md](docs/design-docs/duplicate-judging.md) |
| `internal/store` (`ActivityStore`), `internal/app` (`Activity`) | The activity log: one entry per run and subject written in the transaction of its change, listed newest first to the owner, with retry and undo dispatched by kind | [activity.md](docs/design-docs/activity.md) |
| `internal/app` (`FaceRecognitionSettings`), `internal/faceruntime` | Downloading the pinned face runtime and models only while face recognition is on, reading their state from the files at startup, and starting the face helper and talking to it | [face-recognition.md](docs/design-docs/face-recognition.md#the-runtime-is-downloaded-only-when-the-feature-is-on) |
| `cmd/mdm-face`, `internal/faceinfer`, `internal/faceproto` | The face helper: a second binary, shipped in the face runtime archive, that runs face detection and recognition through onnxruntime, and the protocol `mdm` speaks to it | [face-recognition.md](docs/design-docs/face-recognition.md) |
| `internal/app` (`Pairing`), `internal/store` (`PeerStore`), `internal/peer`, `internal/httpapi` (`peer*.go`) | One-directional pairing: the pairing code, the outgoing link this VVMDM reads with its connection state and the read VVMDM's events, the incoming grant and credential of the VVMDM that reads this one, and the merged lists and forwarded requests that show the read library with this one | [peer-library.md](docs/design-docs/peer-library.md) |
| `internal/app` (`VocabularyChanges`), `internal/httpapi` (`peer_vocabulary_writes.go`) | Writing a rename, promote, unnaming or deletion of a tag, person or organization on every link by name in slot order and then here, with the checks before any write and the tag-name lock; the HTTP layer adapts the links to its port and maps its errors | [peer-library.md](docs/design-docs/peer-library.md#vocabulary-by-name) |
| `internal/opener` | Opening a video in the server PC's default app, loopback requests only | [Screen API](api/openapi.yaml) |
| `internal/password` | Argon2id hashing in PHC strings | [authentication.md](docs/design-docs/authentication.md) |
| `internal/app` (`Auth`) | Setup, login throttling, sessions and API tokens | [authentication.md](docs/design-docs/authentication.md), [external-api.md](docs/how-to/external-api.md) |
| `internal/eventbus` | In-process delivery of domain events | [process-lifecycle.md](docs/design-docs/process-lifecycle.md) |
| `internal/desktop` | The desktop app's window, dialogs and data folders | [windows-app.md](docs/design-docs/windows-app.md) |

## API contracts and generated code

Each HTTP API boundary has one source of truth:

| Contract | Boundary | Generated code |
| --- | --- | --- |
| `api/openapi.yaml` | The Go backend and the SPA | `internal/httpapi/gen/`, `web/src/api/gen/` |
| `api/external-v1.yaml` | External tools (`/api/v1`) | `internal/httpapi/extgen/` only, because the SPA never calls it |

`task generate` writes both; the generated files are version controlled and
never edited by hand, and CI fails when regenerating them produces a diff.

## Web layer

The SPA under `web/src` is split by responsibility rather than by widget.

| Directory | Contents |
| --- | --- |
| `api/` | The only place that talks to the server: `fetch`, the shared `/api/events` connection, list paging and re-fetch |
| `auth/` | The gate in front of every route, and the setup and login screens |
| `app/` | Routes |
| `shell/` | Top bar, sidebar, scan state, the frame around a screen |
| `library/`, `folders/`, `settings/`, `tags/`, `player/`, `versions/` | Their product flows |
| `assistant/` | The assistant's panel, mounted above the routes, its thread store and the review list page |
| `credits/` | The people and organizations admin screens: one page that takes the kind, built from the list pieces in `recordList/` |
| `videoList/` | List pieces the library and folder screens share |
| `recordList/` | List pieces the tag, people and organizations screens share: server paging, local row updates, URL criteria, virtual rows, the toolbar and the list notices |
| `ui/` | Reusable primitives, published as the shadcn registry in `web/registry.json` ([design-system.md](docs/design-docs/design-system.md)) |
| `hooks/` | Hooks the registry components share, such as `use-mobile` |
| `lib/` | Helpers several flows share: locale-independent formatting, the tag-name rule, IME key handling |
| `i18n/` | Screen text and locale-dependent formatting ([i18n.md](docs/design-docs/i18n.md)) |
| `preferences/` | Per-device display settings and the scan notice's state: the only place that reads browser storage |
| `theme/` | Token tests only, no runtime code |

Pages and components never call `fetch` themselves, so how the server is
reached changes in one place. ESLint fails on `fetch`, `EventSource`,
`XMLHttpRequest` and `WebSocket` outside `web/src/api` and tests. The auth
gate decides from the session who is viewing, sends a guest away from
owner-only screens, and reloads the page whenever the viewer changes, so
nothing read for the previous viewer stays in memory.

The playback screen (`/videos/:id`) has no shell: it is a two-pane screen
under its own header band, and keeping that to one routing decision lets the
shell stay ignorant of which screen it frames. The visual tokens live only in
`web/src/ui/tokens.css`; the components, tokens and usage rules screens are built
from are the [design system](docs/design-docs/design-system.md); list
behaviour, scrolling and preferences are in
[library-ui.md](docs/design-docs/library-ui.md).

## Principles

- Make module boundaries explicit and mechanically enforceable where possible.
- Keep dependencies directed from product-facing layers toward stable domain
  interfaces.
- Capture consequential design decisions in `docs/design-docs/`.
