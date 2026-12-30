# Webhooks: telling external tools about changed videos

An external tool registers a video's data through `/api/v1` or `/mcp`; a
webhook tells it which video to look at. A notice carries the event, the time,
and the video's id and content key, and the tool reads the rest through the
API. The receiver's side is in
[the how-to](../how-to/external-api.md#webhooks).

The diagram shows how a change becomes a request.

```mermaid
flowchart LR
  bus[Event bus] -->|any library change| wake[Wait 2 s]
  wake --> pass[Compare the video list with the last snapshot]
  store[(SQLite)] --> pass
  pass --> queue[One queue per receiver]
  queue --> send[internal/webhook: sign and POST]
  send --> receiver[Receiver]
```

## What counts as a change

[`app.Webhooks`](../../internal/app/webhooks.go) compares the videos
`GET /api/v1/videos` lists with the list of the pass before.

| Event           | The video                                                                 |
| --------------- | ------------------------------------------------------------------------- |
| `video.added`   | Is in the list now and was not                                            |
| `video.updated` | Has a new content key or a new edit time (`updatedAt` of the API)         |
| `video.removed` | Was in the list and is not, including through a switched-off media folder |

| Decision                                              | Rejected                             | Why                                                                                                |
| ----------------------------------------------------- | ------------------------------------ | -------------------------------------------------------------------------------------------------- |
| Compare lists after a wakeup                          | Turn each domain event into a notice | Several events name no video, and one import publishes many for the same video                     |
| Keep the snapshot in memory                           | A table of sent states               | Videos change only while VVMDM runs, and the start takes a new snapshot before the first scan ends |
| Wait for an edit's second to pass before reporting it | Report at once                       | Edit times count seconds, so a second edit within the reported second would go unnoticed           |
| Take the snapshot when the first receiver is enabled  | Report the whole library             | A new receiver reads the list once through the API                                                 |

## Delivery

Requests follow [Standard Webhooks](https://www.standardwebhooks.com/): the
headers `webhook-id`, `webhook-timestamp` and `webhook-signature`, an
HMAC-SHA256 over id, timestamp and body, and `whsec_` keys. Libraries for that
format check the signature without code for VVMDM.

| Answer                                         | VVMDM                                                    |
| ---------------------------------------------- | -------------------------------------------------------- |
| `2xx`                                          | Sends the next notice                                    |
| `410`                                          | Switches the receiver off and drops its queue            |
| Anything else, a redirect, or none within 10 s | Retries after 5 s, 30 s and 2 min, then drops the notice |

- An edit that unsubscribes an event drops its notices, also one waiting for a
  retry.
- After a dropped notice, each following one gets one attempt until one
  arrives, so a stopped receiver's queue drains.
- Notices waiting for the same video merge into one, so a queue never holds
  more entries than the library has videos.
- Each receiver has its own queue and sender. Passes and requests run beside
  the workers, so a stopped receiver delays no import, screen or other
  receiver.
- Queues are not stored. A receiver that missed notices, through a restart or
  dropped ones, reads the video list again.

## Receivers and keys

`webhooks` holds each receiver's URL, events, switch and signing key. The key
is stored in plaintext, because signing needs it, and leaves the server only in
the response that registers the receiver. The URL is the owner's choice and may
be a LAN address or `localhost`; only the owner registers receivers. Redirects
are not followed, and logged errors leave out the URL, whose query may hold a
credential.
