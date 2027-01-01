# Paired library: reading another VVMDM

A VVMDM paired with other VVMDMs on the LAN (each a **peer**, a node it
reads through a **link**) answers its own screens with the videos, groups and
smart folders of all of them, without copying anything: it calls each peer's
screen API, merges the answers with its own and returns them in the shapes the
screens already read. The
pairing use case lives in `internal/app` (`Pairing`), the HTTP client to the
peer in [`internal/peer`](../../internal/peer), the merge and forwarding in
`internal/httpapi/peer*.go`, and their pure rules in `internal/domain`.

The diagram shows one screen request answered by both nodes.

```mermaid
flowchart LR
  browser[Browser] -->|cookie| local[Local HTTP layer]
  local --> store[Local store]
  local -->|peer credential| peer[Peer HTTP layer]
  peer --> peerstore[Peer store]
  local --> merge[Merge and id rewrite]
  merge --> browser
```

## Pairing and the peer credential

Pairing is one-directional: node B sends A's pairing code to A, A stores a
grant that lets B read A and answers with the secret B presents from then on
as `Authorization: VV-Peer <secret>`, and B stores the link. A never connects
to B, so B needs no address of its own and no inbound reachability. Each node
holds up to 8 **links** (the nodes it reads) and at most one **grant** (the
node that reads it); links and the grant are independent rows, created and
removed on their own, and may name the same node.

```mermaid
sequenceDiagram
  participant O as Owner of B
  participant B as Node B (reader)
  participant A as Node A (read)
  O->>A: Show pairing code
  O->>B: A's address and code
  B->>A: POST /api/peer/pairings with code and B's identity
  Note over A: checks the code, stores the grant for B
  A-->>B: 201, node id and the secret for B
  Note over B: stores the link to A with that secret
  B->>A: GET /api/events with the secret
```

| Decision | Reason |
| --- | --- |
| One pairing grants one direction; a mutual library is two pairings, one from each side | The owner of a node that only reads, such as a laptop running `task dev` on `127.0.0.1`, cannot be reached by the other node; a pairing that needed both directions failed for them with "could not reach this one" |
| A never calls B back, and the request carries no address or secret of B's | The callback existed only to give A credentials for reading B and to prove B's address; with one direction neither is needed, and the reader's own certificate needs no confirmation |
| The link and the grant are separate rows (`peer_link`, `peer_grant`) with their own removal | Removing one direction leaves the other intact, so a node that is both read and reading keeps what the owner did not remove |
| Migration `00083` turns a mutual `peer` row into a link and a grant to the same node | Nobody is silently unpaired by the upgrade; a row the peer had revoked keeps only a revoked link, since its reader no longer holds a valid secret |
| B's owner confirms A's certificate after `certificate_untrusted`, and B pins it | This is the only certificate anyone needs to trust: the reader's own is never presented to anyone |

| Rejected | Why |
| --- | --- |
| Keeping the mutual pairing and letting the owner skip the callback | Both nodes would still hold a link and reconnect to each other, so the unreachable side stayed `unreachable` forever |
| One row with both directions as nullable columns | Removing a direction would leave half rows whose meaning the code had to infer |
| Letting the read node show the reader's library through the grant | The grant is the reader's credential on the read node; the read node holds nothing it could present to the reader |

