# Replaced thumbnails

The owner replaces a video's automatic thumbnail with a frame of the video or
an uploaded image. Both go through [`app.Ingest`](../../internal/app/ingest.go),
which publishes the files and records the choice.

## Applying goes through the generation lock

An uploaded image reaches `Ingest.ApplyThumbnailImage`, which fits it and
publishes it inside the content's thumbnail generation lock, so the apply,
revert and position override confirmed last wins.

An apply writes one `thumbnail_images` row in the transaction that sets
`thumbnail_state` to `done`:

| Column   | Content                                                                                                                                                        |
| -------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `image`  | The 640 px JPEG fitted to the video's aspect; the thumbnail file is published from it                                                                          |
| `source` | The same crop with its long side at most 2048 px, as a JPEG, which the poster is published from; null in rows written before migration `00041` |
| `origin` | `uploaded` for an uploaded image; `generated` in rows an earlier version wrote for an edit result, which stay applied; the owner's `Video` answers it as `thumbnailImage`                                         |

A position change and a revert delete the whole row. The thumbnail job
republishes `image` and never reads `source`.

Every video listing, and the folder previews, look up `revision` and
`origin` once per candidate video, so the table is a rowid table whose blob
columns come last. A `WITHOUT ROWID` table keeps each row inside its key
B-tree. Each key comparison then reads the whole overflowing row, and a lookup
that matched nothing cost about a millisecond. Before migration `00099`, the
root folder list of a library with about 2,800 videos took over two seconds.

## The player's poster is larger than the card

Cards show the 640 px thumbnail, but the player's poster fills a much wider
frame, so the page asks for it with `size=large`.
`GET /api/videos/{id}/thumbnail?size=large` answers the poster file, or the
640 px thumbnail when there is none. Every publication of the thumbnail
writes the poster with it, in the same generation lock and stash:

| Thumbnail                                                               | Poster                                                                                       |
| ----------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| A frame (automatic or chosen), at import, a position change or a revert | The same frame from the same ffmpeg decode, its long side at most 2048 px and never enlarged |
| An applied image, when applied or republished by the thumbnail job      | The stored `source`                                                                          |
| An applied image whose row predates migration `00041`                   | None                                                                                         |

A publication without a poster removes the previous one, and a restore after a
failed recording puts the previous poster back, so a poster never outlives the
thumbnail it showed. Thumbnails generated before posters existed have none
until they are generated again. The poster is served from its file, so a
request never holds an image in memory.

## Uploaded images

`POST /api/videos/{id}/thumbnail-image` makes an image from the owner's device
the thumbnail through the same `Ingest.ApplyThumbnailImage`, with origin
`uploaded`.
The route reads the
video's content key before the body, and answers `409 content_changed` without
applying when the body's `contentVersion` (the owner-only `Video` field the page
held when the preview opened) is not that content's. It holds the `image` part in memory and
writes nothing to disk before the fitted image is published, so a request cut
off before its body arrives leaves nothing behind. Once the body has arrived,
the check and the apply run under a context detached from the client and
bounded at five minutes, so a page that goes away does not abort an upload it
finished sending. The five minutes also bound the wait for the generation
lock: an apply whose context ends while it waits gives up its place and writes
nothing, and the lock keeps its order for the others.

The gate below bounds the decodes, not the bodies held in memory. Before it
reads a body, the route takes the body's size from a process-wide budget of
four bodies at the 65 MiB limit, and keeps it until it has answered. The size
is the `Content-Length` when that is within the limit, and the limit
otherwise. A request that finds the budget used up waits there, under the
client's context, before reading its body.

The check bounds what is decoded:

| Limit                | Upload                                                                                     |
| -------------------- | ------------------------------------------------------------------------------------------ |
| Bytes                | 64 MiB for the part; the body may be 1 MiB larger for the multipart framing                |
| Pixels in the header | 120 million, refused as `thumbnail_upload_too_large` with `limit`                          |
| Formats              | PNG, JPEG, still WebP decoded to the end; an animated WebP is refused by its `VP8X` header |

A 120-megapixel PNG decodes to 480 MB, so one process-wide upload gate admits
one upload at a time to each step that decodes the original. The diagram shows
when an upload holds the gate.

```mermaid
sequenceDiagram
  participant U as Upload
  participant G as Upload gate
  participant L as Generation lock
  U->>G: acquire
  U->>U: check
  U->>G: release
  U->>L: lock the video's content
  U->>G: acquire
  U->>U: compose for fit=whole, then fit 640 px and 2048 px
  U->>G: release
  U->>L: publish, record, unlock
```

An upload waiting on its own video's lock does not hold the gate, so it does
not stop uploads to other videos. The lock orders an upload with a position
change, and the one confirmed last stays.

