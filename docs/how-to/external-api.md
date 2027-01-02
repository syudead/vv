# Use the external API

With an API token, an external tool such as a scraper reads the video list,
starts scans, and sets tags, display names, cover images and work
information through
`/api/v1` or the MCP server at `/mcp`. Authentication and visibility follow
[the authentication design](../design-docs/authentication.md).

External tools use only `/api/v1` and `/mcp`; the screens' `/api/*` changes
without notice.

`/api/v1` and `/mcp` read and write the videos, tags, people and
organizations of the VVMDM they are called on. When it is
[reading another VVMDM](running-vv.md#read-another-vvmdm), the video
operations also [reach that VVMDM's videos](#videos-of-a-read-vvmdm). A tag,
person or organization renamed, merged or deleted through the API changes this
VVMDM only.

```mermaid
flowchart LR
  tool[External tool] -->|Bearer token| v1["/api/v1"]
  mcp[MCP client] -->|Bearer token| mcpep["/mcp"]
  screens[Screens] -->|cookie| screenapi["/api/*"]
  v1 --> vv[VVMDM]
  mcpep --> vv
  screenapi --> vv
```

Every change an API token makes to videos, tags, people or organizations is
listed on the Activity page, marked `via API`
([what is recorded](../design-docs/activity.md#a-change-to-a-record-writes-a-record-entry)).

## Contract

[api/external-v1.yaml](../../api/external-v1.yaml) (OpenAPI 3.1) is the source
of truth for the operations, the fields, and the error `code` and `reason`
values. The server does not serve it. The screens' contract is
[api/openapi.yaml](../../api/openapi.yaml).

## Compatibility policy

| Change | Where it goes |
| --- | --- |
| A new field, operation, `code` or `reason` | Added to `v1`; clients skip values they do not know |
| A changed meaning, type or requiredness, or a removed operation | A new `v2`; `v1` stays unchanged |

## Create a token

1. Sign in as the owner, open the "API tokens" section of the Settings page,
   enter a name for the token's purpose, and create the token.
2. Copy the plaintext token (47 characters starting with `vvt_`) now. It is
   shown only once; if you lose it, revoke it and create a new one.
3. Revoke tokens you no longer use in the same section. Changing the username
   or password does not revoke tokens; revoke a leaked token here.

A token has the owner's rights, including reading private videos; store it like
a password.

## Call the API

Send `Authorization: Bearer <token>` with every request; cookies are not read.

```sh
BASE=http://localhost:8080
TOKEN=vvt_...

curl -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/tags"
curl -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/videos?limit=100"
curl -X POST -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/scans"
curl -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/scans/current"
```

| Case | Behaviour |
| --- | --- |
| Token missing, malformed, invalid or revoked | `401` (`code: unauthenticated`) with `WWW-Authenticate: Bearer`; the cause is not distinguished |
| Request sends `Origin` | Accepted; there is no same-origin check |
| Operation takes a body | Requires `Content-Type: application/json` |
| Token revoked during a request | The request is cut off |

- The error body is
  `{ code, message, reason?, limit?, index?, field?, tagId?, tagName? }`.
  `message` is English text; branch on `code` and `reason`. `tagId` and
  `tagName` come only with a tag name conflict
  ([Tidy up tags](#tidy-up-tags)); `field` comes only with work information
  errors ([Set work information](#set-work-information)).
- The token list on the Settings page shows the last-used time, updated at most
  once a minute.

## Scans

`POST /api/v1/scans` takes no body. It returns `201` when it starts a scan,
`200` with the running scan when one is already running, and `409`
(`media_folders_not_configured`) when no media folder is registered.

`GET /api/v1/scans/current` returns the latest scan, or `404` (`no_scan`) if
none has run. Its `status` moves as follows; the scan has finished in `done`,
`partial` or `failed`.

```mermaid
stateDiagram-v2
  finding: finding, videos and settledVideos are null
  running: running, scanning or videos still processing
  done: done
  partial: partial, some items failed
  failed: failed, the scan itself failed
  [*] --> finding
  finding --> running
  running --> done
  finding --> done
  running --> partial
  finding --> partial
  finding --> failed
  running --> failed
```

## Read the video list

`GET /api/v1/videos` returns the videos under registered folders, private ones
included, oldest added first (`addedAt`, then `id`). `limit` sets the page size:
default 100, 1 to 200, `400` outside that range.

The response is `{ items, nextCursor }`. Pass a non-empty `nextCursor` unchanged
as `cursor` for the next page; an empty string means the end. Do not parse the
cursor. An unparsable cursor returns `400` (`invalid_cursor`); start again from
the beginning.

```sh
cursor=""
while :; do
  page=$(curl -s -G -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/videos" \
    --data-urlencode "cursor=$cursor")
  echo "$page" | jq -c '.items[]'
  cursor=$(echo "$page" | jq -r '.nextCursor')
  [ -z "$cursor" ] && break
done
```

| Case | Behaviour |
| --- | --- |
| New videos after a scan | Not reported in the list; read it again from the start, or register a [webhook](#webhooks) |
| Videos added, removed or moved while paging | The next request still succeeds; videos can be missed or repeated |
| A video removed | It disappears from the list; no field reports the removal |
| A video left only outside registered folders | Treated as removed |

To check whether a video you hold still exists, [look it up](#look-up-one-video);
`404` (`video_not_found`) means it is gone.

| Field | Meaning |
| --- | --- |
| `locations` | Current locations under registered folders, ordered by path; the first is the primary location |
| `title` | `displayName` when set, otherwise `fileTitle`, derived from the primary location's file name |
| `displayName` | The display name; `null` when unset |
| `thumbnailPositionMs` | Cover thumbnail position in milliseconds; `null` when unset |
| `durationMs` | `null` before analysis |
| `tags.manual` | Tags added by hand |
| `tags.fromFolder` | Tags derived from ancestor folder names |
| `tags.tentative` | Tentative tags ([Add tags as tentative tags](#add-tags-as-tentative-tags)) |
| `hasImage` | Whether an uploaded image replaces the frame as the cover ([Set the cover image](#set-the-cover-image)) |
| `updatedAt` | Last edit of display name, tags, visibility or cover thumbnail, including through this API; equals `addedAt` if never edited; a request that changes nothing leaves it |
| `fileCreatedAt` | Creation time of the primary location's file; its mtime when the file system has none |

## Webhooks

VVMDM posts a request to your URL when a video enters the list, changes or
leaves it, so a tool need not read the list on a schedule.

1. Open Settings, API, press "Add webhook", enter the URL and choose the
   events. A LAN address or `http://localhost:…` is accepted.
2. Copy the signing key (`whsec_…`) into the receiver. It is shown only once;
   you can also enter a key of your own (24 to 64 bytes in Base64 after
   `whsec_`).

```http
POST /hook
content-type: application/json
webhook-id: msg_2KWPBgLlAfxdpx2AI54pPJ85f4W
webhook-timestamp: 1791871200
webhook-signature: v1,K5oZfzN95Z9UVu1EsfQmfVNQhnkZ2pj9o9NDN/H/pI4=

{"type":"video.added","timestamp":"2026-10-13T06:00:00Z","data":{"id":12,"contentKey":"…"}}
```

| Event           | Sent when                                                           |
| --------------- | ------------------------------------------------------------------- |
| `video.added`   | The video enters `GET /api/v1/videos`                               |
| `video.updated` | Its `updatedAt` or `contentKey` changes, including through this API |
| `video.removed` | It leaves the list; a lookup of its `id` may return `404`           |

- The format is [Standard Webhooks](https://www.standardwebhooks.com/); its
  libraries check the signature. Without one, compute HMAC-SHA256 over
  `{webhook-id}.{webhook-timestamp}.{body}` with the Base64-decoded part of the
  key after `whsec_`, and compare it with the Base64 after `v1,`.
- Answer `2xx` within 10 seconds and do slow work afterwards. Any other answer
  is retried after 5 seconds, 30 seconds and 2 minutes, then dropped. `410`
  switches the webhook off.
- A retry has the same `webhook-id`; skip an id you have handled.
- A write through this API also causes `video.updated`. Write only values that
  differ, or a receiver that writes on every update never stops.
- Notices are not kept across a restart of VVMDM. Read the list once when the
  receiver starts to catch up.

## Look up one video

`GET /api/v1/videos/lookup` takes exactly one of `id`, `contentKey` and `path`;
none or more than one returns `400`. The response has the shape of a list item.

```sh
curl -G -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/videos/lookup" \
  --data-urlencode "path=/media/videos/clip.mp4"
```

- `path` is compared byte for byte, without normalization. For names spelled in
  NFD (as on macOS), pass `locations[].path` from the list unchanged.
- A video that does not exist, or has no location under a registered folder,
  returns `404` (`video_not_found`).

## Videos of a read VVMDM

A VVMDM that [reads others](running-vv.md#read-another-vvmdm) lists and changes
their videos with its own token.

```sh
curl -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/peers"
# {"items":[{"id":1,"name":"living-room","connected":true}]}
curl -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/videos?peer=1"
# {"items":[{"id":1099511627788,"contentKey":"…", …}],"nextCursor":"…"}
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "$BASE/api/v1/video-tags" \
  -d '{"videos":[{"id":1099511627788}],"action":"add","tags":["旅行"]}'
```

1. Get the VVMDM's `id` from `GET /api/v1/peers`.
2. Get its videos with `peer` on the [list](#read-the-video-list), or on the
   [lookup](#look-up-one-video) with `contentKey` or `path`. The `id` a video
   has here also appears in its address on the screens (`/videos/{id}`).
3. Send that `id` to the operations that take a video: tags, display names,
   thumbnail positions, cover images and work information. The change is saved
   on the VVMDM that holds the video.

| Case | Behaviour |
| --- | --- |
| `contentKey` or `path` in a write, or in a lookup without `peer` | Names this VVMDM's own video, never the other's |
| Videos of two VVMDMs in one request | `400` (`mixed_nodes`), nothing changed; send one request per VVMDM |
| Tags | Go by name, as for this VVMDM's videos, and are created on the other VVMDM |
| People and organizations in work information | Send the ids this VVMDM lists; each goes by name and is created on the other VVMDM when missing, and stays there if the request then fails. An image goes along when the other VVMDM has none for that name. A person without a name returns `400` (`provisional_person_remote`) |
| Ids of tags, people and organizations in an answer | This VVMDM's id of the same name; otherwise that VVMDM's own entry, which the work information of a video on either VVMDM takes: for this VVMDM's video it goes by name and is created here when missing |
| `peer` that is not in `GET /api/v1/peers` | `404` (`peer_not_found`) |
| The other VVMDM does not answer | `503` (`peer_unreachable`); a write may have been applied, so look the video up or resend it |
| The other VVMDM runs an older release | `503` (`peer_unsupported`), nothing changed; update it |

Pass `nextCursor` back with the same `peer`. Pairing again gives the VVMDM a new
`id`, so its videos get new ids too; key your records on the VVMDM's name and
`contentKey`. [Webhooks](#webhooks) report this VVMDM's own videos only.

## Tag videos

`POST /api/v1/video-tags` adds, removes or replaces tags, by name, on several
videos in one request.

```json
{ "videos": [{ "path": "/media/videos/clip.mp4" }, { "contentKey": "…" }, { "id": 12 }],
  "action": "add",
  "tags": ["猫", "ねこ"] }
```

Every action changes only hand-added tags; `fromFolder` tags stay.

| `action` | Effect |
| --- | --- |
| `add` | Adds the named tags, creating a tag for an unknown name |
| `remove` | Removes the named tags; an unknown name does nothing |
| `replace` | Makes the hand-added tags exactly `tags`, creating unknown names; an empty `tags` removes them all |

| Item | Rule |
| --- | --- |
| `videos` element | Exactly one of `id`, `contentKey`, `path`, resolved as in [lookup](#look-up-one-video) |
| `videos` count | 1 to 20000, else `400` `too_many_videos` with `limit` |
| `tags` | Names or synonyms; names resolving to one tag merge; up to 100, at least 1 for `add` and `remove`, else `400` `too_many_tags` with `limit` |
| Tag name errors | `400` `tag_name_empty`, `tag_name_control_characters` or `tag_name_too_long`, `index` in `tags` |
| Body size | At most 32 MiB (33554432 bytes), else `400` `invalid_request`; split requests with many long paths |
| Unknown video | `404` `video_not_found`, `index` in `videos` |

- The response is `{ items: [{ video: { id, contentKey }, tags }], skippedTags }`,
  one item per video in the order of `videos`, with tags after the operation in
  the list item's shape.
- The request runs in one transaction: on any error it applies nothing and
  creates no tag.
- Repeating a request leaves the state unchanged and returns `200`, so resend it
  as is after a network failure.

### Add tags as tentative tags

`"tentative": true` makes the tags that `add` and `replace` newly create
**tentative tags**. The screens show them as tentative until the user confirms
or rejects them on the Tags page.

```json
{ "videos": [{ "path": "/media/videos/clip.mp4" }],
  "action": "add",
  "tags": ["猫", "高画質"],
  "tentative": true }
```

`tentative` is a boolean, default `false`; any other value returns `400`
(`invalid_request`). With `remove` it changes nothing. Each name in `tags`
resolves as follows.

```mermaid
flowchart LR
  name[Name in tags] --> known{Matches tag or synonym?}
  known -->|yes| addexisting[Add that tag]
  known -->|no| tent{tentative true?}
  tent -->|no| confirmed[Create confirmed tag]
  tent -->|yes| rejected{Rejected name?}
  rejected -->|no| tentative[Create tentative tag]
  rejected -->|yes| skipped[Skip, report in skippedTags]
```

- An existing tag keeps its tentative or confirmed state.
- A rejected name matches by exact spelling. Creating it as a confirmed tag
  removes it from the rejected names.
- A skipped name does not fail the request (`200`) and is not in a `replace`
  result. `skippedTags` lists each skipped name once, normalized, in the order
  of `tags`, and is an empty array when nothing was skipped.
- Each tag in the response and in `GET /api/v1/tags` reports `tentative`.
- Confirm or reject tentative tags, and list or clear rejected names, as in
  [Tidy up tags](#tidy-up-tags).

## Tidy up tags

### List tags

`GET /api/v1/tags` lists tags with the search, filters, sort and pages of the
tag admin screen.

```sh
curl -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/v1/tags?tentative=true&q=selfie&sort=countDesc&limit=200"
```

| Parameter | Meaning |
| --- | --- |
| `q` | Up to 100 characters. Matches part of a name or synonym, ignoring width, case and kana |
| `tentative` | `true` lists tentative tags only |
| `unused` | `true` lists tags on no video only. ANDed with `q` and `tentative` |
| `kind` | A kind id lists that kind's tags only, and `none` lists tags without a kind ([Tag kinds](#tag-kinds)). ANDed with the other filters |
| `sort` | `name` (default, natural name order), `countDesc`, `countAsc`, `createdDesc` or `createdAsc`; ties by name, then `id` |
| `limit` | 1 to 200 tags per page. **Omitted, every matching tag is returned** without `nextCursor` |
| `cursor` | The previous `nextCursor`, sent with the same `q`, `tentative`, `unused`, `kind` and `sort` |

- The response is `{ items, total, totalAll, nextCursor? }`. `total` counts the
  tags matching the filters, `totalAll` every tag, on every page.
- With `limit`, pass `nextCursor` back as `cursor` until it is absent to read
  every matching tag once.
- Each tag has `id`, `name`, `synonyms`, `videoCount`, `tentative`,
  `createdAt` and `kind`, which is `{ id, name }` or `null` for a tag without
  a kind.
- `sort` outside the five values, `limit` outside 1 to 200, `q` over 100
  characters or `kind` that is neither a positive integer nor `none` returns
  `400` `invalid_request`. A cursor that cannot be read, or
  that was made under another `sort`, returns `400` `invalid_request` with
  `reason: invalid_cursor`; read again from the first page.

### Merge tags

`POST /api/v1/tags/merge` merges source tags into a target tag in one
transaction.

```json
{ "targetId": 12, "sourceIds": [31, 45] }
```

- Each source's name and synonyms become synonyms of the target, its videos
  move to the target, and the source is deleted. The target becomes a confirmed
  tag.
- The response is `{ tag, notFoundIds }`: the target after the merge, and the
  sources that did not exist and were skipped.
- `sourceIds` holds 1 to 20,000 ids, duplicates counted, else `400`
  `too_many_tags` with `limit`. `sourceIds` containing `targetId` returns `400`
  `merge_same_tag`, and a missing target `404` `tag_not_found`; neither
  changes anything.

### Rename a tag

`POST /api/v1/tags/rename` with `{ "id": 12, "name": "自撮り" }` changes the
tag's original name and returns the tag.

- A tentative tag becomes confirmed when its name changes. The same name as now
  changes nothing.
- A name that breaks the name rules returns `400` `tag_name_empty`,
  `tag_name_control_characters` or `tag_name_too_long`; a missing `id` returns
  `404` `tag_not_found`.
- A name that is another tag's name or synonym, or one of this tag's synonyms,
  returns `409` `conflict` with `reason: tag_name_taken`, and `tagId` and
  `tagName` name the tag that holds it. Nothing changes.

### Edit synonyms

`POST /api/v1/tags/synonyms` adds a name to a tag's synonyms or removes one,
and returns the tag after the change.

```json
{ "id": 12, "action": "add", "name": "自己撮影" }
```

| Case | Result |
| --- | --- |
| `add` of a new name | `200`; the name is a synonym and a tentative tag becomes confirmed |
| `add` of a name already a synonym of `id` | `200`, unchanged |
| `add` of `id`'s own name or another tag's synonym | `409` `tag_name_taken` with `tagId` and `tagName` |
| `add` of another tag's original name | `409` `tag_merge_required` with that tag's `tagId` and `tagName`; nothing changes |
| The same `add` with `"mergeTagId": <tagId>` | `200`; that tag is merged into `id` |
| `remove` | `200`; the name is no longer a synonym, or the tag is unchanged when it was not one |

- `action` other than `add` or `remove` returns `400` `invalid_request`, and a
  missing `id` `404` `tag_not_found`.
- `mergeTagId` names the tag whose merge you accept. If another client gives
  the name to a different tag before you retry, the call fails with
  `tag_merge_required` again instead of merging a tag you did not see.

### Confirm, reject and delete tags

`POST /api/v1/tags/batch` confirms, rejects or deletes tags in one transaction.
There is no single-tag operation; for one tag send `"ids": [id]`.

```json
{ "action": "reject", "ids": [31, 45, 9999] }
```

| `action` | Applies to | Effect |
| --- | --- | --- |
| `confirm` | Tentative tags | The tag becomes confirmed |
| `reject` | Tentative tags | The tag is deleted and its original name enters the rejected names |
| `delete` | Confirmed tags | The tag is deleted; its name is not remembered |
| `setKind` | Every tag | The tag gets the kind `kindId` ([Tag kinds](#tag-kinds)) |
| `clearKind` | Every tag | The tag loses its kind |

- The response is `{ appliedIds, notFoundIds, notApplicableIds }`. The three
  lists do not overlap, together hold each sent id once, and keep the order of
  `ids`. A tag the action does not apply to, such as a confirmed tag sent to
  `reject`, is left unchanged and listed in `notApplicableIds`.
- `ids` holds 1 to 20,000 ids, duplicates counted, else `400` `too_many_tags`
  with `limit`. `action` outside the five values returns `400`
  `invalid_request`. A failed transaction returns `500` `internal` and changes
  nothing.

### Rejected names

A tentative attach skips a rejected name
([Add tags as tentative tags](#add-tags-as-tentative-tags)).

- `GET /api/v1/tags/rejected-names` returns `{ items, total, nextCursor? }` in
  natural name order.
  `limit` is 1 to 200 and defaults to 100; pass `nextCursor` back as `cursor`
  until it is absent. `total` counts every rejected name. `limit` out of range
  returns `400` `invalid_request`, and an unreadable cursor adds
  `reason: invalid_cursor`.
- `DELETE /api/v1/tags/rejected-names?name=…` removes one name, so the next
  tentative attach of that name creates a tag again.
  The response is `{ name, removed }`: the normalized name that was matched,
  and `false` when the name was not in the list and nothing changed. A missing
  `name` returns `400` `invalid_request`.

### Tag kinds

A kind, such as `Genre` or `Work`, groups tags; a tag has at most one kind. Kinds are
named by the `id` in the body, as people are.

| Operation | Request | Response |
| --- | --- | --- |
| List | `GET /api/v1/tag-kinds` | `{ items }`: every kind in `id` order, each `{ id, name, tagCount, createdAt }` |
| Create | `POST /api/v1/tag-kinds` with `{ name }` | `200` and the kind |
| Rename | `POST /api/v1/tag-kinds/update` with `{ id, name }` | `200` and the kind; the same name as now changes nothing |
| Delete | `POST /api/v1/tag-kinds/delete` with `{ ids }` | `{ deletedIds, notFoundIds }` in `ids` order; the kinds' tags remain without a kind |

- A kind name follows the tag name rules: a name that breaks them returns
  `400` `tag_name_empty`, `tag_name_control_characters` or
  `tag_name_too_long`. A name another kind has returns `409` `conflict` with
  `reason: tag_kind_name_taken`, and `tagName` holds that kind's name. Nothing
  changes.
- A rename of a missing kind returns `404` `tag_kind_not_found`. `ids` empty or
  over 20,000 entries returns `400` `invalid_request`.
- `tagCount` counts the kind's tags, tentative ones included.

Set a kind on tags with `POST /api/v1/tags/batch`; `kindId` goes with
`setKind` only.

```json
{ "action": "setKind", "kindId": 2, "ids": [12, 31] }
```

- `setKind` and `clearKind` do not confirm a tentative tag. A tag that already
  has the kind, or no kind for `clearKind`, is listed in `notApplicableIds`.
- `setKind` without `kindId`, or `kindId` with another action, returns `400`
  `invalid_request`. A `kindId` with no kind returns `404`
  `tag_kind_not_found` and changes nothing.
- Read the result with `GET /api/v1/tags?kind=2`. The tags on a video
  (`ExternalVideoTag`) do not carry a kind; read it from `GET /api/v1/tags`.

### Example: merge spelling variants

An agent reads the tentative tags page by page, groups the names that mean the
same thing, and merges each group into one tag.

```mermaid
sequenceDiagram
  participant A as Agent
  participant V as VVMDM
  A->>V: GET /api/v1/tags?tentative=true&limit=200
  A->>V: GET with nextCursor until it is absent
  A->>V: POST /api/v1/tags/merge for each group
  A->>V: POST /api/v1/tags/batch to confirm or reject the rest
```

1. Read every tentative tag with `tentative=true&limit=200`, passing
   `nextCursor` back as `cursor` until it is absent.
2. Group variants of one name, such as `selfie`, `セルフィー` and `自撮り`, and
   pick the target of each group, such as the tag on the most videos.
3. Merge each group with `POST /api/v1/tags/merge`. The sources' names become
   synonyms of the target, so later attaches of those spellings reach the
   target.
4. Confirm the tags to keep and reject the rest with `POST /api/v1/tags/batch`.

```sh
# 1. List the tentative tags, most used first.
curl -s -H "Authorization: Bearer $TOKEN" \
  "$BASE/api/v1/tags?tentative=true&sort=countDesc&limit=200" |
  jq -r '.items[] | [.id, .name, .videoCount] | @tsv'

# 3. Merge the variants into the target 12.
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "$BASE/api/v1/tags/merge" -d '{"targetId":12,"sourceIds":[31,45]}'

# 4. Reject the names that are not tags.
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "$BASE/api/v1/tags/batch" -d '{"action":"reject","ids":[77,78]}'
```

## Set display names

`POST /api/v1/video-display-names` sets or clears the display names of several
videos. A display name is shown on the screens and as this API's `title`, and is
used for sorting and search; the file is not renamed.

```json
{ "items": [{ "video": { "path": "/media/videos/clip.mp4" }, "displayName": "旅行 2024 夏" },
            { "video": { "id": 12 }, "displayName": null }] }
```

- `video` has exactly one of `id`, `contentKey` and `path`. `displayName` is
  required; `null` or a string that is empty after trimming clears it, and the
  title returns to `fileTitle`. 1 to 20000 items; the body is limited to 32 MiB.
- A display name belongs to the content (`contentKey`): it survives a move, and
  every location with the same content shows it. Several videos can share a
  name.
- The response is
  `{ items: [{ video: { id, contentKey }, title, fileTitle, displayName }] }`,
  with values after the change, in the order of `items`.
- The request runs in one transaction; any of these errors applies nothing and
  gives `index` in `items`:

  | Condition | Error |
  | --- | --- |
  | The video cannot be found | `404` (`video_not_found`) |
  | The name contains control characters | `400` (`display_name_control_characters`) |
  | The name is longer than 200 characters | `400` (`display_name_too_long`, `limit: 200`) |

## Change the cover thumbnail position

`POST /api/v1/video-thumbnails` regenerates the cover thumbnails of several
videos from the given positions.

```json
{ "items": [{ "video": { "contentKey": "…" }, "positionMs": 12500 },
            { "video": { "id": 12 }, "positionMs": null }] }
```

- `positionMs` is required: milliseconds from the start, at least 0 and less
  than the duration. `null` clears it and regenerates at the automatic position.
- A request takes 1 to 20 items, because each item generates an image; more
  returns `400` (`too_many_videos`, `limit: 20`). Send larger sets 20 at a time
  in sequence.
- The response is `{ items: [{ video: { id, contentKey }, thumbnailPositionMs }] }`.
  It returns after generation, which can take several seconds per item.

The request validates every item, then generates one item at a time in the
order of `items`, stopping at the first failure.

```mermaid
flowchart LR
  req[Request] --> valid{All items valid?}
  valid -->|no| none[Error, nothing applied]
  valid -->|yes| item[Next item]
  item --> gen{Reload and generate ok?}
  gen -->|yes| more{More items?}
  more -->|yes| item
  more -->|no| ok[200]
  gen -->|no| stop[Error with index]
```

| Condition | Error |
| --- | --- |
| The video cannot be found | `404` (`video_not_found`) |
| No location of the video can be opened | `404` (`file_unavailable`) |
| The position is negative, or at or past the duration | `400` (`thumbnail_position_out_of_range`, duration in `limit`) |
| The video has not been analysed yet | `409` (`duration_unknown`) |
| The image cannot be generated | `409` (`thumbnail_frame_unavailable`) |
| Unexpected failure during generation | `500` |

Every error carries `index`. Because a scan can change videos during
generation, each item reloads its video and location just before generating,
so a validation error can also stop the request partway. When it stops, items
before `index` are applied, and that item and the rest are not. To continue,
fix or drop the item at `index` and resend from `index` on; resending an applied
item only regenerates it at the same position.

## Set the cover image

`POST /api/v1/video-images` puts an image in place of a video's thumbnail,
fitted to the thumbnail's shape as `fit` says.

```sh
jq -n --rawfile image <(base64 -w0 cover.jpg) \
  '{ video: { contentKey: "…" }, image: $image, fit: "whole" }' |
  curl -X POST -H "Authorization: Bearer $TOKEN" \
    -H "Content-Type: application/json" -d @- "$BASE/api/v1/video-images"
```

- `image` is the file in standard Base64: a PNG, JPEG or still WebP of at most
  120 megapixels, whose Base64 fits in the 32 MiB body (a file of about
  24 MiB). Anything else returns `400` with `image_invalid`, or
  `image_too_large` and the pixel count as `limit`.
- `fit` is optional. `fill`, the default, crops the centred image to the
  frame. `whole` shows all of the image, as the screen's `Whole image` does,
  and fills the rest of the frame with a dark blurred copy of it.
- One request sets one video; an unknown video returns `404`
  (`video_not_found`).
- `hasImage` in the list tells whether a video has such an image. Remove it by
  [setting a position](#change-the-cover-thumbnail-position), with
  `positionMs: null` for the automatic frame.

## Set work information

A video's work information is its code, description, dates, people,
organizations, URLs and external IDs. People and organizations are entities of
their own, which the video references by id. The source of truth is
[api/external-v1.yaml](../../api/external-v1.yaml).

### Write videos

`POST /api/v1/video-work-info` changes the work information of several
videos. Only the properties sent change.

```json
{ "items": [ { "video": { "path": "/media/a.mp4" },
               "workInfo": { "code": "ABC-123",
                             "dates": [ { "kind": "release", "date": "2024-06" } ],
                             "people": [ { "role": "performer", "person": { "id": 7 } } ],
                             "organizations": [ { "role": "maker", "organization": { "id": 2 } } ],
                             "urls": [ "https://example.com/abc-123" ],
                             "externalIds": [ { "source": "example", "value": "abc123" } ] } },
             { "video": { "id": 12 }, "workInfo": { "description": null } } ] }
```

- A property that is absent from `workInfo` keeps its value, so `{}` changes
  nothing. A property that is `null`, empty after trimming or `[]` is cleared;
  to clear everything, send all seven properties that way.
- A list replaces the whole stored list. To add one URL or person, read the
  video, add the entry and send that list.
- 1 to 20000 items in one transaction. Any error applies nothing and gives
  `index` in `items`; items for the same video apply in order.
- The response is `{ items: [{ video: { id, contentKey }, workInfo }] }` in the
  order of `items`. Repeating a request returns `200` and changes nothing,
  including `updatedAt`.
- Every video read (`GET /api/v1/videos`, `GET /api/v1/videos/lookup`) carries
  `workInfo`. In this API an unset `code` or `description` is `null` and an
  empty list is `[]`.

The fields follow these rules; the full list is in
[api/external-v1.yaml](../../api/external-v1.yaml).

| Field | Rule |
| --- | --- |
| `code` | At most 100 characters |
| `description` | At most 10,000 characters; line feeds allowed |
| `dates[]` | `kind` is `release`, `recorded` or `published`, one per kind; `date` is `YYYY`, `YYYY-MM` or `YYYY-MM-DD` |
| `people[]` | `role` is `performer`, `director`, `photographer` or `streamer`; `person.id` exists; up to 100 per role |
| `organizations[]` | `role` is `maker` or `label`; `organization.id` exists; up to 20 per role |
| `urls[]` | Absolute `http` or `https` URLs of at most 2,048 characters, no repeats; the `limit` of `work_info_too_many` is the accepted count |
| `externalIds[]` | Up to 20; `source` at most 50 characters, `value` at most 200, no repeats |

No string may contain control characters. A broken rule returns `400` with a
`work_info_*` reason, `field` (the path inside that item's `workInfo`, such as
`people[0].person.id`) and, for a limit, `limit`. A person or organization id
that does not exist returns `404` (`person_not_found` or
`organization_not_found`) with `field`; a video that cannot be found returns
`404` (`video_not_found`).

### Manage people and organizations

People live under `/api/v1/people` and organizations under
`/api/v1/organizations`, with the same five operations. An organization also
has `parent`, which is `null` at the root, and accepts `parentId`. A person also
has `profile`, which is `{}` when nothing is known, and accepts it on create and
update.

| Operation | Request | Response |
| --- | --- | --- |
| List | `GET …?q=&sort=&cursor=&limit=`, as [List tags](#list-tags); people also take `sort=ageAsc` or `ageDesc` | `{ items, total, totalAll, nextCursor? }` |
| Look up | `GET …?source=example&externalId=42` | The one entity holding that external ID in `items`, or empty `items` |
| Create | `POST …` with `{ names, externalIds?, parentId?, profile?, organizationProfile? }`; `names` lists every name, the display name first, and `[]` creates a provisional person | `200` and the entity |
| Update | `POST …/update` with `{ id, …fields }`; `names` replaces the list and `name` respells only the display name, one of them at a time | `200` and the entity; absent fields stay, a given list replaces the stored one, `null` empties it |
| Merge | `POST …/merge` with `{ targetId, sourceIds }` | `{ person or organization, notFoundIds }`; the sources' names follow the target's, each spelling once |
| Delete | `POST …/delete` with `{ ids }` | `{ deletedIds, notFoundIds }` in `ids` order |

- An external ID names at most one entity of a kind. Creating or updating an
  entity with an external ID that another entity holds returns `409`
  (`external_id_taken`, `field: externalIds[i]`).
- `sourceIds` and `ids` take 1 to 20000 ids; outside that range is `400`
  (`work_info_too_many`, `field`, `limit`). A merge whose sources include
  `targetId` is `400` (`merge_same_person` or `merge_same_organization`).
- `profile` holds `gender`, `birthDate`, `deathDate`, `birthplace`,
  `heightCm`, `bustCm`, `waistCm`, `hipsCm`, `cup`, `bloodType`,
  `careerStartYear`, `careerEndYear`, `bio` and `links`. On update, each
  property given replaces that field and `null` clears it. A value out of range
  or format is `400` with a `work_info_*` reason and `field: profile.<name>`;
  the ranges are in [People: profiles](../design-docs/people.md#what-a-valid-profile-is).
  `profile` sent for an organization is `400` (`invalid_request`).
- An organization's profile is sent as `organizationProfile` and returned as
  `profile`: `foundedDate`, `dissolvedDate`, `location`, `bio` and
  `links`, with the same rules and `field: organizationProfile.<name>`.
- `POST …/image` with `{ id, image }` sets the entity's image, scaled down to
  at most 800 px on its long side, or removes it with `image: null`. The formats
  and limits are those of [the cover image](#set-the-cover-image). `hasImage`
  tells whether there is one. Each connected VVMDM this one reads changes the
  image of its entity of the same name too, also after a reframe; one that is
  not connected keeps the image it has.
- `GET …/image?id=12` returns the stored image as a JPEG with an `ETag`; send it
  back as `If-None-Match` to get `304` while the image is unchanged. Without an
  image it returns `404` (`image_not_found`).
- `POST /api/v1/people/image/reframe` cuts a person's stored image down to a
  portrait ([Reframe a person's image](#reframe-a-persons-image)).
- `ageAsc` lists the youngest first (newest birth date) and `ageDesc` the
  oldest first. A partial birth date counts as its first possible day, and
  people without one come last in both. Either sort on organizations is `400`
  (`invalid_request`).
- A merge fills each profile field the target lacks from the first source in
  `sourceIds` that has it, skipping a value that contradicts the rest of the
  profile (a death date before the birth date, a career end before its start).

### Reframe a person's image

`POST /api/v1/people/image/reframe` cuts a 2:3 portrait out of the stored image
of a person and stores it in place of that image, as `Reframe the face…` does
on the person page. Read the image first with `GET /api/v1/people/image` to choose
where to cut.

```sh
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{ "id": 12, "x": 0.4, "y": 0.3, "width": 0.25 }' \
  "$BASE/api/v1/people/image/reframe"
```

| Property | Meaning | When omitted |
| --- | --- | --- |
| `id` | The person | `400` (`invalid_request`) |
| `x` | Centre of the portrait, 0 to 1 of the image's width from the left | `0.5` |
| `y` | Centre of the portrait, 0 to 1 of the image's height from the top | `0.5` |
| `width` | Width of the portrait, over 0 and at most 1 of the image's width; its height follows from 2:3 | The widest that fits |

- A portrait that is too wide or crosses an edge is narrowed or moved to fit
  inside the image, and one narrower than 5% of the image's long side is
  widened to that.
- The result is 800 px high. The rest of the image is lost, and a second
  request cuts the result of the first; send the image again with
  `POST /api/v1/people/image` to start over.
- The response is the person. A missing person returns `404`
  (`person_not_found`), one without an image `404` (`image_not_found`), and a
  value out of range `400` (`invalid_request`).

### Example: write what a scraper found

Look each performer up by the external site's ID, create the person only when
the lookup is empty, then write the video once with the ids. When another
client creates the same person between the lookup and the create, the create
returns `409` (`external_id_taken`); look the person up again and use that id.

```mermaid
sequenceDiagram
  participant S as Scraper
  participant V as VVMDM
  S->>V: GET /api/v1/people?source=example&externalId=42
  alt items is empty
    S->>V: POST /api/v1/people
    opt 409 external_id_taken
      S->>V: GET /api/v1/people?source=example&externalId=42
    end
  end
  S->>V: POST /api/v1/video-work-info with the person's id
```

```sh
# 1. Look the performer up by the external ID.
lookup() {
  curl -s -H "Authorization: Bearer $TOKEN" \
    "$BASE/api/v1/people?source=example&externalId=42" | jq '.items[0].id // empty'
}
ID=$(lookup)

# 2. Create the performer only when the lookup found none. A 409 response has no
#    id: another client created the person first, so look it up again.
[ -n "$ID" ] || ID=$(curl -s -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" "$BASE/api/v1/people" \
  -d '{"name":"山田 花子","externalIds":[{"source":"example","value":"42"}]}' | jq '.id // empty')
[ -n "$ID" ] || ID=$(lookup)

# 3. Write the video with the id.
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "$BASE/api/v1/video-work-info" \
  -d '{"items":[{"video":{"contentKey":"…"},"workInfo":{"code":"ABC-123","people":[{"role":"performer","person":{"id":'"$ID"'}}]}}]}'
```

## Example: integrate a scraper

This flow looks up newly scanned videos on an external site and tags them with
what it finds.

```mermaid
sequenceDiagram
  participant S as Scraper
  participant V as VVMDM
  participant E as External site
  S->>V: POST /api/v1/scans
  S->>V: GET /api/v1/scans/current until finished
  S->>V: GET /api/v1/videos from the start
  S->>E: Search new videos
  S->>V: POST /api/v1/video-tags
  S->>V: POST /api/v1/video-display-names
```

1. Start a scan and wait until `status` is `done`, `partial` or `failed`
   ([Scans](#scans)).
2. Read the list from the start and treat each unrecorded `contentKey` as a new
   video. `contentKey` survives a file move, so key your records on it.
3. Search the external site by `locations[].path` or `title`. To recheck a video
   later, use `GET /api/v1/videos/lookup?contentKey=…`.
4. Add the names found with `POST /api/v1/video-tags`, one request per set of
   videos that get the same names. Send names produced automatically, such as
   by an LLM, with `"tentative": true` so the user confirms them; a rejected
   name is not created again and returns in `skippedTags`.
5. Set the official title found as the display name with
   `POST /api/v1/video-display-names`.

```sh
# 2. Pick up contentKey and the primary path from the list (paging is in "Read the video list").
curl -s -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/videos?limit=200" |
  jq -r '.items[] | [.contentKey, .locations[0].path] | @tsv'

# 4. Add the tags found. Names produced automatically are created as tentative tags.
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "$BASE/api/v1/video-tags" \
  -d '{"videos":[{"contentKey":"…"}],"action":"add","tags":["猫","旅行"],"tentative":true}'

# 5. Set the title found as the display name.
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "$BASE/api/v1/video-display-names" \
  -d '{"items":[{"video":{"contentKey":"…"},"displayName":"旅行 2024 夏"}]}'
```

- `replace` also overwrites tags added by hand on the screens. When people use
  the screens too, send only the difference with `add` and `remove`.
- On `404`, drop the video at `index` from your records or look it up again,
  then resend.

## Use from MCP

The MCP server at `/mcp` (Streamable HTTP) exposes the same operations as tools,
with the same token.

```sh
claude mcp add --transport http vv https://vv.example/mcp --header "Authorization: Bearer vvt_…"
```

| Tool | Operation |
| --- | --- |
| `list_videos` | `GET /api/v1/videos` |
| `get_video` | `GET /api/v1/videos/lookup` |
| `list_peers` | `GET /api/v1/peers` |
| `list_tags` | `GET /api/v1/tags`; `limit` defaults to 100 in the tool |
| `update_video_tags` | `POST /api/v1/video-tags` |
| `start_scan` | `POST /api/v1/scans` |
| `get_current_scan` | `GET /api/v1/scans/current` |
| `update_video_display_names` | `POST /api/v1/video-display-names` |
| `update_video_thumbnails` | `POST /api/v1/video-thumbnails` |
| `merge_tags` | `POST /api/v1/tags/merge` |
| `rename_tag` | `POST /api/v1/tags/rename` |
| `update_tag_synonyms` | `POST /api/v1/tags/synonyms` |
| `batch_tags` | `POST /api/v1/tags/batch` |
| `list_rejected_tag_names` | `GET /api/v1/tags/rejected-names`; `limit` defaults to 100 |
| `forget_rejected_tag_name` | `DELETE /api/v1/tags/rejected-names` |
| `set_video_image` | `POST /api/v1/video-images` |
| `update_video_work_info` | `POST /api/v1/video-work-info` |
| `list_people`, `list_organizations` | `GET /api/v1/people`, `GET /api/v1/organizations`; `limit` defaults to 100 in the tool |
| `create_person`, `create_organization` | `POST /api/v1/people`, `POST /api/v1/organizations` |
| `update_person`, `update_organization` | `POST /api/v1/people/update`, `POST /api/v1/organizations/update` |
| `merge_people`, `merge_organizations` | `POST /api/v1/people/merge`, `POST /api/v1/organizations/merge` |
| `get_person_image`, `get_organization_image` | `GET /api/v1/people/image`, `GET /api/v1/organizations/image`; the result is image content, not JSON |
| `set_person_image`, `set_organization_image` | `POST /api/v1/people/image`, `POST /api/v1/organizations/image` |
| `reframe_person_image` | `POST /api/v1/people/image/reframe` |
| `delete_people`, `delete_organizations` | `POST /api/v1/people/delete`, `POST /api/v1/organizations/delete` |
| `list_tag_kinds` | `GET /api/v1/tag-kinds` |
| `create_tag_kind` | `POST /api/v1/tag-kinds` |
| `rename_tag_kind` | `POST /api/v1/tag-kinds/update` |
| `delete_tag_kinds` | `POST /api/v1/tag-kinds/delete` |

- Tool arguments have the shape of the operation's query and body, and the
  structured result the shape of its response body. An operation error is a
  tool result with `isError: true` and the [error body](#call-the-api).
- Only `POST /mcp` is accepted, with `application/json` responses; the server
  keeps no session, so `GET` and `DELETE` return `405`.
- A missing or invalid token returns `401` with `WWW-Authenticate: Bearer`
  before MCP processing. Revoking the token cuts off tools in progress.
