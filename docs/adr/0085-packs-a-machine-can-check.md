# ADR-0085: Magnet packs, and packs of several seasons, for automatic acquisition

**Status:** accepted
**Date:** 2026-12-05
**Related:** [ADR-0033](0033-season-packs.md), [ADR-0057](0057-multi-season-packs.md),
[ADR-0030](0030-automatic-acquisition.md), [ADR-0082](0082-the-most-seeders-first.md)

## The problem

A finished series requested today should arrive as packs: one download a
season, or one for the whole series. Automatic acquisition fetched it an
episode at a time instead, for two reasons ADR-0033 and ADR-0057 chose:

- **A pack offered only as a magnet link was refused.** The machine reads a
  pack's file list before queueing it, to see that every wanted episode is
  there, and a magnet carries no file list. Public trackers reached through an
  aggregator usually offer nothing else, so on such an instance no pack was
  ever grabbed by the machine.
- **A pack of several seasons was never grabbed by the machine.** A finished
  series is often released only as `S01-S05` or `Complete Series`.

The operator asked for both (2026-12-05): a pack first, episodes only when
there is no pack, or none with seeders.

## Decisions

### 1. A magnet pack is checked once its file list arrives, before any of it downloads

A magnet pack is added to the queue **without being started**. The engine wants
no piece of it; it asks peers only for the metadata, which holds the file
list. The pass waits up to **two minutes** for it (`packFileListWait`), then
runs the same check a `.torrent` gets (`importer.CheckSeasons`):

- every wanted episode is there: the download is started, as any grab is;
- some are not, or no peer sent the file list in time: the download is removed
  (`download.Manager.Remove`). Its row stays, stopped, as every removed
  download's does, so it is never grabbed again (ADR-0070); and it is
  remembered as a failure, so the next pick passes over it. The season then
  falls back to its next pack, and then to single episodes, as a pack refused
  for any other reason does.

A wait that ran out counts toward the pass's three failed attempts
(`maxAttempts`), so a pass waits at most six minutes on magnets that never
resolve; a pass has ten (`passDeadline`).

### 2. A pack of several seasons, when every season in it is wholly wanted

A season's search by the machine now matches packs of several seasons that
include it, as a person's does (ADR-0057): the span the name gives, and
`Complete Series` to the highest regular season the provider lists. Such a
pack is grabbed only when **every season in its span** meets ADR-0033's rule
for one season's pack — settled, every episode wanted, none downloading. One
season held in part, or still airing, refuses the whole pack: *it holds seasons
1 to 5, and not every episode of season 3 is wanted, free and finished airing*.

It must be seen to hold every wanted episode of every season in its span, by
the same check, `.torrent` or magnet.

### 3. The widest pack first

Of the packs that include the season searched for, those spanning more seasons
are tried first; among packs of one width, the most seeded first (ADR-0082). A
pack of five seasons answers five searches. A dead pack — no seeders — is never
grabbed (ADR-0030), so *wider first* never chooses a pack nobody can send.

A grabbed pack is recorded against every episode of every season it holds, and
none of those seasons is searched again in the same pass.

## Rejected alternatives

**Starting a magnet pack and checking it as it downloads.** The file list
arrives before the first piece is wanted; starting first would spend bandwidth
on a pack that may be refused a moment later.

**Checking a magnet pack in a later task instead of waiting in the pass.** It
needs a state for *queued, not yet checked* that survives a restart, and a
task to settle it. Waiting is two minutes at most, inside a pass that already
holds the lock and has the budget.

**The most seeded pack first, whatever its width.** It fetches a finished
series one season a pass when one download would have done.

## Known limitations

- **A restart during the two-minute wait** restores the paused magnet with
  every other queued download, and starts it unchecked. Its import still files
  only the episodes its own files name.
- **The recent-release feed** still matches only packs of one season.
- **A season held in part** is still completed one episode at a time
  (ADR-0033).

## Verification

| Claim | Test |
|---|---|
| A magnet pack is added, not started, and started only once its file list holds the season | `acquire.TestAMagnetPackIsCheckedBeforeItDownloads` |
| A magnet pack that is short, or whose file list never comes, is removed and the episodes are grabbed instead | `acquire.TestAMagnetPackIsCheckedBeforeItDownloads` |
| The engine hands over a magnet's file list once peers send it, without downloading, and gives up when told | `download.TestAMagnetsFilesAreKnownBeforeItDownloads` |
| A pack of several seasons is grabbed only when every season in it is wholly wanted and settled, the widest first | `acquire.TestAPackOfSeveralSeasonsIsGrabbedWhenAllOfItIsWanted` |
| A pack of several seasons is checked for every season it spans | `importer.TestCheckSeasonsWantsEverySeason` |