A person's face upload uses the same body budget, limits and check, and holds
the same gate while it decodes and fits
([people.md](people.md#a-face-is-one-fitted-jpeg-in-sqlite)).

### A virtual video's thumbnail is only an uploaded image

A virtual video
([catalog-organization.md](catalog-organization.md#identity-and-recovery)) has no
frames, so an uploaded image is its only thumbnail. The upload takes the same
route and `Ingest.ApplyThumbnailImage`, fits the image to 16:9, the card's
frame, and stores it in `thumbnail_images` under the user key. The thumbnail
is `done` while that row exists; without it the card shows the placeholder.

| Operation | Virtual video |
| --- | --- |
| `DELETE /api/videos/{id}/thumbnail-image` | Removes the row and the files under the generation lock, opening no media file, and returns the thumbnail to `pending` |
| Frame position | `409 virtual_video` |
| A missing file | Startup republishes it from the row, because no thumbnail job exists for a virtual video |
| Deleting the video | The deletion event releases its files, as for removed content |

Serving the stored image from the database was rejected: thumbnail files and
their poster have one owner, `internal/artifacts`, and a list would send the
full upload for each card.

### The external API picks one of two fits

`POST /api/v1/video-images` and the MCP tool `set_video_image` send the
original file, so the server places it:

| `fit` | Placement |
| --- | --- |
| `fill` (default) | The centre crop every upload goes through |
| `whole` | [`media.ComposeWholeImage`](../../internal/media/thumbnail_image.go) first draws the image as the page's `Whole image` over `Blurred image` does, on a 2048 px frame; the crop then removes nothing |

The default differs from the page's so that callers written before `fit`
existed keep their result. A video whose aspect is unknown has no frame to
fill, so both values keep the image's own shape.

### The page frames the image before it is sent

Picking a file does not upload it. The page decodes the file and draws it on a
canvas at the video's display aspect, 2048 px on the long side (the turned
image's own aspect when the video's is unknown), and the preview shows that
canvas in the card's thumbnail frame. `Use as thumbnail` uploads the same
drawing as a PNG, so the thumbnail is what the preview showed
([web/src/player/thumbnailUpload/](../../web/src/player/thumbnailUpload/)).

The owner places the image freely: one fit holds its centre's offset from the
frame's centre, its zoom and a quarter turn, and what fills the frame where the
image does not.

| Control                    | Effect                                                                                                                                                                                                                                     |
| -------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Drag, arrow keys           | Move the image anywhere, until 10% of the frame's side (or the whole image, when smaller) still overlaps the frame. While dragging, an axis within 1.5% of the long side of the frame's centre or of an edge-to-edge alignment snaps to it |
| `Zoom`, wheel, `+` and `-` | 0.25× to 16× of the size that shows the whole image, about the frame's centre; up to four times the fill zoom for an image too narrow to fill the frame at 16×                                                                             |
| `Whole image` (default)    | Centred at 1×. An image within 1 px of the frame's aspect fills it                                                                                                                                                                         |
| `Fill frame`               | Centred at the zoom that just covers the frame                                                                                                                                                                                             |
| `Turn left`, `Turn right`  | A quarter turn; free angles are not offered, as covers and photos rarely need them                                                                                                                                                         |
| `Empty space`              | `Blurred image` (default): black under a blurred copy of the image at half opacity; `Black`                                                                                                                                                |

The preview draws the image a second time at a quarter of the resolution on a
canvas three frames wide and high, faint behind the frame, so the owner sees
what falls outside it.

Every drawing starts from a black canvas, so the transparent parts of an image
show black in the preview, as they do in the stored JPEG.

The server's fit then finds an image already at the video's aspect, so the
centre crop of the fit removes nothing.

| Rejected                                                          | Why                                                                                                                                     |
| ----------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| Send the original with a crop rectangle and let ffmpeg compose    | The preview and the result would come from two drawings; Go and ffmpeg also ignore a JPEG's EXIF orientation, which the browser applies |
| Keep the image covering the frame whenever it is zoomed in        | A jacket scan's front or a small logo could not be placed where the owner wants                                                         |
| Free rotation angles                                              | Covers and photos rarely need them, and a turned rectangle would need its own cover maths                                               |
| Store the image at its own aspect and let each frame letterbox it | Cards place the scrub frames and the narrow-video backdrop on the video's aspect                                                        |
| A margin in the theme's colour                                    | The JPEG has no transparency and the same file serves both themes                                                                       |
| The original's resolution on the canvas                           | Some browsers cap a canvas far below 120 megapixels, and the stored source keeps at most 2048 px anyway                                 |

The server never sees the original, so the page refuses it before the preview
for the server's reasons: a file whose header is not a PNG, JPEG or WebP one,
a file it cannot decode, or a WebP whose `VP8X` header sets the animation flag
(`thumbnail_upload_invalid`), and an image over 120
megapixels by its header or its decoded size (`thumbnail_upload_too_large`).
The server still checks the PNG it receives.

### The Thumbnail tab offers two ways to replace the thumbnail

The video page's Thumbnail tab
([library-ui.md](library-ui.md#tabs)) shows the current thumbnail with its
origin and offers two ways to replace it. `Use this frame`, present only
while the player shows a frame, sends the player's position as
`PUT /api/videos/{id}/thumbnail-position`, with no preview. `Upload…` opens
`Upload a thumbnail`, an
[ImageUploadDialog](../../web/registry/rules/components.md#imageuploaddialog)
where a PNG, JPEG or WebP is dropped, chosen or pasted; another type or a file
over 64 MB is refused in the dialog before anything is read. The preview then
opens, where the owner frames the image.

`Back to automatic`, shown while an image is applied or a position is
recorded, sends the position `null`, which removes both in one request. The
page has no entry for `DELETE /api/videos/{id}/thumbnail-image`, which keeps a
recorded position. One send runs at a time: while one way sends, the other is
`aria-disabled`.

| Rejected | Why |
| --- | --- |
| Draw the frame from the player's `<video>` element | A transcoded or HLS stream is not the original's resolution, and a player-less video has no element |
| Every way opens the preview first | A frame would need a confirmation it does not need |
