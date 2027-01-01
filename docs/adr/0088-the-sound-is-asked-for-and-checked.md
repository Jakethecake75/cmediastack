# ADR-0088: The sound is asked for and checked, and a new build's code reaches the browser

**Status:** accepted
**Date:** 2026-12-09
**Related:** [ADR-0086](0086-the-remote-reaches-the-buttons-and-the-sound-is-chosen.md) (replaces its decision 2),
[ADR-0020](0020-playback.md), [ADR-0071](0071-transcoding-and-grab-on-add.md),
[ADR-0089](0089-one-place-a-title-and-the-next-episode.md) (moves the notice to Info, and converts a direct play that fails)

## The problem

After v0.7.0 was released the operator still saw, in Chrome on Windows, *This
server did not expect your browser to play this file, but your browser says it
can. Trying anyway.* — with no sound. They asked for the sound to be converted
to AAC on the server when it must be, the original kept wherever it plays, and
for a way to check that automatically.

Two causes:

1. **The browser was still running the old player.** The server sends its
   scripts with `Cache-Control: no-cache` and an `ETag`, but something between
   it and the browser (Cloudflare in front of Nginx Proxy Manager) rewrote that
   to a `max-age` of hours and kept the old `app.js` and `remote.js` at the
   edge: measured, `cf-cache-status: HIT`, `Age: 11448` seconds, while the
   origin served the new file. The script URLs never changed between builds,
   so nothing told any cache the old copy was wrong. The same stale `app.js`
   left v0.7.0's new *Switch person* button, in a page that is never cached,
   with nothing listening to it: the operator reported it doing nothing.
2. **The sound was never asked about** (ADR-0086, decision 2). That fixed
   Chrome, but converts AC3 for a television, Safari or Edge that decodes it,
   and nothing noticed when a browser played a file in silence.

## Decisions

### 1. Each page names its scripts and stylesheet by content

The layout links `/assets/…/x.js?v=<version>`, where the version is a hash of
every embedded asset, computed once at start. A new build with any changed
asset has new URLs, so every cache — the browser's, the proxy's, Cloudflare's
— fetches it. The pages themselves are `no-store` already. The asset handler
ignores the query, so an old page still loads.

### 2. The browser is asked about the sound too

`askTheBrowser` may now overrule an `audio-codec` refusal: the default track's
codec is asked of `MediaSource.isTypeSupported` (stricter than `canPlayType`,
which answers "maybe") as `audio/mp4; codecs="ac-3"` and its kin. Measured in
Google Chrome on Windows: no to AC3, E-AC3, DTS and TrueHD, yes to AAC, Opus
and FLAC. So Chrome still gets a conversion that copies the picture and makes
the sound AAC, and a browser that says yes keeps the original sound. A codec
with no name to ask about is not argued for.

### 3. Sound is checked once a direct play is under way

ADR-0086 refused to ask because a wrong yes is silence nobody is told about.
Now it is told. Three seconds into a direct play of a file that has sound,
unmuted, the player reads what the browser decoded —
`webkitAudioDecodedByteCount` in Chromium, `mozHasAudio` in Firefox. If
nothing was, and the server can convert, it switches to a conversion from the
same second and says why. A browser that offers neither counter is trusted.

## Rejected alternatives

**Changing the proxy's cache rules.** That works for one installation; the
URL change works behind any proxy.

**Remembering, per browser, which codecs came out silent.** The question in
decision 2 already answers that before playing; the check is the safety net,
and three seconds of silence on a wrong answer is acceptable.

**The server choosing per device from its user agent.** The browser knows what
it decodes; a user agent says only what it is called.

## Verification

- `web.TestAssetLinksChangeWithTheirContent` — every page links its stylesheet
  and scripts with the asset version, and the version follows the content —
  mutation-verified.
- In Google Chrome against a live instance, a film with AC3 sound: converted
  with sound decoded; with `MediaSource.isTypeSupported` made to say yes to
  AC3, it starts directly, the check finds no sound decoded, and it switches to
  a conversion from where it was, with sound. A film with AAC sound plays
  directly and is not switched. In a desktop Chrome, *Switch person* opens
  *Who's watching?* and the PIN, switching and signing out work as on a
  television (eighteen checks). Not in the tree's Go tests (ADR-0011: no
  JavaScript test runner).
