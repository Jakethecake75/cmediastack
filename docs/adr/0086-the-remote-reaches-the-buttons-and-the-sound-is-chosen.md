# ADR-0086: The remote reaches the player's buttons, and the sound is chosen

**Status:** accepted
**Date:** 2026-12-09
**Related:** [ADR-0079](0079-a-samsung-television-app.md), [ADR-0080](0080-staying-signed-in.md),
[ADR-0020](0020-playback.md), [ADR-0071](0071-transcoding-and-grab-on-add.md)

## The problem

The operator reported three things (2026-12-09):

1. **On the television the player's buttons could not be reached.** Left and
   right seeked and Back left the film, but Subtitles, Playback speed and
   Settings never took focus. The player opens with focus on the picture
   (`#watch-player`), which fills the window and holds every control. The
   remote moves only to something *wholly* in the direction pressed, measured
   from the edges of what has focus — and nothing inside the picture is wholly
   below or above the picture's own edges. Up and down went nowhere. Measured
   on the real markup and stylesheet with a television's user agent: from the
   picture, no control was reachable at all.
2. **Chrome on Windows played some films in silence**, saying *This server did
   not expect your browser to play this file, but your browser says it can.*
   The server refuses direct play when the default sound is a codec browsers
   do not decode (AC3, E-AC3, DTS, TrueHD — most films ripped from a disc). The
   player then asked the browser, but only about the **picture**; told it
   could, it played the file directly and Chrome dropped the sound it could not
   decode, without an error.
3. **There was no way to choose the sound.** A file with several languages
   played its default track, which is not always the one wanted. A browser
   cannot choose a track in a file it plays directly (`audioTracks` is behind a
   flag in Chrome and absent on Tizen), and a conversion carried the default.

## Decisions

### 1. A move out of something that holds its target starts from its middle

`remote.js` measures a move from the centre of what has focus when the
candidate is inside it. From the picture, Down reaches the row of Subtitles,
Playback speed and Settings, and Up the top bar; from any button the rules
are as before. The fix is in the one function every move goes through, so any
other container given focus behaves the same.

On a television, Back from a button returns to the picture, where left and
right seek; Back from the picture leaves the film, as before. Without this the
only way back to seeking was out of the film.

### 2. The sound is never argued for

`askTheBrowser` overrules the server only for the picture and the container.
A film whose default sound the server says no browser decodes is converted:
the picture copied where it can be, the sound re-encoded to AAC. Asking
`canPlayType` about AC3 was rejected: it answers for a codec on its own, not
for that codec in a Matroska file played directly, and the failure it would
risk is silence nobody is told about.

### 3. The conversion carries a chosen track: `audio_track`

`GET /api/v1/files/{id}/convert` takes `audio_track`, a stream index from the
file's `audio` list (already in the playback answer). It is parsed as a
non-negative integer, and a number that is not one of the file's audio streams
is refused with 400 before anything starts — no request value reaches ffmpeg
except through the probe (`playback.ChooseAudio` makes that stream the default
in a copy of the probe; the plan maps it as it mapped the default, re-encoding
it when the browser cannot decode it).

### 4. Settings → Language, remembered

Settings in the player lists **Language** when a file has more than one sound,
each named by its language (`Intl.DisplayNames`) and title, with its codec and
channels. Choosing one plays a conversion that carries it from the current
second — a direct play becomes a remux, which copies the picture — and its
language is kept in the browser (`localStorage`, `cms.audioLang`). A film
whose default sound is in another language but which has the remembered one
starts in it. A cast carries the chosen track too.

Nothing is assumed before a person chooses: no language is the default until
one is picked, so a film is not converted for a preference nobody stated.

## Rejected alternatives

**A preferred language in the account, kept by the server.** It would follow a
person between devices, but needs a column, a route and a settings screen; one
television and one laptop are each set once.

**Switching tracks with `HTMLMediaElement.audioTracks`.** Chrome ships it
behind a flag and Tizen's browser does not have it.

**Handing the remote a list of the player's buttons in order.** It would fix
the player and nothing else that holds its controls, and would have to be kept
in step with the markup.

## Verification

- `playback.TestAChosenAudioTrackIsTheOneConverted` — the chosen index is
  mapped, re-encoded when it must be, the probe is not changed, and a missing
  track is refused — mutation-verified.
- `api.TestConvertOptionsAreParsedOrRefused` — `audio_track` read, and a
  negative or non-numeric one refused — mutation-verified.
- In Google Chrome against a live instance, a 60-second film with an AC3
  English default and an AAC German track: converted rather than played
  directly, with sound decoded (`webkitAudioDecodedByteCount`); Settings →
  Language lists both by name; choosing German restarts with `audio_track=2`
  and sound, is remembered, and the next play starts in German; a track the
  file lacks is refused with 400. With a television's user agent: Down from the
  picture reaches Subtitles, Right reaches Playback speed and Settings, OK opens
  the menu, Down moves in it, Back closes it, Back from a button returns to the
  picture, and Back from the picture leaves. The same remote, from `HEAD`
  before this change, reached nothing from the picture. Not in the tree's Go
  tests (ADR-0011: no JavaScript test runner).
