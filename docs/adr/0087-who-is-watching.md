# ADR-0087: Who's watching — several people signed in on one device

**Status:** accepted
**Date:** 2026-12-09
**Related:** [ADR-0079](0079-a-samsung-television-app.md), [ADR-0080](0080-staying-signed-in.md),
[ADR-0037](0037-libraries-and-rating-ceilings.md); sessions in `internal/identity/session.go` and SECURITY.md §Sessions

## The problem

A television is shared. Each person has their own account — their own place in
a film, Continue Watching, requests, and for a child a rating ceiling — but a
device holds one sign-in, and signing in takes a password and an
authenticator code typed with a remote. The operator asked (2026-12-09) for an
account selector aimed at the television that works in a browser too.

What has to stay true: nobody reaches an account that was not signed in on
that device with its password and second factor; a child at the television
cannot become an adult or an administrator by choosing them; and every
session stays one the server can list, expire and revoke.

## Decisions

### 1. A device holds the sessions of the people signed in on it

Each person keeps a full session of their own, created by the ordinary sign-in.
The one in use is `cms_session`, as before. The others are **held** in one
more cookie, `cms_held`: the held sessions' cookie values (`<id>.<secret>`)
joined by `~`, at most **8**, HttpOnly, Secure as the session cookie is,
`SameSite=Strict`, `Path=/api/v1/auth` (sent to nothing else), and kept as
long as the longest of them has left (ADR-0080).

A held session is still a session: it expires after 90 days unused, is listed
on its owner's Sessions screen and can be ended there, and dies when its
account is suspended. Its secret does not rotate while it is held, because it
is not presented; it rotates again once it is in use. A held value that no
longer resolves to a live session with its second factor satisfied is dropped
from `cms_held` whenever the cookie is read.

No table of devices is kept. Rejected: a server-side device record owning a
set of sessions would give an administrator a screen of televisions, at the
cost of a table, a migration and that screen, for the same guarantees.
Rejected: tokens in the page's storage, readable by script.

### 2. The routes

| Route | Kind | Does |
|---|---|---|
| `GET /people` | anonymous page | The *Who's watching?* screen. Rendered whether or not someone is signed in |
| `GET /api/v1/auth/people` | anonymous | `{"people": [{"user_id", "username", "pin", "current"}]}`: the person in `cms_session` (`current: true`, when it is a full session) then every held one, in the order held. `pin` is whether choosing them asks for one. An empty list when nobody is signed in on the device |
| `POST /api/v1/auth/switch` | anonymous, CSRF | `{"user_id", "pin"}`. Only a user held in `cms_held` can be chosen: anyone else is 404 *not signed in on this device*. A wrong PIN is 403 with the tries left. Right: the held session becomes `cms_session` and the one that was in use is held (rule 4), and `{"next": "app"}` |
| `POST /api/v1/auth/hold` | session (enrollment kind, as logout), CSRF | *Add person*: the session in use is held (rule 4) and `cms_session` cleared, so the sign-in page starts fresh. `{"held": true}` or `false` when rule 4 ended it instead |
| `POST /api/v1/auth/forget` | anonymous, CSRF | `{"user_id"}`: *Remove from this device* — that held session is revoked and dropped |
| `PUT /api/v1/me/pin` | session-only, CSRF | `{"password", "pin"}`: sets a PIN of 4 to 8 digits, or clears it with `""`. The account's password is required; wrong is 403. Audited |

`GET /api/v1/me` gains `"pin": true|false`.

Signing out (`POST /api/v1/auth/logout`) still ends only the session in use;
the people held stay.

### 3. A PIN, chosen by each person

A person may set a PIN in their Security screen. It is stored as a password is
(argon2id, `app_user.pin_hash`, migration 0042). Choosing a person who has one
asks for it; choosing one who has none is immediate.

**Five wrong PINs in a row** for one account revoke the held session the
guesses were made against and drop it from the device: that person must sign
in again with password and second factor. A right PIN resets the count
(`app_user.pin_failures`). A 4-digit PIN is one of 10,000; five tries is a
chance in 2,000 of guessing it before the device loses the account.

### 4. An administrator without a PIN is never held

When the session in use is about to be held (a switch away, or *Add person*)
and its account is an administrator (`authz.Principal.IsAdmin`, the
`admin.system` permission) with no PIN, it is **revoked** instead. A held
administrator whose PIN was cleared since is refused at a switch (403) and
dropped. A television left on an administrator's account is the
administrator's own choice; one that remembers an administrator for anybody to
choose is not.

### 5. The screens

- **Who's watching?** (`/people`): a card for each person, the one in use
  marked, then *Add person*; the remote's arrows move between them (ADR-0079).
  Choosing a person with a PIN asks for it on the same screen. Each card can
  be removed from the device.
- The app's menu gains **Switch person**, which opens `/people`.
- On a television, the app opens `/people` when it starts and more than one
  person is held there, once per launch.
- The sign-in page sends a device that holds people to `/people` first, with a
  way back to signing in.
- **Security** gains **PIN**: set, change or clear, with the password.

Signing in from a phone — the television shows a code, a person signed in
elsewhere approves it — is the next increment, asked for at the same time.

## Verification

- `api.TestASwitchReachesOnlySomebodyHeldOnTheDevice`: a switch reaches only a
  user held on the device; another account's id, an account signed in
  elsewhere, and a forged `cms_held` are 404 — mutation-verified.
- `api.TestFiveWrongPINsRemoveAPersonFromTheDevice`: a wrong PIN is refused
  with the tries left; the fifth revokes the held session and drops it; a
  right PIN resets the count — mutation-verified.
- `api.TestAnAdministratorWithoutAPINIsNotHeld`: an administrator without a
  PIN is revoked, not held, on *Add person* and on a switch away; with a PIN,
  held; cleared while held, refused and dropped — mutation-verified.
- `api.TestSuspendingAnAccountEndsItsHeldSessions`: suspending an account
  kills its held sessions; they leave the list. Two guards hold it (the
  session is revoked, and the account cannot act), so removing either alone
  is not caught.
- `api.TestSettingAPINNeedsThePassword`: setting a PIN needs the password; a
  PIN outside 4–8 digits is refused; it is kept as an argon2id hash and never
  returned — mutation-verified.
- Live, with a television's user agent: two people signed in, the screen at
  launch, switching with and without a PIN, *Add person*, removing, signing
  out leaving the other held.
