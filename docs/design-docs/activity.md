# Activity log

VVMDM keeps a persistent log of the processes it runs on a video or a pair
and of the owner's changes to videos, versions, people, organizations and
tags, one activity entry per run and subject, and lists it to the owner newest first. The entries and their rules
are [`internal/domain/activity_entry.go`](../../internal/domain/activity_entry.go),
the table and the list are
[`internal/store/activity.go`](../../internal/store/activity.go), and retry
and undo are dispatched by
[`internal/app/activity_log.go`](../../internal/app/activity_log.go). An activity entry is
not the scan activity, the in-memory line of what an import runs now.

The diagram shows where an entry is written and how the owner reads it.

```mermaid
flowchart LR
  role[Recording store role] -->|same transaction| entries[(activity_entries)]
  role -->|after commit| bus[ActivityChanged]
  bus --> sse[activity notification]
  sse --> screen[Owner's screen]
  screen -->|list, detail, retry, undo| api["/api/activity"]
  api --> app[app.Activity]
  app --> entries
```

## An entry is written in the transaction of its change

A store role that runs, finishes or decides something recorded writes or
updates its entry through one package-private helper inside its own
transaction, and the commit publishes `ActivityChanged`. The entry and the
change it records therefore always agree, and no role calls another role's
methods.
`ActivityStore` only lists, reads one entry or its detail and recovers at startup.

The table is user data: it is never rebuilt or pruned and names its subject by
content key with the label as written, so an entry outlives its video.

## Status, reason and outcome

An entry is `running` or `attention` with a reason, or `done` with an outcome.
Writing an entry closes the older `attention` entries of the same kind and
subject as `done`/`superseded`, so the attention count is the problems still
open; a `version_judgement` keeps one entry per pair and is never closed this
way.

```mermaid
stateDiagram-v2
  [*] --> running: waiting, then processing
  running --> done: completed
  running --> attention: failed, no connection, undecided
  running --> attention: interrupted at startup
  attention --> done: superseded by a newer entry
```

## Imports and failed scans

A video's import is one `import` entry for its five ingest stages.
Each job row keeps the id of the entry it belongs to
([`internal/store/activity_import.go`](../../internal/store/activity_import.go)).

| Event                                                                                                   | Entry                                                                                        |
| ------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| A job is queued for a video with a pending job whose entry is `running`                                 | The job joins that entry                                                                     |
| A job is queued for a video with no such entry                                                          | A new `running`/`waiting` entry, with the decider of whoever queued it                       |
| A job is claimed and its entry is not `running` (interrupted at startup, or queued before this feature) | A new entry by `rule`, which takes every pending job of the video and supersedes the old one |
| A job of the entry finishes or fails                                                                    | The entry is rolled up again                                                                 |
| The video is deleted, or its last pending job is dropped because the video lost its registered location | The entry closes as `done`/`gone`                                                            |

The roll-up (`ImportActivityState`) is `running` while any of the entry's jobs
is pending (`waiting` until one is claimed), `attention`/`failed` when a stage
gave up, with that stage in `stage` and its message in `detail`, else
`done`/`completed`. A finished entry never returns to `running`, so a rescan,
a re-probe or a retry that queues jobs again opens a new entry. A scan queues
all the jobs a video needs in one transaction, so a stage that finishes in
between cannot close the entry before the later stages join it. The progress
of a `processing` entry counts the stages done across all the video's jobs,
since a retry's entry holds only the jobs it queued again.

The decider is the one who started the run.

| Run                                                        | Decider |
| ---------------------------------------------------------- | ------- |
| Manual scan, re-probe, retry from the activity log         | `owner` |
| Watch scan, startup resume, a claim that opens a new entry | `rule`  |

The ingest queue port (`scanner.Queue`) takes the decider, and `app.Scans`
passes it from the scan's start.

Settling an `import` entry also rewrites its stage rows
(`activity_entry_stages`), one per stage the entry holds a job for, with the
stage's state (`waiting`, `processing`, `done`, `failed`) and its last error
message. A stage the entry never held has no row, which is how "not part of
this run" differs from "waiting". When the entry closes as `gone`, its
unfinished rows become `gone`. The rows carry no video foreign key, so the
breakdown stays readable after the video is deleted.

A scan writes a `scan` entry only when it ends `failed` for a reason other
than `interrupted`; its subject is the scan id and its label the scan's
origin. The next scan that ends `done` closes every open `scan` entry as
`superseded`. A scan closed as `interrupted` at startup writes nothing, since
startup resumes it.

## A pipeline groups one import run

