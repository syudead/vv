# Authentication and visibility

VVMDM has one owner account and a guest audience. Authentication selects an
audience at the HTTP boundary; storage filters every read before returning
videos, locations or folders.

The diagram shows the three authentication mechanisms and the shared
visibility boundary.

```mermaid
flowchart LR
  password[Password] --> browser
  passkey[Passkey] --> browser
  browser[Browser session] --> http[HTTP boundary]
  external[Bearer token] --> http
  peer[Peer credential] --> http
  http --> audience[Owner or guest]
  audience --> store[Audience-aware reads]
  store --> visible[Visible results]
```

## Account and credentials

Initial setup creates the account and its first session in one transaction,
so concurrent setup requests cannot create two owners. Passwords use Argon2id
with PHC encoding. Credential changes sign out every existing session,
preventing an old password from retaining access. API tokens survive the
change: each is an independent secret that does not derive from the password,
so the owner revokes a leaked token on its own instead of losing every
integration with each password change.

The owner changes the username or password in Settings after re-entering the
current password, which shares the sign-in throttle. One transaction applies
the change only while the requesting session is still current, then replaces
it with a new session, so a concurrent host-side reset wins and the browser
that made the change stays signed in. The host-side `mdm account` commands
remain for a lost password.

The application owns setup and login throttling; `internal/password` owns
hashing, `internal/passkey` owns WebAuthn verification, and `internal/store`
owns the account, sessions, passkeys and tokens.

## Passkeys

A passkey signs the owner in beside the password, never instead of it: the
password is the way back in when a passkey is lost and the only way in at an
address where browsers refuse passkeys. Registering and signing in are each a
ceremony of two requests around the browser's own dialog.

```mermaid
sequenceDiagram
  participant B as Browser
  participant V as VVMDM
  participant A as Authenticator
  B->>V: Ask for options
  V-->>B: Ceremony id and challenge
  B->>A: Create or sign
  A-->>B: Response
  B->>V: Ceremony id and response
  V-->>B: Passkey or session
```

| Decision | Reason |
| --- | --- |
| The domain and origin come from the request's `Host` and scheme, with no setting | The browser signs the real origin into the response, and each passkey is stored with its domain, so a forged `Host` names a domain with no passkey |
| Registering asks for the current password under the sign-in throttle | A passkey outlives the session that adds it, so a borrowed session must not be enough |
| Signing in with a passkey skips the throttle | A signature cannot be guessed, and a passkey deleted here but kept on a device must not lock out the password |
| User verification (fingerprint, face or PIN) is required | The passkey replaces the password rather than adding to it |
| Passkeys survive a password or username change | Each is an independent secret, as an API token is |
| The user handle is random | Authenticators replace a passkey with the same domain and handle, so two VVMDMs on `localhost` would overwrite each other's |
| A signature count that does not advance is refused | It shows a copied key; synced passkeys report no count and pass |

A ceremony is held in memory, is used once, and expires after 5 minutes; a
restart in between makes the browser start again. Deleting a passkey keeps the
sessions it started, which a password change ends.

## Visibility at the data boundary

`domain.Audience` defaults to guest. Each read receives the audience, and
hidden videos return the same `404` as missing videos. Filtering before
pagination and aggregation keeps hidden entries out of counts, groups,
related results and subsequent pages, as well as individual video reads.

Public flags belong to persistent content identities rather than rebuildable
video rows. A rescan does not change the owner's publication choices.

## Browser and external API

The screen API uses session cookies. The external API and MCP use bearer
tokens and the same application and storage operations. The operation-level
security declarations in [the screen API schema](../../api/openapi.yaml) are
checked against the HTTP route classification. External operations are
defined in [the external schema](../../api/external-v1.yaml); token setup and
examples are in [the external API guide](../how-to/external-api.md).

## Paired VVMDM

The VVMDM that reads this one authenticates with
`Authorization: VV-Peer <secret>`, a third credential beside the session and
the bearer token
([peer-library.md](peer-library.md#pairing-and-the-peer-credential)). The
boundary hashes the secret and compares it with the stored hash of the peer
grant, and classifies the request as the owner, or as a guest when
`X-VV-Peer-Audience: guest` is present, so the read node applies the
viewer's audience to its own reads. `X-VV-Peer-Excluded-Folders` carries the
reader's switched-off folders as the request's folder scope; the read node's
own switches never apply to a peer request
([media-folder-switches.md](media-folder-switches.md#a-links-folders-keep-their-switches-on-the-reading-node)).

| Case | Response |
| --- | --- |
| Unknown secret, or no grant: the reading VVMDM was never granted access, or its access was withdrawn | `401` with reason `peer_unknown` |
| Valid secret on an operation the peer table does not allow | `403` with reason `peer_not_allowed` |
| `X-VV-Peer-Audience` other than `guest`, or `X-VV-Peer-Excluded-Folders` that is not one comma-separated list of positive ids | `400 invalid_request` |
| Peer credential on the external video operations | Accepted as the owner; `401` with `X-VV-Peer-Audience: guest` ([peer-library.md](peer-library.md#the-external-api-reaches-a-links-videos)) |
| Peer credential on any other `/api/v1` operation, or `/mcp` | `401`; it is not a bearer token |

A peer request sets no cookie and skips the same-origin check. The secret is
not bound to the account's credentials, so a password or username change
keeps the pairing while it signs out every session.
