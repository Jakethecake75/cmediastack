# ADR-0089: One place a title, the next episode, and an original that fails is converted

**Status:** accepted
**Date:** 2027-01-01
**Related:** [ADR-0020](0020-playback.md) (the finished rule), [ADR-0069](0069-home-request-settings.md) and
[ADR-0078](0078-a-title-has-a-page-and-home-shows-pictures.md) (Continue watching),
[ADR-0088](0088-the-sound-is-asked-for-and-checked.md) (the notice), [ADR-0037](0037-libraries-and-rating-ceilings.md)

## The problems

The operator asked for these, after v0.7.2:

- On the television, now and then, *This server did not expect your browser to
  play this file* over the picture, on no particular set, film or episode.
- Continue watching listed several episodes of one series. It should hold one,
  the latest, and none that is finished.
- A next-episode button, and the next episode by itself, from about when the
  credits begin.
- Nothing in Continue watching that was only opened (under a minute), or that
  has only its credits left (five to eight minutes of a film).

The notice follows the file, not the set: it was shown whenever the server's
rules refuse a file's container or codec and the browser says it plays it,
which on a television is most HEVC. It reported a success. And if the browser
was wrong, a direct play had nothing to fall back on.

## Decisions

### 1. The notice goes to Info, and a failed original is converted

It is no longer put over the picture. When a direct play the server had argued
against fails with a decoding or unsupported-source error, the player switches,
once, to the conversion the server already offered, from the same place. A
network error is not a reason to convert, and a file the server approves has no
conversion on offer and keeps its message.

### 2. Finished means the credits have begun

`playback.CreditsAt` is the one answer, for saving, resuming, Continue watching
and the player's button: the start of a chapter named as the credits ("credits"
anywhere in it, or *outro*, *ending*, *end titles*) in the last fifth of the
file; otherwise the smaller of 5% and **8 minutes** from the end, where it was
3. A two-hour film is finished with six minutes left, a 45-minute episode with
two and a quarter. The last fifth is the limit because a chapter's name is a
stranger's: a wrong one must not make half a film count as watched.

`ffprobe` is asked for chapters as well, and the answer is kept in
`media_probe.credits_ms`. A probe from before has NULL there and is taken again
the next time its file is opened. Places already saved are judged by this rule
when they are read, so nothing has to be rewritten.

### 3. Continue watching has one entry a title

The place saved last speaks for the title. Under a minute in is not a place.
A finished film leaves. A finished episode gives way to the next one, if it is
on disk — from the place left in it, if there is one — and otherwise its series
leaves; an older episode left half-way never comes back in its stead.

`GET /api/v1/me/continue?item=` is one title's: the same entry, then its other
unfinished episodes, which a series' page draws as bars.

### 4. The next episode is offered at the credits and plays at the end

`GET /api/v1/files/{id}/playback` says where the credits begin and which
episode is next. From there the player shows *Play now* and *Cancel*; on a
television the remote is already on *Play now*. When the file ends the next
plays, unless it was cancelled. A stream that breaks off before the credits
also "ends", and is not followed.

Next is the next episode the provider lists, across seasons, and only if its
file is here: a missing episode is not skipped. Where nothing is listed it is
the next number. Specials lead only to specials. It is read under the account's
library scope.

## Rejected alternatives

**Finding the credits in the picture** (black frames, a shared closing tune).
It needs every file decoded ahead of time. Chapters are exact where they exist
and the estimate is close where they do not.

**Dropping a series when an episode is finished**, until the next is started.
The next episode is what the person most likely came for.

**A countdown, and asking "are you still watching?"** Neither was asked for. A
series plays on until it runs out, is cancelled or is stopped.

## Limits

- Without chapters the button may come a little before or after the credits.
- A browser that drops a picture it cannot decode and plays the sound reports
  no error, so decision 1 does not catch it.
- Casting does not offer the next episode.

## Verification

- `playback.TestFinishedMeansNearEnoughTheEndAtEveryLength`,
  `TestACreditsChapterDecidesWhatIsFinished`, `TestOldPlacesAreJudgedAgain`,
  `TestContinueWatchingHasOneEntryASeries`,
  `TestTheNextEpisodeIsTheNextListedAndOnDisk`,
  `TestAProbeFindsTheCreditsChapter` (a real ffprobe),
  `TestAProbeWithoutCreditsReadIsNotCurrent`; `api.TestATitlesPlacesAndTheNextEpisode`.
- In headless Chromium against a live instance, seventeen checks: the offer
  appears as the credits begin, goes on seeking back, and stays away once
  cancelled; the next episode plays at the end; the last offers nothing; Home
  and the title's page follow; with a television's user agent the remote is on
  the button and OK plays it; an HEVC file the browser was made to claim and
  then refused is converted from the same second, with nothing over the
  picture. Not in the tree's Go tests (ADR-0011: no JavaScript test runner).
  **Not checked on a television.**