A `pipeline` entry (feature `import`, subject the video) groups one video's
import run with the follow-up processes that run starts. The code is
[`internal/store/activity_pipelines.go`](../../internal/store/activity_pipelines.go)
and the roll-up `PipelineState` in
[`internal/domain/activity_pipeline.go`](../../internal/domain/activity_pipeline.go).
Members are linked by `activity_pipeline_members`, so one entry can belong to
more than one pipeline. A pipeline has no stage, detail, probability or undo
keys, its decider is its first member's, it is never a member itself, and it
is never retried, undone or superseded.

| New entry                                                                                                                                           | Pipeline                                                                                    |
| --------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------- |
| A new `import` entry: scan, watch scan, re-probe, a move written as `done`                                                                          | Opens a new pipeline as its first member; a scan's pipeline records the scan in `scan_id`   |
| An entry that continues earlier ones: a retry from the activity log, or a new `import` entry that takes over the pending jobs of an interrupted one | Joins every pipeline of the entries it continues (`recordContinuedActivity`) and opens none |
| A follow-up process started by an `import` entry's stage result                                                                                     | Joins every pipeline of the finishing job's `import` entry (`joinJobPipelines`)             |
| Anything the owner starts outside an import                                                                                                         | None: the entry stays standalone                                                            |

Entries written before pipelines existed belong to none, and the migration
infers no grouping for them. A continuation or follow-up of such an entry
therefore joins nothing.

Every write of a member's state re-rolls its pipelines in the same transaction,
through the helpers that write entry states, and the pipeline row stores the
result. Writing an entry that supersedes another records it in the older
entry's `superseded_by`. The roll-up reads the members that are not replaced,
a member being replaced when its `superseded_by` is a member of the same
pipeline, such as a failed `import` entry and its retry.

| Members                                                              | Pipeline                                                                |
| -------------------------------------------------------------------- | ----------------------------------------------------------------------- |
| Any `running`                                                        | `running`, reason `processing` when any is `processing`, else `waiting` |
| None `running`, any `attention`                                      | `attention` with the reason of the oldest such member                   |
| All `done`, the `import` member `gone`                               | `done`/`gone`                                                           |
| All `done`, the `import` member superseded from outside the pipeline | `done`/`superseded`                                                     |
| All `done` otherwise                                                 | `done`/`completed`                                                      |

