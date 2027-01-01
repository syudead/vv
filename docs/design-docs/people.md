# People: profiles and faces

A person carries a fixed profile and at most one face next to the ordered list
of names ([credit-names.md](credit-names.md)) and the external IDs that people
and organizations share. The profile
rules live in [`person_profile.go`](../../internal/domain/person_profile.go)
and the storage in
[`person_profiles.go`](../../internal/store/person_profiles.go) and
[`person_images.go`](../../internal/store/person_images.go).

The diagram shows where a profile is checked and written on the way in.

```mermaid
flowchart LR
  screen[PATCH /api/people/id] --> http[creditPatchOf]
  external[POST /api/v1/people/update] --> http
  http --> store[CreditStore.Update]
  store --> domain[NormalizePersonProfile]
  store --> columns[(people columns + people_links)]
```

## Profile fields are columns on `people`

Each field is a nullable column on `people`, and links are rows in
`people_links` ordered by position and deleted with their person. The field
set is fixed, so typed columns keep each check in one function and a list or a
person page reads the profile without a join. Organizations keep their own,
smaller profile the same way ([Organizations](#organizations-share-the-profile-image-and-favorite-shapes));
`profile` sent for an organization, or `organizationProfile` for a person, is
`400 invalid_request`.

| Rejected                                      | Why                                                            |
| --------------------------------------------- | -------------------------------------------------------------- |
| A `person_profiles` table, one row per person | One more join on every read and a missing-row case for nothing |
| Key-value rows per field                      | Pivoting on read, and validation spread over the rows          |

## What a valid profile is

`NormalizePersonProfile` trims every text field and stores an empty value as
`null`. Errors carry a `work_info_*` reason and the field `profile.<name>`.

| Field                              | Accepted                                                                                 | Error                                                                |
| ---------------------------------- | ---------------------------------------------------------------------------------------- | -------------------------------------------------------------------- |
| `gender`                           | `female`, `male`, `other`                                                                | `work_info_out_of_range`                                             |
| `birthDate`, `deathDate`           | `YYYY`, `YYYY-MM` or `YYYY-MM-DD`, the work-date format                                  | `work_info_invalid_date`                                             |
| `birthDate`, `deathDate`           | Not after today in UTC                                                                   | `work_info_out_of_range`                                             |
| `deathDate`                        | Not before `birthDate` at the precision both share, so `1990` and `1990-05` fit together | `work_info_out_of_range`                                             |
| `birthplace`                       | 1–200 code points                                                                        | `work_info_too_long`                                                 |
| `heightCm`                         | 50–300                                                                                   | `work_info_out_of_range`                                             |
| `bustCm`, `waistCm`, `hipsCm`      | 30–300 each                                                                              | `work_info_out_of_range`                                             |
| `cup`                              | 1–3 Latin letters, stored upper case                                                     | `work_info_too_long`, `work_info_out_of_range`                       |
| `bloodType`                        | `A`, `B`, `O`, `AB`, in any case                                                         | `work_info_out_of_range`                                             |
| `careerStartYear`, `careerEndYear` | 1900–9999, the end not before the start                                                  | `work_info_out_of_range`                                             |
| `bio`                              | 1–5,000 code points; line breaks kept                                                    | `work_info_too_long`                                                 |
| `links`                            | Unique HTTP(S) URLs, as work URLs, up to `PersonLinksMaxCount`                           | `work_info_invalid_url`, `work_info_duplicate`, `work_info_too_many` |

Owners and external clients often know a date only to the year, so a date keeps its own
precision instead of being padded to a full date.

## A patch changes one field at a time

In `PATCH /api/people/{id}` and `POST /api/v1/people/update`, each `profile`
property present replaces its field, `null` clears it, and `links` replaces the
whole list. A patch that leaves the profile as it was writes nothing. Profile
writes skip the smart-folder and collection refresh that name changes trigger,
because no smart rule or collection value reads a profile.

## A merge fills the target's empty fields

The merge target keeps every field it has. Each field it lacks takes the value
of the first source, in `sourceIds` order, that has one; an empty link list
takes the first source's list.

Fields filled from different people can contradict each other, such as a
death date from one source before the target's birth date. A source value that
would make the profile invalid is skipped, and the field takes the next
source's value or stays empty, so a merge always stores a valid profile.

| Rejected                       | Why                                                                              |
| ------------------------------ | -------------------------------------------------------------------------------- |
| Keep only the target's profile | The duplicate's profile would be lost                                            |
| Reject the merge with `400`    | A merge cannot be fixed by editing its request, only by editing the people first |
| Let the owner choose per field | The merge stays one step                                                         |

## A person without names is provisional

A person whose list of names is empty is provisional; the list rule, what each
request does to such a person and the merge into one are in
[credit-names.md](credit-names.md#a-person-without-names-is-provisional).

## People sort by age, unknown birth dates last

People lists take two sorts that tags and organizations do not: `ageAsc`
puts the newest birth date first and `ageDesc` the oldest. An organization
list answers either with `400 invalid_request`.

The store keeps `birth_key` next to `birth_date` as `YYYYMMDD` with missing
parts as `00`, and writes both in the same statement, so a partial date sorts
as its first possible day. Each sort reads an unknown date as the value that
sorts last in its direction, `0` for `ageAsc` and `99999999` for `ageDesc`, so
the keyset cursor keeps an integer value and its comparison has no null
branch. Ties use natural-name order, then ID, as every other sort does.

| Rejected                                  | Why                                                                   |
| ----------------------------------------- | --------------------------------------------------------------------- |
| Add the sorts to `TagSort` for every list | Tags and organizations have no birth date                             |
| Sort the loaded rows in the browser       | The list is paged by keyset, so the browser holds only the first page |

## Favorites join the shared favorites

A favorite person is a row in `person_favorites`, set and cleared through
`personIds` on `PUT /api/favorites` together with videos, groups and smart
folders. The IDs count toward the same 1–20,000 limit, missing people are
ignored, and setting a favorite again keeps its time. `Person.favorite` is
always present, and `GET /api/people?favorite=true` keeps only favorites, with
`total` counting them. Organizations take the same shape through
`organizationIds` and `organization_favorites`. No smart rule reads a person or
organization favorite, so setting one queues no smart-folder refresh.

A merge makes the target a favorite when any source is one, so merging a
duplicate never drops the mark. Deleting a person deletes its row.

| Rejected                        | Why                                                                                                                     |
| ------------------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| A `favorite` column on `people` | Every other favorite is a table of its own with its time, and the shared endpoint already sets several kinds atomically |
| `PUT /api/people/{id}/favorite` | A second way to set favorites beside the shared endpoint                                                                |

## A face is one fitted JPEG in SQLite

A person has at most one face, a row in `person_images` deleted with its
person. `PUT /api/people/{id}/image` decodes the upload, fits it to 800 px on
its long side without enlarging it, and stores it as JPEG
([`person_images.go`](../../internal/app/person_images.go)). The upload uses the
thumbnail upload's body budget, byte and pixel limits, decode gate and
animated-WebP refusal, described in
[thumbnails.md](thumbnails.md#uploaded-images); the two kinds of
upload share one gate, so they never decode at the same time.

| Problem                                                        | Response                                  |
| -------------------------------------------------------------- | ----------------------------------------- |
| Body over 64 MiB                                               | `413 person_image_too_large` with `limit` |
| Not a readable PNG, JPEG or still WebP, or over 120 megapixels | `400 person_image_invalid`                |
| No face on `GET`                                               | `404 person_image_not_found`              |

A face is user data, so it is not a file under the rebuildable thumbnails
directory, and an 800 px JPEG of about 200 KiB costs little as a blob.

| Rejected                               | Why                                                                                                |
| -------------------------------------- | -------------------------------------------------------------------------------------------------- |
| A file managed by `internal/artifacts` | The thumbnails directory is rebuildable, and artifacts are removed by video content, not by person |
| Fitting through ffmpeg                 | Needs the media adapter for a still image, while `x/image/draw` scales without cgo                 |
| Keeping the original upload            | An upload may be 64 MiB, and the screens show at most a portrait card                              |

## A face is framed before it is saved

The camera menu on the person's face offers `Upload an image…`, with or
without a face; the placeholder's `Add a face` does the same. It opens
`Upload a face`, an `ImageUploadDialog`, and the image dropped, chosen or
pasted there opens `Frame the face`, an `EditorDialog`
([`FaceCropDialog.tsx`](../../web/src/credits/person/FaceCropDialog.tsx)). With
a face, the menu also offers `Reframe the face…`, which opens `Frame the face`
on the stored face, so a whole photo an external client sent can be cut down
to the portrait.

| Part    | Shows                                                                                                                            |
| ------- | -------------------------------------------------------------------------------------------------------------------------------- |
| Stage   | The image, with a 2:3 portrait outline that drags and takes arrow keys, starting as the widest centred portrait                  |
| Size    | A slider for the outline's width, from 5% of the image's long side to the widest that fits                                       |
| Preview | The portrait as the profile shows it and the round crop the cards take from it                                                   |

`Set as face` cuts the outline out of the image, resamples it to 800 px on its
long side with high-quality smoothing, and sends it to
`PUT /api/people/{id}/image` as a JPEG, so the face goes through the same
fitting as an upload and the dialog shows its refusals
([`faceFrameImage.ts`](../../web/src/credits/person/faceFrameImage.ts),
[`faceFraming.ts`](../../web/src/credits/person/faceFraming.ts)). A Retina
profile shows the face at about 480 × 720 device pixels; a small cut kept at
its own pixels would be enlarged on screen together with its JPEG blocks.

| Rejected                           | Why                                                                                                  |
| ---------------------------------- | ---------------------------------------------------------------------------------------------------- |
| Cutting the dialog's face on the server | The page already holds the image it shows, and the upload path fits and checks any image        |
| A free-form crop shape             | Every screen shows the face as a portrait or a circle inside it, so another shape is cut again       |

### External tools reframe the stored face on the server

An external tool holds no canvas, so `POST /api/v1/people/image/reframe` and
the MCP tool `reframe_person_image` cut the stored face on the server
([`PersonImages.ReframePersonImage`](../../internal/app/person_images.go)). The
portrait has the dialog's shape, limits and 800 px result, and its rule is
[`PortraitFrame`](../../internal/domain/person_image.go). Its centre and width
are fractions of the image's own width and height, the form face detectors
answer in, so a tool needs no pixel size of the stored face. A tool reads the
face to frame with `GET /api/v1/people/image`, or as image content with the MCP
tool `get_person_image`.

| Rejected                                | Why                                                                          |
| --------------------------------------- | ---------------------------------------------------------------------------- |
| Pixel coordinates                       | The stored face is scaled down, so the pixels of the sent image do not match |
| `400` for a portrait that crosses an edge | A tool that does not know the aspect ratio cannot compute one that fits    |

## The image revision never repeats

`people.image_revision` increases on every change of the face: an upload, a
removal and a merge that brings a face. `Person` and the video page's
`WorkPerson` carry it as `imageRevision` only while the person has a face, a
client loads the face from `/api/people/{id}/image?v={imageRevision}`, and
`GET` answers `private, no-cache` with the revision as `ETag`. The counter lives on `people`,
not on the image row, so removing a face does not reset it and a later face
never answers `304` to the removed face's `ETag`.

| Rejected                              | Why                                                  |
| ------------------------------------- | ---------------------------------------------------- |
| A revision on the `person_images` row | Removing the row resets it                           |
| A boolean `hasImage`                  | A replaced face would stay cached under the same URL |
| Data URLs in list responses           | A page of 100 people would carry 100 faces           |

A merge keeps the target's face; a target without one takes the face of the
first source in `sourceIds` order that has one.

## The people grid

`/people` is a `ListPage` of round face cards
([patterns.md, Face grid](../../web/registry/rules/patterns.md#face-grid)),
because people are found by face. A card is one link to the person page with
the face, the name and `34 · 12 videos`, the age computed as on the person
page ([Ages are computed in the browser](#ages-are-computed-in-the-browser)),
and the favorite heart outside the link. Renaming, merging and deleting moved
to the person page, so a card has no other control.

The grid reads `GET /api/people` 100 at a time with the shared paging of the
admin lists ([library-ui.md](library-ui.md)), and asks for the next page when
the end of the grid comes into view. The search, `favorite=true` and the sort,
including `ageAsc` and `ageDesc`, are sent to the server and kept in the URL;
the sort is also remembered per browser. `New person` asks for the name in a
dialog and opens the new person's page. Organizations have the same grid with
logo cards
([organizations.md](organizations.md#the-list-is-the-people-grid-with-logo-cards)).

| Rejected                             | Why                                                                        |
| ------------------------------------ | -------------------------------------------------------------------------- |
| Cards inside `AdminTablePage`        | The design system keeps cards out of that skeleton                         |
| A virtualized grid                   | Library card grids are not virtualized, and the list pages 100 at a time   |
| Row actions on a card                | A card is one link; the person page holds the actions with room to confirm |
| Portrait, square or horizontal cards | A round face shows more people per row and reads as a person, not a video  |

## The person page

`/people/:id` shows one person in a `ProfilePage`
([design-system.md](design-system.md#page-patterns)): a profile spread across
the page, then the person's videos. The spread holds the face; the display
name and the other names; the key figures (age, height, measurements with the cup, career) as
large numbers; the bio; the actions; and a card at the end with the remaining
facts (dates, gender, birthplace, blood type), links and external IDs. From
`lg` that card stops at the face's height and scrolls inside, so a person with
many links does not push the videos down. The actions are `secondary` buttons
with icons (`Edit`, `Show in library`), with merging
and deleting in the `More` menu. The person is seen before their videos, as in
other media libraries' person pages.

The videos follow as one `Shelf` per role the person has videos in, in the
roles' order: the role and its count over a grid of every video in that role,
which wraps like the library and reads the next page as its end comes into
view. The page reads the person with `GET /api/people/{id}` and the videos with
`GET /api/videos?person={id}`, in the library's default order; each shelf adds
`personRole`, so totals and paging stay the server's
([library-ui.md](library-ui.md)). The top bar's search, filter and sort apply
to every shelf
([library-ui.md](library-ui.md#video-shelves-on-tag-person-and-organization-pages)).
A role without matching videos draws no shelf, and a person without videos
shows one empty state. The page is owner-only, as the rest of `/people`.

| Rejected                                   | Why                                                                                     |
| ------------------------------------------ | --------------------------------------------------------------------------------------- |
| A sticky profile column beside the videos  | The facts were squeezed under a large face and scrolled out of view inside their column |
| One grid with a role filter as the default | It hides that a person both performs and directs until each role is pressed             |
| A sideways row per role with `See all`     | Most of a row was off the screen, and reaching the rest took another press              |

The face, its upload and removal, the favorite heart, merging and deleting
happen on the page. Each request that answers `404 person_not_found` turns the
page into its gone state; a merge opens the target's page and a delete the
people list, each with a toast. The person's own fields are edited on
`/people/:id/edit`.

### The edit page

`/people/:id/edit` is a `FormPage` outside the shell that edits the names,
external IDs, links and every profile field together, built and left
as the video details editor is
([library-ui.md](library-ui.md#details-editor)): the same band, the same
`Discard changes?` on `Cancel`, the aside's link and the browser's Back, and
the same return along the history when the person page opened it.
Organizations have the same edit page with their own fields
([organizations.md](organizations.md#the-edit-page-is-the-person-edit-page-with-an-organizations-fields)).

`Save` sends one `PATCH /api/people/{id}` with only the properties that differ
from the person as loaded, so a change made elsewhere to another property
survives; an edited list replaces the whole list, and an emptied field is sent
as `null`. With nothing changed, `Save` returns without a request. The
response goes back to the person page in memory, so it shows the saved person
without reading it again; opened by its URL, the page reads the person first.
A reason with a `field` stays under that input with every other input kept.
Number inputs keep only digits, so a value the server reads is always a whole
number or empty.

The names are one sortable list,
[`NameRows`](../../web/src/credits/NameRows.tsx), with a name and an optional
language per row. Two fixed labels split it: `Display name` over the first
slot and `Other names` over the rest, so the display name is read from its
place, also while a row is dragged past the labels. Rows reorder by the drag
handle, with pointer, touch and keyboard sorting as on the playlist page, and
`Make display name` moves its row to the first slot in the draft; `Save` sends
the whole list as `names`, so a promotion is a reorder and needs no request of
its own. An empty list shows one blank row, which alone is sent as
`names: []`; in a list of two or more every row is sent, so a blank row gets
the server's reason at its own index. A reason at `names[i].name` or
`names[i].language` stays under that row, and one at `names` under `Add name`.

| Rejected                      | Why                                                                          |
| ----------------------------- | ---------------------------------------------------------------------------- |
| A mark drawn on the first row | During a drag the marked row slides out of the first slot before the drop    |
| Up and down buttons per row   | The drag handle's keyboard sorting already reorders, as on the playlist page |

| Rejected                         | Why                                                                                |
| -------------------------------- | ---------------------------------------------------------------------------------- |
| A dialog per group of fields     | The owner had to reopen the editor for each change                                 |
| One `FormDialog` for every field | More than a dozen fields break that skeleton's rule of a few fields for one action |

### Ages are computed in the browser

The API returns dates, not ages, because an age changes at midnight in the
viewer's time zone and a cached response would show yesterday's age. The page
computes the age on the viewer's local date, or on the death date when there
is one ([`personFacts.ts`](../../web/src/credits/person/personFacts.ts)). A
partial date stands for every day it allows, so the page shows the youngest
and oldest ages the two dates allow, such as `1990 (age 34–35)`, and one age
when both are equal.

| Rejected                    | Why                                              |
| --------------------------- | ------------------------------------------------ |
| `age` in the response       | Stale after midnight in a cached response        |
| No age at partial precision | A year alone still narrows the age to two values |

## Faces elsewhere on the screens

On the video page, each person in the work details row is a `PersonFace chip`
and the name inside one link to `/people/:id`, named `Open {name}`, so the
cast opens the person page instead of the filtered library; the chip sits on
the name's line and keeps the row's height. Organizations keep text links,
which open the organization page
([organizations.md](organizations.md#the-video-page-opens-the-organization-page)),
and the fold after three names is unchanged.

Wherever a person is chosen, the face comes with the name: a picker's
candidate rows lead with `PersonFace option` (the video details editor, the
merge dialog and a smart folder's `Person` condition), and a chosen person's
chip or filter leads with `PersonFace token` (the details editor's credit chips,
the smart folder condition and the library's active person filter). A person
without a face shows the placeholder in the same frame, so the rows keep one
height. The chip carries the person's `imageRevision` from the candidate or the
video's `WorkPerson`, so a face picked in the editor shows before the save.

## Provisional people on the screens

A provisional person
([A person without names is provisional](#a-person-without-names-is-provisional))
is drawn as any person, with their id as `#1042` in `muted-foreground` where
the name goes: the grid card, the person page's `h1` and document title, the
video page's cast chip, the details editor's chips and the library's person
filter chip. Every unnamed person read `Unnamed person` before, which a card
truncated and which told no two of them apart; the id is short, unique and
does not change when other people are merged or deleted. The quieter name line alone separates an unnamed card from a named one,
so the faces stay what the eye scans; a badge on every unnamed card was
rejected for competing with them. The screens map the flag to the words in one
place, [`displayName.ts`](../../web/src/credits/displayName.ts), so the empty
`name` never reaches a screen.

A provisional person's page offers `Name…` in place of `Edit`; the edit page
shows one blank name row with the person's number as its placeholder, and
`Save` with that row still blank changes nothing, so the person stays
provisional.

## Organizations share the profile, image and favorite shapes

An organization keeps a profile, one image (its logo) and an owner favorite,
stored and merged as a person's are; its page is described in
[organizations.md](organizations.md). `CreditStore` reaches both kinds through
the table names in `creditTables` and a profile codec per kind
([`credit_profiles.go`](../../internal/store/credit_profiles.go)), and the
field-wise patch and merge fill run through one `profileSchema`
([`profile_schema.go`](../../internal/domain/profile_schema.go)).

| Property        | Storage                                   | Rule                                                              |
| --------------- | ----------------------------------------- | ----------------------------------------------------------------- |
| `foundedDate`   | `organizations.founded_date`              | Work-date format, not after today                                 |
| `dissolvedDate` | `organizations.dissolved_date`            | As `foundedDate`, not before it at the precision both have        |
| `location`      | `organizations.location`                  | 1-200 code points                                                 |
| `bio`           | `organizations.bio`                       | 1-5,000 code points, line breaks kept                             |
| `links`         | `organization_links` rows, by position    | The person's link rules                                           |
| Logo            | `organization_images`, `image_revision`   | The face's upload, fitting and revision rules |
| Favorite        | `organization_favorites`                  | The person's favorite rules                                       |

The API sends the profile as `Organization.profile` and takes it as
`organizationProfile` on `CreditInput` and `CreditPatch`, with errors under
`organizationProfile.<name>`. The logo is served, uploaded and removed at
`/api/organizations/{id}/image` with the face's reasons, so the screens reuse
one error mapping.

`GET /api/organizations/{id}/children` lists the organizations whose parent is
`{id}`, one level down, in name order and unpaged. A parent is a link one node
records, so a remote id's children are read from its own node and each takes
the same-named local id, else the offset form, as a forwarded organization
does ([peer-library.md](peer-library.md)); children are not merged across
nodes by name. `GET /api/videos` narrows `organization` to one role with
`organizationRole`, as `personRole` narrows `person`
([library-ui.md](library-ui.md#list-conditions-applied-by-the-server)).

The organization screens show the favorite on each logo card and on the
organization page, change the logo on the page, where it saves at once, and
edit the names and profile on the organization edit page
([organizations.md](organizations.md)).

| Rejected                                         | Why                                                                     |
| ------------------------------------------------ | ----------------------------------------------------------------------- |
| One profile type with person and organization fields | Every person rule would have to skip the organization fields and back |
| Copy the person profile, image and favorite code | Two copies of the same SQL and patch rules drift                        |
| `profile` in requests for both kinds             | One request schema cannot hold both profiles without a union per kind   |