The reader reads the read node's own `/api/*` operations, so no third contract
drifts from the shapes the screens use. The credential reaches an allow-list
(`internal/httpapi/peer_operations.go`): the entity operations the
[remote boundary](#remote-ids) forwards or calls on the peer, which it derives
from the same table, plus a short list of lists, creations, operations over a
selection, favorites, watch history, `/api/events` and `/api/peer/*`, and the
[external video operations](#the-external-api-reaches-a-links-videos). Anything else answers `403` with
reason `peer_not_allowed`, so a compromised reader cannot reach media folders,
scans, settings, the account, API tokens, playlists or activity; a test fails
when the list reaches one of them. The request's audience is the owner unless
`X-VV-Peer-Audience: guest` lowers it, so the read node filters with the
viewer's audience before paging ([authentication.md](authentication.md)).
Its folder scope is the reader's switches for that link, sent in
`X-VV-Peer-Excluded-Folders` with every request, never the read node's own
([media-folder-switches.md](media-folder-switches.md#a-links-folders-keep-their-switches-on-the-reading-node)).

| Rule | Reason |
| --- | --- |
| Versions are not compared; pairing, the handshake and every reconnection carry the release `version` only so the Pairing page shows the peer's | `version` is a build label (the commit SHA in the CI image, `dev` in a local or untagged build), so two builds of the same source differ in it, and a gate on it refused them |
| The secret is per grant (`vvp_` plus 32 random bytes), hashed on the read node and kept in `peer_grant`, in plain text in the reader's `peer_link`, not tied to `account_version` | A password change keeps the pairing, while it signs out sessions |
| The pairing code is 8 characters, one per node, valid 10 minutes, cleared by the pairing it completes and kept in memory | A restart ending the code is the wanted behaviour |
| A node reads up to 8 nodes and is read by at most one. A ninth link answers `409 peer_limit` before the other node is asked; a node already read, a second grant and the code of a node that is already read answer `409 already_paired` | Each merged page asks every link once within one response timeout; the owner removes a pairing or the access first |
| `domain.CheckNewLink` holds the limit and the same-node refusal, and `PeerStore.AddLink` checks it again over the links its transaction reads | Two pairings at once cannot pass the limit or read one node twice |
| A link refused after the other node answered asks that node to drop the grant it gave (`DELETE /api/peer/pairings/{nodeId}`) | The node id is known only from the answer, and a grant nobody holds would block that node's next pairing |
| HTTPS verifies with the system roots; on failure the owner confirms the certificate's SPKI fingerprint, which pins it, and the Settings page calls an unpinned certificate untrusted rather than changed | A public certificate rotates every 90 days; a self-signed one is pinned once |
| The client keeps one keep-alive transport per pin and response-header timeout, with up to 16 idle connections to a node | A page proxies dozens of thumbnails at once; a new connection per request, and a TLS handshake for an HTTPS node, was paid on every one |
| A forwarded answer keeps its type only for media, subtitles, images, JSON and plain text, and always carries `nosniff` and a sandbox CSP; any other type downloads | The answer is served from this node's origin, where a page from the peer would act with the owner's session |

| Rejected | Why |
| --- | --- |
| A separate peer contract with its own generated client | It would restate about 30 screen operations and drift from them |
| Reusing API tokens | A credential change revokes them |
| Refusing a peer whose `version`, or a hash of the API definition, differs | A label refuses identical code, and a hash refuses the whole library over one changed operation; the owner compares the versions the Pairing page shows instead |

### Mixed versions

Each node serves the screen API of its own release, so a request the other
release does not know fails like any other failed peer request: the list or
operation skips or reports the peer's part, and the connection stays up. For
example, peer request bodies reject unknown fields, so a peer older than
`openVideoId` answers `400 invalid_request` to `POST /api/peer/related`, and
the related list leaves out that peer's videos
([related-videos.md](related-videos.md)). A read node that still pairs
mutually answers the one-way pairing request with `400 invalid_request`, which
the reader reports as an older build to update. A read node older than the
folder switches refuses `GET /api/peer/media-folders`, so the reader logs it
and keeps an empty snapshot, and it ignores
`X-VV-Peer-Excluded-Folders`. Owners keep both nodes on the
same release; the Pairing page shows the peer's version next to its name.

## Connection state

`app.Pairing` holds each link's state the Settings page and the notice show,
and publishes a `peer` event, which carries the whole `PeerState`, on each
change of any link's state or of the grant. Each link has its own connection
loop, state, generation and stop function, and one open `/api/events` stream
to its node is that link's liveness signal, so one link's failures and retry
delays never reach another. The read node has no connection of its own: it
serves the reader's requests and shows the grant.

```mermaid
stateDiagram-v2
  [*] --> connected: pairing succeeds
  connected --> unreachable: stream or request fails
  unreachable --> connected: stream opens again
  connected --> revoked: 401 peer_unknown
  unreachable --> revoked: 401 peer_unknown
  revoked --> [*]: owner removes the link
  connected --> [*]: owner unpairs
  unreachable --> [*]: owner unpairs
```

`GET /api/peer` lists the links in slot order; a link that is not there is not
listed, so there is no `unpaired` state. The stream also carries the peer's
`video`, `group` and `smartFolder` events, which arrive here with the ids of
that link's slot so open screens refresh its items. A
failed stream retries after 5 s, doubling to 60 s, or at once after pairing,
an address change or a certificate confirmation. `unreachable` names a
reason (`network` or `certificate`); an address that answers the handshake
with another node id gives `network`. Moving from `connected` to
`unreachable`, and into `connected`, logs one info line with the reason and
error; each failed retry logs at debug level. While the peer is not
`connected`, reads skip it without a request and answer with the local part,
so a list never waits 10 s per page for a stopped peer. A `401 peer_unknown`
from the peer, which a node that withdrew the access or was wiped answers
alike, marks the link revoked in the store and moves to `revoked`. The state
is in memory: a start begins `unreachable` until the stream opens, or
`revoked` when the link is marked so.

Unpairing one link on the reader (`DELETE /api/peer/links/{nodeId}`) stops its
stream, tells its node best effort (`DELETE /api/peer/pairings/{nodeId}` with
the credential, which drops the grant) and deletes that link alone; the address
and certificate operations name the link by its node id the same way. Withdrawing the access on the read node deletes
the grant and cancels the reader's requests in flight; the reader learns it
from its next request's `401`.

## Remote ids

An entity of a link is addressed by its id plus the link's slot times `2^40`
([`internal/domain/remote_id.go`](../../internal/domain/remote_id.go)), and a
request whose path id carries an offset is forwarded to the link of that slot
with the ids of the answer rewritten into the same slot.

```mermaid
flowchart LR
  req[Request with id] --> off{id div 2^40}
  off -->|0| local[Local handler]
  off -->|slot| kept{Kept on each node?}
  kept -->|answered here| here[Local handler, both nodes' data]
  kept -->|not offered| notfound[404 not_found]
  kept -->|no| link{Link in the slot?}
  link -->|none| notfound
  link -->|yes| fwd[Forward id mod 2^40 to that link]
  fwd --> rewrite[Rewrite ids and URLs into the slot]
```

| Decision | Why |
| --- | --- |
| `PeerStore.AddLink` takes the slot from the `peer.next_slot` counter in the same transaction and never gives a slot twice; the link upgraded from one link keeps slot 1 | A bookmarked remote id cannot open another node's entity after an unpairing and a new pairing; `2^53` admits slots up to 8191 |
| The Forwarder and every call to a link take that link's slot; the slot of a request's path id goes with the request to the translators and the kept handlers | Every call reaches the one link the ids name |
| A body or query naming ids of two links, or of this node and a link, answers `400 mixed_nodes`; ids of another link in a forwarded query are dropped | A write must never send one link's ids to another, where they name other entities |
| The undo token of a link's organize carries its slot (`peer.{slot}.{token}`) | The undo is forwarded to the link that issued it |
| An id a link answers outside `0` to `2^40 - 1` becomes that link's id `0`, which names nothing | A faulty or hostile link cannot answer an id that carries into another slot and address another link's entity |

Every operation whose path starts with an entity collection
(`/api/videos/{id}`, `/api/groups/{id}`, `/api/tags/{id}`,
`/api/tag-kinds/{id}`, `/api/people/{id}`, `/api/organizations/{id}`,
`/api/virtual-videos/{id}`) is offered for a
remote id by default. The boundary
(`internal/httpapi/peer_boundary.go`) is built at start from the operation
table that `task generate` emits from `api/openapi.yaml`; one Go table names
the operations kept on each node, with the reason, and whether this node
answers them itself. A new operation under a collection is therefore forwarded
with no change, and a peer on an older release answers one it does not know
with its own `404`, which passes through ([Mixed versions](#mixed-versions)).

Every path parameter and generated type is `int64`, and every slot's ids stay
below JavaScript's safe integer, so the screens change no route or type. Answers are
decoded into the generated type their response schema names and rewritten by
the rewriter registered under that name, because only the type says whether an
`id` names a video or a tag; a schema without ids is registered as kept as it
is. Request bodies are translated by their request schema and path parameters
after the entity id by their name. A test fails when an entity operation is
neither forwarded nor kept, when a forwarded JSON answer has no rewriter, or
when a body's id field or a path parameter has no translator; such an
operation answers `404` until one is added, rather than forwarding wrong ids.

The spec says which response fields are ids and of which kind. `task generate`
lists, for each JSON response schema, every integer or integer array named
`id`, `ids`, `*Id` or `*Ids` at any depth, as a JSON pointer with its kind
(`gen.ScreenResponseIDs`). The kind is read from `x-vv-entity` as the
[assistant registry](assistant.md) reads it: on the property, on an id array's
items, or on the enclosing object for that object's own `id`. Generation fails
on a response id without a kind. An id whose entity a sibling `kind` field
names takes a kind for that union, such as `assistantLabel`, `smartRuleRef` or
`credit`; `selectionTarget` is a selection's video, or a group or smart folder
of a collections delete.

Code that decodes a peer answer rewrites it with a named function for its
response schema, never with id rewrites inline: the merged video, library and
watch-history lists, root folders, smart-folder lists, cards, details and item
pages, credit merges, and the tag and edit answers and summaries of a
selection. A rewriter registered for forwarding, or listed with these in
the test, is checked against the schema its generated type names.
`TestRemoteRewritesCoverEveryResponseID` builds an answer holding every listed
id for each such rewriter and checks the rewritten answer:

| Field kind | Required after the rewrite |
| --- | --- |
| `tag`, `tagKind`, `person`, `organization` in an object with a `name` | The local id of that name |
| Any other kind, or a vocabulary id without a `name` beside it | The offset form |
| Listed in the test as dropped, with the reason | Absent from the answer |

A new id field in a rewritten schema therefore fails the test until its
rewriter covers it, instead of reaching the screens in the peer's ids. The
related-video pages, whose peer ids rank the list before each video is
rewritten, are read for the peer's ids and stay outside the test.

The rewriters are hand-written rather than driven from `gen.ScreenResponseIDs`.
A driver would walk each decoded value by JSON pointer through reflection or a
second decode of every list page, and would still need hand-written code for
URLs, dropped fields, the peer's own values and a smart rule joined by the
names beside it. The test already fails on any id the hand-written code misses.
Media operations are proxied as byte streams with `Range` and the caching
headers passed through, since the browser has no session on the peer.

| Case | Behaviour |
| --- | --- |
| Videos, groups, smart folders, group items, media-folder roots | Always the offset form, both ways |
| Tags, tag kinds, people, organizations | The same-named local entity's id, else the offset form; a local id in a request goes to the peer's same-named entity, else `404` |
| A body naming this node's video or item, or another link's, with a remote path id | `400 invalid_request` with reason `mixed_nodes` |
| `open`, `probe` | Kept: `404 not_found` |
| Related videos, vocabulary deletes and merges | Kept: answered here from both nodes, as the sections below describe |
| A remote video's `progress` and `favorite`, a remote group's or smart folder's watch values and `favorite`, a remote person's `favorite` | The peer's, kept by the rewrite ([Progress, history and favorites](#progress-history-and-favorites)) |
| Playlists, activity | Not entity collections; they stay with each node |
| Forwarded write | The peer's status, `code` and `reason` |
| Peer lost during a forwarded request | `503` with reason `peer_unreachable`; the peer's write committed or did not |

## Merged lists

The video, library, folder-root and smart-folder lists, the watch history and
the related videos merge the local part and one part per link, in slot order.
The local part and the links' parts of one page are read concurrently, so a
page waits for its slowest side within the 10 s response timeout instead of the
sum of the sides.
One composite cursor (prefix `m2.`) holds a cursor, a done flag and a skipped
flag for each side by slot; a cursor of the one-peer form (`m1.`) is refused as
`invalid_cursor` like any cursor of another list, which restarts the list. A
cursor with more sides than this node and the link limit is refused the same
way, and a side whose slot no link holds now is dropped before any link is
asked, so a forged cursor cannot fan a page out past the links. A
list filter by a link's entity matches no local video and nothing on the other
links. The vocabulary lists and writes reach every link
([Vocabulary by name](#vocabulary-by-name)), and an operation over a selection
reaches every link it has a part on
([Edits of remote videos](#edits-of-remote-videos)). The group picker reaches
the first link.

A list answered to a peer carries `peerItems`, the cursor after each item and
its sort value, so the merge never decodes a link's opaque cursor and a video
added between pages shifts nothing. Items compare by the sort value every node
computes with the same rule; on equal values the local item comes first, then
the links in slot order. `total` is the sum of every part's total.

| Case | Behaviour |
| --- | --- |
| Filter by a local tag, kind, person or organization | Sent to each link by name; a name a link lacks makes its part empty |
| Link not `connected` when a listing starts | Not asked; that listing leaves it out to the end, so the page does not wait for it |
| Link fails during a listing | That listing skips it to the end; a reload shows it again |
| Link runs a version without the requested order, such as `editedDesc` | It refuses the request, so that listing leaves it out like a failed link |
| Link paired or connected during a listing | The listing does not hold it and leaves it out; a reload shows it |
| The same file on two nodes | Two items |

| Rejected | Why |
| --- | --- |
| A pairwise merge repeated per link | It needs each intermediate result's full page and loses the per-side cursors |
| Requesting the links one after another | A page would wait up to the response timeout per link |
| Extending `m1.` with optional fields | An `m1.` cursor names a peer without saying which link it was |

## Progress, history and favorites

A remote video's playback position, history and favorite live on the node
holding the video, because they are keyed by its content key there
([ARCHITECTURE.md](../../ARCHITECTURE.md#cross-cutting-invariants)); the
reading node forwards and merges them, and keeps no row of its own for them.

| Operation | Behaviour |
| --- | --- |
| `PUT /api/videos/{remoteId}/progress` | Forwarded; the position and history entry are saved on the peer, whose `Progress` is answered as it is |
| `PUT /api/favorites` | Ids split by slot; once every link named is `connected`, each link's part is sent as one request in its ids in slot order, then this node's part is applied in one transaction, and the `applied*` counts are summed |
| `GET /api/watch-history` | The pages of this node and every link merged by `playedAt`, newest first, this node's entry first on equal times and then the links in slot order, with one composite cursor; a link's entry ids carry its offset |
| `GET /api/watch-history/dates` | The union of the days of this node and every connected link |
| `DELETE /api/watch-history` | Every link's history is cleared in slot order, then this node's, since the screens show one history; while a link is not connected nothing is cleared |
| `DELETE /api/watch-history/{remoteId}` | Deleted on the peer |

A peer answer to the history list carries `peerItems`, the cursor after each
entry and its `playedAt` in Unix milliseconds, so the merge reuses the
[Merged lists](#merged-lists) rule and never decodes the peer's cursor. A link
that does not answer the list or the dates is left out, as in a merged list.

Writing the peer first repeats the vocabulary rule: while the peer is not
connected, or when it refuses, the write answers `503` with reason
`peer_unreachable` or the peer's error, and neither node changes. When the
peer gives no answer, this node is unchanged and the peer's write committed or
did not. A favorites change that a later link refuses leaves the earlier links
written, as a vocabulary write does. A change of a remote item never stays on
this node alone, so the two nodes never need reconciling.

| Rejected | Why |
| --- | --- |
| Storing a remote video's position or favorite on the node that played it | Each node would show its own; the screens show one library |
| Storing on both nodes and reconciling | A replay queue needs its own conflict handling, as for vocabulary |

## Vocabulary by name

Tags, tag kinds, people and organizations with the same name are one entity
on the screens; their lists merge every node's entries in memory with summed
counts. A kind's tag count is the exception: it counts the joined tags of
that kind, so it matches the tag list filtered by the kind and a tag both nodes
hold counts once. The tag tallies (`GET /api/tags/tallies`) count the same
joined tags, with this node's kind and tentative state, from one read of each
link's tag list. The connected links are read at once and joined in slot
order, so a remote-only entry carries the offset of the first link that holds
it. A page's cursor holds the sort key of its last entry (sort value, named or
provisional, name and id), as a single node's keyset cursor does, so an entry
that leaves the filtered list before the cursor, such as a person unfavorited
under the favorites filter, does not shift the next page past an entry.

| Rejected | Why |
| --- | --- |
| A position in the filtered list as the cursor | An entry leaving before it makes the next page skip one |
| Reloading the screen from the first page after a local change | It covers the screens' own changes only, not another tab's or node's |

A rename, merge or deletion of a tag, person or organization, making a tag's
synonym its canonical name (the `promote` action,
[tag-organizing.md](tag-organizing.md#promote-reaches-the-paired-nodes)), or emptying a
named person's names (the `unname` action,
[credit-names.md](credit-names.md#paired-nodes-share-the-display-name-only)),
on the reader first checks that every link is `connected`, and otherwise
answers `409` with reason `peer_unreachable` and the first such link's name in `Error.peer`. It
then checks the conflict here and, for a rename, in every link's list, so a
new name a link holds is refused with that link's name before any node
changes and the same rename succeeds once the name is free. It then writes
every link by name (`POST /api/peer/vocabulary`) in slot order, and writes the
local node last. A link that still refuses stops the write with that link's
status and its name in `Error.peer`; the links before it stay written, since a
deletion or merge has no inverse. The screens show that name where the error
shows: `Couldn't reach {name}` for `peer_unreachable`, and `On {name}:` before
the link's own refusal. A rename addressed by a remote
id renames the same name on the other links first and is then forwarded to the
id's own link. A merge whose destination and sources are all in one link's
offset form names no entry of the reader, so it goes to that link's merge by
id after the other links merged the same names. The read node never writes the reader: the same change made there changes that
node alone.

People and organizations may share a name on one node, and a name then does
not tell which of them the other node means. A change whose name another entry
of its node also has, outside the merge that carries it, is made on that node
alone, and a link that holds the name more than once applies no change by that
name. A link's own entry with a shared name, or none, is deleted there by id,
and a merge lists the remote sources that no link merged in `notFoundIds`.

| Rejected | Why |
| --- | --- |
| Applying the change to the lowest id of the name, as the lists join them | It renames, deletes or repaints another person on the link, and a deletion has no inverse |
| Refusing the change with `409` | Renaming one of two people is how the owner tells them apart |

Synonyms, kinds of a tag, tentative state, rejected names, profiles and links
stay per node, so a bulk confirmation, rejection or kind changes each tag on
the node its id names, the links first, and takes the kind by name, created
there when missing ([`peer_tag_batch.go`](../../internal/httpapi/peer_tag_batch.go)).
The count before a bulk deletion, rejection or merge adds the videos it
reaches on each connected link. Images [follow the name](#images-follow-the-name).

The `VocabularyChanges` use case in `internal/app` owns this order, the checks
before any write and the tag-name lock
([tag-organizing.md](tag-organizing.md#promote-reaches-the-paired-nodes)); it
reaches the links through the `domain.VocabularyLinks` port, which the HTTP
layer implements per request, and answers typed errors
(`domain.VocabularyLinkError`, `domain.VocabularyNameTakenError`, and
`domain.VocabularyStepError` naming the read of this node that failed) that
the screen API maps to its statuses and messages. The HTTP server cannot be
built without the use case, so no configuration answers these writes 500 or
skips the lock. Merges plan their names in the HTTP layer and send them
through the same use case.

The external API (`/api/v1` and `/mcp`) writes this node's vocabulary only,
except [images](#images-follow-the-name), batch deletion included
([external-api.md](../how-to/external-api.md)): its vocabulary lists show this
node's entries alone, so a deletion by name would remove entries on a node
they do not show.

| Rejected | Why |
| --- | --- |
| A node column or a cache of the peer's vocabulary | Pairing would change local data, and a cache goes stale |
| Applying locally and replaying later | A replay queue needs its own conflict handling |
| Writing the connected links and skipping the rest | A link that is down would keep the old name, and the screens would show two entries |
| Undoing the earlier links after a refusal | A deletion or merge has no inverse write |
| The external API's rename, merge or batch deletion reaching the links | Its caller addresses this node's ids and reads this node's lists only, and the how-to promises a change of this VVMDM only |

### Images follow the name

A face or logo reaches every node that holds the name, so a person made on the
reader and credited on a link's video shows the same face on both
([`peer_credit_images.go`](../../internal/httpapi/peer_credit_images.go)).

| Change on the reader | On the links |
| --- | --- |
| An image of this node's entry is set, reframed or removed, on the screens or through the external API | Each connected link's entry of the same name gets the same image, or loses its own |
| An entry is credited on a video of another node, whichever node holds the entry | The other node's entry takes the image when it has none, also when crediting just created it; an image it has stays |
| An image of a remote id is set or removed | Forwarded to the id's own link alone |

An entry without an image here shows the one of the first connected link whose
entry of the name has one: on its page, in the lists and on that link's videos
([`linkedImage`](../../internal/httpapi/peer_credit_images.go)). Its
`imageRevision` is then the link's in the offset form, and the image route of
this node's id answers with the link's image. This node's own videos show this
node's images only, since reading every link for each listed video costs a
request per person.

An image goes to no entry, and stands in for no missing one, when its name is
[shared](#vocabulary-by-name) on either node, since it may belong to another
person. A list does not check this for the revision it carries; the image route
then answers `404` and the screen shows the placeholder.

An image never fails the change that carries it. A link that is not connected
or refuses the image keeps what it has, the failure is logged, and the next
credit on one of its videos fills a missing image.

| Rejected | Why |
| --- | --- |
| Refusing an image while a link is down, as a rename does | A missing image leaves the names joined, and a later credit fills it |
| Copying the image only when crediting creates the entry | An image set after the credit would stay on one node |

## Collections

Groups belong to one node: a remote group is listed and opened with the
offset, and a group, `organize` operation or bundle with videos of both nodes
answers `400` with reason `mixed_nodes`. A smart folder of any node lists its
own node's matches plus the videos of this node and every other link matching
its rule, sent as name filters and merged by the folder's sort; its card adds
the other nodes' counts, one `POST /api/peer/rule-counts` per connected link
sent concurrently. A folder stores its rule in its own node's ids, so a tag,
kind, person or organization only another node has becomes the folder's node's
by name, created there when that node is the reader; a link's folder needs the
link to have it. `POST /api/collections/delete` runs one transaction per
node, this node's first and then each link's in slot order, and reports the
links' ids it could not delete.

## Related videos

The related list of any video ranks the videos of this node and every
connected link with the scorer of [related-videos.md](related-videos.md): the
node holding the open video supplies its clues, each node scores its own
candidates (`POST /api/peer/related`, sent to the links concurrently), and the
score-ordered pages merge by score, `addedAt` and id. The same-directory clue is 0 across nodes, since two disks
share no directory. When the peer holds the open video, the ranking request
names it by the peer's id (`openVideoId`), and the peer gives its videos in
that video's directory the folder points, as its own related list does.

## Edits of remote videos

An operation over a selection splits its targets by slot, applies the local
part in one transaction, then each link's part in one request in slot order,
and answers one `remote` with the applied counts summed and the ids no link
changed, with the reason of the first link that failed. Its summaries join
the links' tags, people and organizations by name in slot order, as the
vocabulary lists do, so one name is one row. A local smart folder
also reaches every connected link with its rule by name. Tags, people and
organizations go to each link by name, another link's included, and are
created there when missing, with their [image](#images-follow-the-name). Work
information of this node's video and the parent of its organization take a
link's entry here the same way. A
provisional person with a remote target answers `400` with reason
`provisional_person_remote`. Databases have no shared
transaction, so the local part and the other links' parts stay applied when a
link fails.

A single edit of a remote video is forwarded by its id. Its details editor
sends a person or organization new to the screen as `{"name": ...}` instead
of creating it here first, and the forwarding finds or creates it on the peer
by that name, so this node gains no row; a local video's save refuses a credit
by name with `400`. A local video's save that names a link's person or
organization, which the editor's picker offers, follows the rule of a
selection: the entry goes to this node by name and is created here with its
image when missing.

## The external API reaches a link's videos

An external request that names a link's videos, by remote id or by the `peer`
parameter of the list and the lookup, is sent to the same `/api/v1` operation
of that link, and its answer is rewritten into this node's ids
(`internal/httpapi/external_peers.go`). `/mcp` calls the same handlers.

```mermaid
flowchart LR
  tool[Tool] -->|Bearer token| ext[This node's /api/v1]
  ext --> names{Whose videos?}
  names -->|this node's| store[Local store]
  names -->|two nodes'| mixed[400 mixed_nodes]
  names -->|one link's| fwd[Link's /api/v1, peer credential]
  fwd --> rewrite[Rewrite ids into the slot]
```

| Decision | Why |
| --- | --- |
| The request goes to the link's external operation, so the peer credential reaches the seven video operations of `/api/v1` | One request stays one transaction on the link, with the same limits, item indexes and errors |
| `peer` is the link's slot, listed by `GET /api/v1/peers` | The slot is already part of every remote id |
| A video list answers one node, and its cursor carries the slot | v1 promises this node's videos in added order without `peer`; a merged list would change what existing clients read |
| A `contentKey` or `path` in a write names this node's video only | The same file can be on two nodes, and existing clients must not change the other one |
| People and organizations are translated as in [Edits of remote videos](#edits-of-remote-videos) | A client reads this node's ids |
| A write has no response timeout | Twenty thumbnail frames or 20,000 items can take longer than 10 s |
| A link's `401` or `403` becomes `503 peer_unsupported` | A release without this refuses the credential there, and a `401` would tell the client its own token failed |

| Rejected | Why |
| --- | --- |
| One screen operation per video | 20,000 requests for one batch, and a failure would leave part of it applied |
| Copies of the operations under `/api/peer/*` | Seven more operations that restate the external contract |
| Splitting a request across nodes | The databases share no transaction, and v1 promises that an error changes nothing |

## The screens

`web/src/lib/remoteId.ts` decides from the id whether an item is remote and,
with `remoteSlot(id)`, which link holds it; `PeerProvider` keeps each link's
name by slot (`usePeerName(slot)`), so cards, rows, collection pages, the
video page and the selection bar show the name of the item's own link, and no
schema gains a `remote` field. The shell shows a notice from `GET /api/peer`
and the `peer` event while a link is not connected: it names that link, or
counts the links when several are down; guests see the state without the
names. The Pairing page's sections follow the same state: "Read another
VVMDM" holds the pairing form until 8 links exist, then a line saying the
limit is reached; one section per link, in slot order and titled with its
name, shows its state as a badge, the state's detail while it is not
connected, its version, address, certificate and removal; "VVMDMs that read
this one" shows the pairing code until a grant exists, then the reader's
name, pairing time and "Remove access". The video
page and a list row offer a remote video's favorite, and the video page saves
its progress, with the same controls and failure line as a local video's,
since the peer stores both
([Progress, history and favorites](#progress-history-and-favorites)).
Playlist, open-in-app, rescan, reprobe and activity actions stay
hidden for remote items, since the server does not offer them. Group and
smart-folder rows and the selection bar offer favorites for remote items as
for local ones, and a mixed selection sends one request that the server
splits by node.
