# ADR-0084: Choosing the quality when asking or adding

**Status:** accepted
**Date:** 2026-11-30
**Related:** [ADR-0027](0027-a-default-quality-profile.md), [ADR-0035](0035-a-quality-profile-per-title.md) (whose rejected alternative, choosing when a title is added, this takes), [ADR-0075](0075-requests-add-themselves-seasons-removals.md), [ADR-0082](0082-the-most-seeders-first.md)

## The problem

The operator asked for a quality profile to choose, with 1080p as the default.
A title could have its own profile (ADR-0035), but only from its page, after it
was added. Adding a title or approving a request starts its search at once
(ADR-0071, ADR-0075), so by then it could already be downloading in the wrong
quality. Somebody who may only request could not choose at all.

Nor was the default really 1080p. *HD-1080p* also allowed 720p, and *Ultra-HD*
allowed 1080p. That was harmless while the best quality came first. With the
most seeders first (ADR-0082) the lower resolution usually wins: in a test, a
film set to *Ultra-HD* was fetched in 1080p. There is no profile editor, so an
operator could not have narrowed them.

## Decisions

1. **Quality is chosen when a film or series is requested or added,** from a
   search result or in words. It starts on the instance's default, shown by
   name: *HD-1080p (default)* unless an administrator changed it. The default
   is sent as `0` and stored as NULL, so the title follows the default if it
   changes. Music and books have no profile, and one sent for them is refused.
2. **It is stored with the title, in the transaction that adds it.** No search
   can start before it is known. `POST /api/v1/media` takes `profile_id`.
3. **A request carries it** (`media_request.quality_profile_id`, migration
   0041). The requests list shows it, so an approver sees it before deciding.
   Approving gives it to the new title. Adding by hand for a request starts on
   it.
4. **A request never changes a title already in the library.** The approver is
   told its quality was left as it is. Somebody who joins an open request joins
   its quality, and is told when that is not the one they chose.
5. **A requester reads names only.** `GET /api/v1/requests/quality-profiles`
   needs `request.submit`, and gives each profile's id and name, and which is
   the default. The full rules still need `acquisition.search`. A request's
   choice takes effect only through somebody who may add titles
   (`library.edit`).
6. **A built-in profile allows only the resolution it names.** *HD-1080p* is
   1080p and *Ultra-HD* is 2160p; *HD-720p* already was 720p, and *Any* is still
   anything. Migration 0041 changes an existing instance's built-in profile
   only when its allowed list is exactly as it shipped.

## Consequences

- A title on *HD-1080p* with no 1080p release waits; it no longer falls back to
  720p. Nor does *Ultra-HD* fall back to 1080p. The choice is changed on the
  title's page.
- Files already in the library are not touched. With upgrades on, a 720p file
  under *HD-1080p* is still below the cutoff, as it was.
- Which profile is the default is not changed: an instance whose administrator
  chose another one keeps it.
- An approver cannot change a request's quality while approving it. They deny
  it, or change the title's afterwards, when its search may have started.