A later, separately started run opens its own pipeline, so a finished
pipeline returns to `running` only through its own members. A new follow-up
process decides whether it runs and writes its entry in the transaction of the
stage result that starts it, then calls `joinJobPipelines` with the finishing
job; a process that does not run writes nothing, so its pipeline never waits
for it. Startup recovery marks members interrupted and re-rolls their
pipelines instead of marking a pipeline directly. The activity list shows a
pipeline in place of its members
([the list](#the-list-pages-by-id-and-counts-in-the-same-read)).

## Owner operations write a done entry per video

An owner operation that changes a video's tags or version bundle, or removes a
media folder, writes `done` entries decided by `owner` in the operation's
transaction. Changes to a video's own data and to people, organizations and
tags write [record entries](#a-change-to-a-record-writes-a-record-entry).

| Operation                                                                                     | Entries                                                                                                                                   |
| --------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------- |
| Bundle (video page, Duplicates, drag-organize)                                                | One `bundle` per member of the new bundle                                                                                                 |
| Make representative, remove from versions                                                     | One for the video                                                                                                                         |
| "Different videos"                                                                            | One `dismiss` for the pair                                                                                                                |
| Attach or detach a tag (video page, library selection, turning a group into a tag, `/api/v1`) | One per video and tag whose manual tag row changed; `detail` is the tag name                                                              |
| Remove a media folder                                                                         | One `media_folder_remove` for the folder path; `detail` is the number of videos it took out of the library                                |
| Drag-organize undo                                                                            | One `organize_undo` per video whose bundle it restored                                                                                    |

Entries of the kinds `auto_tag`, `tag_keep`, `tag_reject`, `work_info_fetch`,
`work_info_apply`, `face_analysis` and `face_merge` were written by earlier
versions. They stay in the log without retry or undo, and are listed under the
`tags` and `work_info` features.

A tag is attached to a user key, so a bundle's entry names its representative.
The video entries of one operation are written by one statement, and the
external API's video and tag pairs are found inside SQLite, so a
20000-video selection costs no extra statements. Owner entries are never
`attention`, so they close nothing.

## A change to a record writes a record entry

The `record_*` kinds cover every owner change to one record, and the subject
says which record it was. The feature follows the subject: `work_info` for a
video, `credits` for a person or an organization, `tags` for a tag or a tag
kind. The entries are written by the store role that makes the change
([`internal/store/record_activity.go`](../../internal/store/record_activity.go),
and `recordOwnerVideoActivity` for videos), so a screen, `/api/v1`, `/mcp`, the
assistant and a change passed on by a paired node all record it.

| Kind            | Written when                                                                                                          | `detail`                       |
| --------------- | --------------------------------------------------------------------------------------------------------------------- | ------------------------------ |
| `record_create` | A person, organization, tag or tag kind is created on its own                                                         | —                              |
| `record_edit`   | A video's work information, a person's or organization's other names, profile, parent or IDs, a tag's synonyms or kind, or a tag kind changes | —                              |
| `record_rename` | A video's display name or the name of another record changes                                                          | The previous name, when it had one |
| `record_image`  | A video's thumbnail or the image of a person or an organization is set or removed                                     | —                              |
| `record_merge`  | Records are merged; the subject is the target                                                                         | The merged names               |
| `record_delete` | A record is deleted or a suggested tag is rejected; the label is its last name                                        | —                              |

A write that leaves the stored value as it was writes no entry. A tag that
attaching a tag creates is not recorded on its own, since the `tag_attach` entry names it.
Favorites, playlists, visibility, the rejected tag names, and the creation,
merge and deletion of virtual videos write no entry.

## An owner entry names the API as its source

`source` is `api` on an entry of a change made with an API token, through
`/api/v1` or `/mcp`, and absent on one made on the screens. The bearer boundary
marks the request context (`domain.WithActivitySource`) and the store reads it
when it writes an `owner` entry, so no store method takes the source as an
argument and work detached with `context.WithoutCancel` keeps it: the imports
of a scan the API started carry it too. A change the reading node's external
API forwards here has the source as well, marked by the peer boundary. A `rule` or `ai` entry never has a
source. Entries written before this column existed have none. The screen adds
`via API` to the result phrase and to the detail's decider.

| Rejected                                 | Why                                                                                     |
| ---------------------------------------- | --------------------------------------------------------------------------------------- |
| A fourth decider `api`                   | The owner still decided; the `owner` filter and the undo checks would each need both     |
| One kind per record and change           | Twenty kinds that differ only in the subject, which every entry already carries          |
| Recording in the `/api/v1` handlers only | The entry would be outside the transaction of its change, and the screens would write none |

## An assistant run is one entry per approved proposal

Approving an assistant proposal writes one `assistant_run` entry (feature
`assistant`, subject kind `proposal`, label the owner's request, decider
`owner`), and `AssistantStore` updates it in the transactions that run the
proposal ([assistant.md](assistant.md#a-write-is-a-proposal-the-worker-executes)).
Its `detail` is JSON with the `total`, `applied` and `failed` counts summed
over the kept steps, and `steps`, each step's operation id, status and counts
in card order, from which the screen composes the result line. Entries written
before steps existed carry one `operation` instead of `steps`, and the screen
reads both.

The outcome follows the last step that ran.

| Proposal | Entry |
| --- | --- |
| Approved | `running`/`waiting` |
| Claimed by the worker | `running`/`processing` |
| The last step that ran applied every batch | `done`/`completed` |
| The last step that ran failed a later batch, or lost a video between batches | `done`/`partial` |
| A label or video of the last step that ran changed before its first call | `done`/`stale` |
| The first batch of the last step that ran failed | `done`/`failed` |
| `running` at startup | `attention`/`interrupted` |

The operations the run calls write their own per-video entries as they do for
the screens, decided by `owner` with no source, since the owner approved the
write. Favorites, playlists and visibility write no per-video entry, so the run
entry is their record. An approved proposal not yet claimed stays `waiting` across a restart
and runs.

## Startup marks claimed entries interrupted

Before the workers start, every `running` entry with reason `processing`
becomes `attention`/`interrupted`; a `waiting` entry was never started and
stays as it is ([process-lifecycle.md](process-lifecycle.md)). An interrupted
`import` entry's `processing` stage row returns to `waiting`, because its job
is queued again, so the detail shows that stage as not run.

## The list pages by id and counts in the same read

`GET /api/activity` lists **top-level entries**: pipelines and the entries that
belong to no pipeline. A member is not listed on its own; it is a summary
inside each of its pipelines, so a pair entry in two pipelines appears under
both. Entries come by id descending with an opaque cursor, so entries written
while the owner scrolls, members joining a listed pipeline included, do not
shift the next page. The page, the status counts and the feature counts come
from one read-only snapshot
([`internal/store/activity_pipeline_reads.go`](../../internal/store/activity_pipeline_reads.go)).

| Filter                  | Matches a top-level entry when                                                           | Status counts | Feature counts |
| ----------------------- | ---------------------------------------------------------------------------------------- | ------------- | -------------- |
| `status`                | The entry itself has it; a pipeline's status is its roll-up                              | Ignored       | Applied        |
| `feature`               | The entry, or one member of a pipeline, satisfies every given filter other than `status` | Applied       | Ignored        |
| `decider`, `since`, `q` | As `feature`                                                                             | Applied       | Applied        |

One filter builder (`activityFilter`) serves the page and both counts, so the
counts are the number of entries the list shows. A pipeline counts once per
status and once under each feature that it or a matching member has: the count
under a feature is the length of the list with only that feature selected.

A member summary carries what the card's result phrase reads, not `detail` or
`tags`: an `import` member's stage states, whether a member of the same pipeline replaced it, and `matched`. With
`feature`, `decider`, `since` or `q`, `matched` marks the members that satisfy
all of them; with `status` alone, the members with that status; without a
filter it is absent. The screen uses it to point at the member that brought
the pipeline into the list.

`q` matches the subject's labels without case. An `undo` entry carries the
feature of the entry it undid. The contract is
[the screen API schema](../../api/openapi.yaml).

`GET /api/activity/{id}` reads one entry of any kind with what the list leaves
out: a pipeline's members as full entries in join order, replaced members
included; for a member, the pipelines it belongs to, newest first; for an
`import` entry, its stage rows with their messages, or `stagesRecorded: false`
for an entry written before stage rows existed. Such an entry has no stage row
and belongs to no pipeline; a later import belongs to one even when it held no
stage, as a move does, and lists every stage as not part of its run. It is
owner-only like the rest
of the log, and resolves videos for the owner.

## Retry and undo are dispatched by kind

`app.Activity` answers retry only for an entry that offers it
(`attention` with reason `failed` or `interrupted`, of a retryable kind) and
undo only for an automatic decision not yet undone, then hands the entry to the
use case registered for its kind. An entry already undone answers
`409 activity_not_undoable`. A kind with nothing registered answers
`409 activity_not_retryable` or `409 activity_not_undoable`.

| Kind            | Retry                                                                                                                                                                                                                                                                                                                                                  | Undo                                                                                                                                                                                     |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `import`        | `IngestStore.RetryImport` queues the video's failed stages again, as a re-probe does, and the jobs still waiting after an interruption or a retry delay, all at the owner class and due at once ([job-scheduling.md](job-scheduling.md#owner-requests-are-claimed-first)); the owner's new entry supersedes the old one. It reads the entry again in its transaction, so a second retry of the same entry, a video that is gone, or nothing to queue answers `409 activity_not_retryable` | —                                                                                                                                                                                        |
| `scan`          | `Scans.RetryActivity` starts a manual scan of every media folder; `409 scan_in_progress` while a scan runs                                                                                                                                                                                                                                             | —                                                                                                                                                                                        |

## The screen refreshes on an activity notification

`ActivityChanged` becomes an `activity` event with no payload on
`/api/events`, sent to owner streams only and coalesced per connection like
`candidates`.

On the Web client, the Activity screen (`web/src/activity`) refetches the
counts and every page it has loaded on that event and on a reconnect, and
replaces the cards in place; one refetch runs at a time, and a notification
during it or during the first page's load asks for one more. The shell's
sidebar entry and the screen's footer read the whole log's `counts` from a
request with no filter (`web/src/api/useActivityTotals.ts`), so `running`
there includes queued entries. The filters live in the page URL (`status`, `feature`, `decider`,
`period`, `q`); `period` is turned into `since` when the first page or a
refetch starts, and the next pages keep that `since`.
A card's `Retry`, `Undo`, `Undo tags…` and `Undo links…` send their request without a
confirmation (`web/src/activity/useActivityOperations.ts`) and, on success,
start the same refetch without waiting for the notification. A failure leaves
the card as it was and shows a toast.

A pipeline is one card (`web/src/activity/ActivityPipelineCard.tsx`) whose
members are rows inside it, replaced members left to the detail page. The
card says, without being expanded, which member is processing or needs
attention and how many members are done; `Retry` and `Undo` sit on the
member rows only. A card starts expanded while the pipeline is processing or
while a filter matched one of its members, and follows its state on each
refetch until the owner presses its button; that choice then holds while the
page stays open and is not kept in the URL. The title of every card and
member row opens that entry's detail, and the video opens only from `Open`.

| Rejected                                    | Why                                                                                         |
| ------------------------------------------- | ------------------------------------------------------------------------------------------- |
| Entries in the notification payload         | Every other notification is re-read state; a payload would need its own ordering and paging |
| An event-bus subscriber that writes entries | A crash after commit would lose the entry, and events carry no decider or probability       |
