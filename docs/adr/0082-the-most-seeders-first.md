# ADR-0082: The most seeders first

**Status:** accepted
**Date:** 2026-11-30
**Related:** [ADR-0030](0030-automatic-acquisition.md), [ADR-0035](0035-a-quality-profile-per-title.md), [ADR-0046](0046-searching-for-and-grabbing-an-album.md), [ADR-0049](0049-a-books-files.md), [ADR-0062](0062-upgrading-albums-to-lossless.md); replaces their order of matches, and the "seeders break ties" decision of the search service

## The problem

Matches were put in order by quality, and seeders only broke ties. A 1080p
Blu-ray with three seeders was fetched ahead of a WEB-DL with nine hundred that
the profile also accepts, and such a download can crawl or stall. The operator
asked for the most seeded release that meets every criterion.

## Decisions

1. **The criteria decide what may be grabbed, as before.** The title, year,
   season or episode; the profile's qualities and its required and forbidden
   terms; for an album or a book, a named format; and the machine's stricter
   rules (ADR-0030). None is loosened, and a refused release never comes
   before an accepted one, however many seeders it has.
2. **Of those, the most seeded comes first.** Equal seeders are decided by the
   profile's order of qualities, then the later revision, then the score
   (preferred terms, or the format's rank for an album or a book).
3. **Everywhere, by one function.** `search.Better` orders films, episodes,
   packs, albums and books, what a person's search shows and what is fetched
   for them. It replaces four copies, one of which left out the revision.
4. **A season still tries a pack before its episodes** (ADR-0033). Seeders
   choose between packs, not between a pack and its episodes.

## Consequences

- **Every quality a profile allows is now equal until seeders tie.** A profile
  that allows two resolutions mostly fetches the lower, which is why the
  built-in ones now allow one each (ADR-0084). A preferred term only breaks
  ties; only a required or forbidden one decides.
- With upgrades on (ADR-0036), a release below the cutoff may be fetched first
  and replaced later. Every step must still beat the file held. With them off,
  the first one fetched is kept.
- An album may come as MP3 and a book as PDF. An album upgrade still takes only
  lossless (ADR-0062).
- Seeders are what the indexer says. A false number can move a release up the
  list, but cannot get one accepted.
