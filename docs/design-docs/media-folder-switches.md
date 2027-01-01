# Media-folder switches

Each media folder has an on/off switch: a switched-off folder's videos, groups
and folder tree leave the lists, searches, counts and folder reads, while
scans, watching, ingest and jobs go on as before
([`internal/domain/audience.go`](../../internal/domain/audience.go),
[`internal/store/visibility.go`](../../internal/store/visibility.go)).

The diagram shows which condition a store read takes.

```mermaid
flowchart LR
  read[Store read] --> kind{Kind of read}
  kind -->|list, search, count, folder read| listed[listedLocationCondition]
  kind -->|read by id, re-read after a write| visible[visibleLocationCondition]
  kind -->|scan, watcher, ingest, jobs| registered[registeredLocationCondition]
  listed -->|role| audience[domain.Audience]
  visible -->|role| audience
```

## Lists follow the switches, reads by id do not

`listedLocationCondition` adds the switches, `media_folders.enabled`, to
`visibleLocationCondition`; every list, search, count and folder read uses it,
including the bundle representative and group membership. A bundle searched by
name matches only its versions in switched-on folders. A read by id
(`getVideo`, a playlist's items, including a playlist group's members) keeps
`visibleLocationCondition` and sets `Video.FolderOff` when no location of the
video is in a switched-on folder.

An open video or a playlist entry is not an error when its folder is switched
off, and the store sites that re-read a video after a write go through
`getVideo`, so edits to such a video still succeed.

The root folder list, `GET /api/folders`, leaves out a switched-off root for
the owner as well, so it is not shown as an empty card.

| Rejected | Why |
| --- | --- |
| Adding the switches to `visibleLocationCondition` | An open video would answer `404` and writes to its videos would fail |
| Adding the switches to `registeredLocationCondition` | Scans, watching, ingest and analysis would stop for the folder |

## Counts the screens show follow the switches

Tag, person and organization counts, the folder index reads, smart-folder
matches and the library totals read the listed condition with the request's
audience. Writes that answer an entity with its count, such as a rename, count
with the owner audience. The folder index itself is built from every registered
location; only its reads apply the switches.

## Stored group values follow the switches

`group_members` and `group_values` are computed with the listed condition for
the owner and guest roles. A switch updates `media_folders`, whose update
trigger marks every group for refresh, so the next list or group read
recomputes them.

## The watch history leaves out switched-off videos

An entry whose video is visible to the viewer but has no listed location is
left out; an entry without a visible video, such as a removed one, stays as
before. Every history view joins `videos` for this, the unfiltered one too.

## An empty library names the switches

`VideoPage.EmptyReason` and `LibraryPage.EmptyReason` are `all_folders_off`
when the page is empty, folders exist and every one is switched off. A guest
gets the same reason because the guest's library is empty for the same cause.

## A switch writes only the switch

`SettingsStore.SetMediaFolderEnabled` changes `enabled` and leaves `path`,
`version` and `updated_at`, so no rescan, ingest or sweep follows and a switch
is allowed during a scan. `domain.MediaFoldersChanged` is published after the
commit. The owner reaches it through `PUT /api/media-folders/{id}/enabled`,
which answers `404 not_found` for a missing folder.

## The `mediaFolders` event follows its cause

Every switch and every added, replaced or deleted folder send `mediaFolders`,
an empty object, to the session and token viewers, guests included, because
their lists change too
([`internal/httpapi/events.go`](../../internal/httpapi/events.go)).

| Rejected | Why |
| --- | --- |
| A `video` event per video in the folder | A folder holds thousands of videos; lists already reload on one all-folders notice |

## The screens name a switched-off folder

The switch is the last control of each row in Settings, `Media folders`, and
stays usable during a scan. A local row keeps `Change`, `Force rescan` and
`Remove` in one actions menu before the switch, so the path keeps the row's
width. Below `sm` the switch takes its own line under the path at the left,
where the page's other settings stack their controls. Open lists, the watch history and its dates
included, reload on `mediaFolders`, and the event discards the saved list a
return to the library or a folder would restore
([`web/src/api/serverEvents.ts`](../../web/src/api/serverEvents.ts)). A guest's
Folders roots page opens no stream, so its roots wait for the next visit. An empty
library with `all_folders_off` and no search or filter tells the owner every
folder is off and links to that page; a guest keeps the sign-in state. A video
with `folderOff` plays as before, with a band before its breadcrumb, whose
crumbs are plain text because the Folders page leaves the folder out. A
playlist row with `folderOff` carries a `Folder off` mark under its title.
