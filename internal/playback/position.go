package playback

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jakethecake75/cmediastack/internal/authz"
	"github.com/jakethecake75/cmediastack/internal/library"
	"github.com/jakethecake75/cmediastack/internal/platform/db"
)

// Where somebody got to, and the two judgements that go with it: whether they
// finished, and whether a stored position is still worth returning to.

// Position is one person's place in one file.
type Position struct {
	UserID    int64
	FileID    int64
	Position  time.Duration
	Duration  time.Duration
	Finished  bool
	UpdatedAt time.Time
}

// The rules. Both are conservative in the direction that costs a viewer less:
// being told to start again is a minor annoyance, being dropped into the wrong
// scene or into the last two minutes is not.
const (
	// ResumeFloor is how far in a position has to be before it is worth
	// returning to. Below it, a viewer pressed play and changed their mind, and
	// resuming forty seconds into a film is more irritating than starting it.
	ResumeFloor = 60 * time.Second

	// FinishedFraction and FinishedCap estimate where the end credits begin,
	// for a file whose chapters do not say (ADR-0089).
	//
	// Both are needed, and each fixes what the other gets wrong. A percentage
	// alone is wrong for long films: 5% of four hours is twelve minutes. A
	// fixed time alone is wrong for short ones: eight minutes left in a
	// twenty-two-minute episode is the whole last act.
	//
	// Taking the SMALLER of the two gives: a 22-minute episode ~66 seconds from
	// the end, a 45-minute one ~2¼ minutes, a two-hour film 6 minutes, and
	// anything over two hours forty 8 minutes.
	FinishedFraction = 0.05
	FinishedCap      = 8 * time.Minute

	// DurationDrift is how much a file's length may differ from the length
	// recorded with a position before the position is disbelieved. A re-encode
	// that trims a few frames is the same film; one that differs by more is
	// something else, and 01:12:30 into it is not the same scene.
	DurationDrift = 0.05
)

// nearTheEnd reports whether a chapter is late enough to be the end credits:
// in the last fifth. A chapter's name is a stranger's, and one that is wrong
// must not make half a film count as watched.
func nearTheEnd(at, duration time.Duration) bool {
	return at < duration && at >= duration-duration/5
}

// CreditsAt is where the end credits begin: what the file's chapters say, or
// the estimate. Zero when the duration is unknown.
func CreditsAt(duration, chapter time.Duration) time.Duration {
	if duration <= 0 {
		return 0
	}
	if nearTheEnd(chapter, duration) {
		return chapter
	}
	return duration - min(time.Duration(float64(duration)*FinishedFraction), FinishedCap)
}

// IsFinished reports whether a position counts as having watched the thing: it
// has reached the credits. chapter is where the file says they begin, or zero.
func IsFinished(position, duration, chapter time.Duration) bool {
	// An unknown duration is the case where guessing "finished" would silently
	// lose somebody's place.
	return duration > 0 && position >= CreditsAt(duration, chapter)
}

// ResumeAt reports where playback should actually start, and whether that is a
// resume rather than a fresh start.
//
// currentDuration is the file's length NOW, which is what makes a stale
// position detectable.
func (p Position) ResumeAt(currentDuration time.Duration) (time.Duration, bool) {
	switch {
	case p.Finished:
		// Finished means finished. Resuming at 99% would make pressing play on
		// something you watched last week drop you into the credits.
		return 0, false
	case p.Position < ResumeFloor:
		return 0, false
	case !p.describesDuration(currentDuration):
		// The file is not the length it was. The position is a number of
		// seconds into a file that no longer exists.
		return 0, false
	case currentDuration > 0 && p.Position >= currentDuration:
		// Past the end of the file as it is now.
		//
		// Guarded on currentDuration being KNOWN. Without the guard, an
		// unprobed file — duration zero — makes every position "past the end",
		// so the one case describesDuration deliberately treats leniently was
		// thrown away two lines later. Found by the test for exactly that case.
		return 0, false
	}
	return p.Position, true
}

// describesDuration reports whether this position was recorded against a file
// of about the current length.
func (p Position) describesDuration(current time.Duration) bool {
	if p.Duration <= 0 || current <= 0 {
		// One of them is unknown, so there is nothing to contradict. Trusting
		// the position here is the lenient choice and it is the right one: an
		// unprobed file should not cost somebody their place.
		return true
	}
	diff := p.Duration - current
	if diff < 0 {
		diff = -diff
	}
	return float64(diff) <= float64(current)*DurationDrift
}

// Positions stores playback positions.
type Positions struct {
	db  *db.DB
	now func() time.Time
}

// NewPositions builds the repository.
func NewPositions(database *db.DB, now func() time.Time) *Positions {
	if now == nil {
		now = time.Now
	}
	return &Positions{db: database, now: now}
}

// ErrNoPosition means this person has no recorded place in this file.
var ErrNoPosition = errors.New("playback: no recorded position")

// Save records where the caller got to.
//
// The USER comes from the context, never from the caller's arguments. A
// signature taking a user id would be one where a handler could write somebody
// else's history by passing a different number, and no amount of care at the
// call site is as good as not being able to express it.
func (p *Positions) Save(ctx context.Context, fileID int64,
	position, duration time.Duration) (Position, error) {

	if err := authz.RequirePermission(ctx, authz.PermBrowse); err != nil {
		return Position{}, err
	}
	actor := authz.FromContext(ctx)
	if actor == nil || actor.UserID <= 0 {
		return Position{}, fmt.Errorf("playback: no principal to record a position for")
	}

	if position < 0 {
		position = 0
	}
	// A player that reports a position past the end is reporting a position at
	// the end. Storing the larger number would make the file look longer than
	// it is the next time the position is judged against it.
	if duration > 0 && position > duration {
		position = duration
	}

	chapter, err := p.creditsChapter(ctx, fileID)
	if err != nil {
		return Position{}, err
	}
	rec := Position{
		UserID: actor.UserID, FileID: fileID,
		Position: position, Duration: duration,
		Finished:  IsFinished(position, duration, chapter),
		UpdatedAt: p.now().UTC(),
	}

	if _, err := p.db.ExecContext(ctx, `
		INSERT INTO playback_position
		  (user_id, media_file_id, position_ms, duration_ms, finished, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, media_file_id) DO UPDATE SET
		  position_ms = excluded.position_ms,
		  duration_ms = excluded.duration_ms,
		  finished    = excluded.finished,
		  updated_at  = excluded.updated_at`,
		rec.UserID, rec.FileID, rec.Position.Milliseconds(),
		rec.Duration.Milliseconds(), boolInt(rec.Finished),
		ts(rec.UpdatedAt)); err != nil {
		return Position{}, fmt.Errorf("playback: recording a position: %w", err)
	}
	return rec, nil
}

// creditsChapter is what the file's probe says of its credits, zero when it
// has none or has not been probed.
func (p *Positions) creditsChapter(ctx context.Context, fileID int64) (time.Duration, error) {
	var ms int64
	err := p.db.QueryRowContext(ctx,
		`SELECT COALESCE(credits_ms, 0) FROM media_probe WHERE media_file_id = ?`, fileID).Scan(&ms)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("playback: reading where the credits are: %w", err)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// Get returns the caller's place in a file.
func (p *Positions) Get(ctx context.Context, fileID int64) (Position, error) {
	if err := authz.RequirePermission(ctx, authz.PermBrowse); err != nil {
		return Position{}, err
	}
	actor := authz.FromContext(ctx)
	if actor == nil || actor.UserID <= 0 {
		return Position{}, ErrNoPosition
	}

	var (
		rec                    Position
		positionMS, durationMS int64
		finished               int
		updated                string
	)
	err := p.db.QueryRowContext(ctx, `
		SELECT position_ms, duration_ms, finished, updated_at
		  FROM playback_position
		 WHERE user_id = ? AND media_file_id = ?`,
		actor.UserID, fileID).Scan(&positionMS, &durationMS, &finished, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Position{}, ErrNoPosition
	}
	if err != nil {
		return Position{}, fmt.Errorf("playback: reading a position: %w", err)
	}

	rec.UserID = actor.UserID
	rec.FileID = fileID
	rec.Position = time.Duration(positionMS) * time.Millisecond
	rec.Duration = time.Duration(durationMS) * time.Millisecond
	// Judged again as well as read: a place saved under an older rule, or
	// before the file's chapters were read, is held to this one (ADR-0089).
	chapter, err := p.creditsChapter(ctx, fileID)
	if err != nil {
		return Position{}, err
	}
	rec.Finished = finished == 1 || IsFinished(rec.Position, rec.Duration, chapter)
	rec.UpdatedAt = parseTS(updated)
	return rec, nil
}

// InProgressItem is one thing to go on watching, with what it is (ADR-0069).
type InProgressItem struct {
	FileID, ItemID     int64
	TMDBID             int64 // 0 when the title is not identified: it has no artwork
	Kind, Title        string
	Year               int
	Season, Episode    int
	Position, Duration time.Duration
	UpdatedAt          time.Time
	// UpNext is an episode not begun, offered because the one before it was
	// finished (ADR-0089).
	UpNext bool
}

// InProgress is what the caller is part-way through, newest first — Home's
// Continue watching — limited to titles the caller may see (ADR-0037).
//
// One entry a title (ADR-0089): the place saved last. Less than ResumeFloor in
// is not a place. One at the credits is finished, and a finished episode gives
// way to the next one on disk, or takes its series off the list: an older
// episode left half-way is not what the caller was watching.
//
// With an itemID it is that title alone: the same entry first, then every
// other unfinished episode, for the bars on a series' page.
func (p *Positions) InProgress(ctx context.Context, itemID int64, limit int) ([]InProgressItem, error) {
	if err := authz.RequirePermission(ctx, authz.PermBrowse); err != nil {
		return nil, err
	}
	actor := authz.FromContext(ctx)
	if actor == nil || actor.UserID <= 0 {
		return nil, ErrNoPosition
	}
	places, err := p.places(ctx, actor.UserID, itemID)
	if err != nil {
		return nil, err
	}

	unfinished := map[int64]InProgressItem{} // by file
	for _, pl := range places {
		if !pl.finished {
			unfinished[pl.FileID] = pl.InProgressItem
		}
	}

	var out []InProgressItem
	seenItem, listed := map[int64]bool{}, map[int64]bool{}
	for _, pl := range places {
		if len(out) == limit {
			break
		}
		it, first := pl.InProgressItem, !seenItem[pl.ItemID]
		seenItem[pl.ItemID] = true
		switch {
		case !first && itemID == 0:
			continue
		case pl.finished && !first:
			continue
		case pl.finished:
			next, ok, err := p.nextEpisode(ctx, it.ItemID, it.Season, pl.lastEpisode)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			if begun, ok := unfinished[next.FileID]; ok {
				begun.UpdatedAt = it.UpdatedAt
				it = begun
			} else {
				it.FileID, it.Season, it.Episode = next.FileID, next.Season, next.Episode
				it.Position, it.Duration, it.UpNext = 0, 0, true
			}
		}
		if !listed[it.FileID] {
			listed[it.FileID] = true
			out = append(out, it)
		}
	}
	return out, nil
}

// place is a saved position worth judging: past ResumeFloor.
type place struct {
	InProgressItem
	lastEpisode int // of a file holding several
	finished    bool
}

func (p *Positions) places(ctx context.Context, userID, itemID int64) ([]place, error) {
	scope, args := library.Visible(ctx, "i")
	args = append([]any{userID, ResumeFloor.Milliseconds(), itemID, itemID}, args...)
	rows, err := p.db.QueryContext(ctx, `
		SELECT pp.media_file_id, i.id, COALESCE(i.tmdb_id, 0), i.kind, i.title, COALESCE(i.year, 0),
		       COALESCE(f.season, 0), COALESCE(f.episode, 0), COALESCE(f.episode_last, f.episode, 0),
		       pp.position_ms, pp.duration_ms, pp.finished, COALESCE(m.credits_ms, 0), pp.updated_at
		  FROM playback_position pp
		  JOIN media_file f ON f.id = pp.media_file_id
		  JOIN media_item i ON i.id = f.item_id
		  LEFT JOIN media_probe m ON m.media_file_id = f.id
		 WHERE pp.user_id = ? AND pp.position_ms >= ? AND (? = 0 OR i.id = ?) AND `+scope+`
		 ORDER BY pp.updated_at DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("playback: reading places: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []place
	for rows.Next() {
		var pl place
		var posMS, durMS, creditsMS int64
		var finished int
		var updated string
		if err := rows.Scan(&pl.FileID, &pl.ItemID, &pl.TMDBID, &pl.Kind, &pl.Title, &pl.Year,
			&pl.Season, &pl.Episode, &pl.lastEpisode, &posMS, &durMS, &finished, &creditsMS, &updated); err != nil {
			return nil, fmt.Errorf("playback: reading places: %w", err)
		}
		pl.Position, pl.Duration = time.Duration(posMS)*time.Millisecond, time.Duration(durMS)*time.Millisecond
		pl.UpdatedAt = parseTS(updated)
		pl.finished = finished == 1 || IsFinished(pl.Position, pl.Duration, time.Duration(creditsMS)*time.Millisecond)
		out = append(out, pl)
	}
	return out, rows.Err()
}

// NextEpisode is the episode after one, when this instance has its file.
type NextEpisode struct {
	FileID          int64
	Series          string
	Season, Episode int
	Title           string // empty when the provider has not named it
}

// Next is the episode after the one in a file, if it is on disk and the caller
// may see it (ADR-0089).
func (p *Positions) Next(ctx context.Context, fileID int64) (NextEpisode, bool, error) {
	if err := authz.RequirePermission(ctx, authz.PermBrowse); err != nil {
		return NextEpisode{}, false, err
	}
	scope, args := library.Visible(ctx, "i")
	var itemID int64
	var series string
	var season, last int
	err := p.db.QueryRowContext(ctx, `
		SELECT i.id, i.title, COALESCE(f.season, 0), COALESCE(f.episode_last, f.episode, 0)
		  FROM media_file f JOIN media_item i ON i.id = f.item_id
		 WHERE f.id = ? AND `+scope, append([]any{fileID}, args...)...).Scan(&itemID, &series, &season, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return NextEpisode{}, false, nil
	}
	if err != nil {
		return NextEpisode{}, false, fmt.Errorf("playback: reading what a file is: %w", err)
	}
	next, ok, err := p.nextEpisode(ctx, itemID, season, last)
	next.Series = series
	return next, ok, err
}

// nextEpisode is the file holding the episode after season and episode. The
// next one the provider lists, never the next one on disk: with a gap between
// them there is no next, rather than an episode skipped unsaid. A series with
// nothing listed after it counts on by one. Specials lead only to specials.
func (p *Positions) nextEpisode(ctx context.Context, itemID int64, season, episode int) (NextEpisode, bool, error) {
	if episode <= 0 { // a film, or a file that does not say which episode it is
		return NextEpisode{}, false, nil
	}
	n := NextEpisode{Season: season, Episode: episode + 1}
	err := p.db.QueryRowContext(ctx, `
		SELECT season_number, number, title FROM episode
		 WHERE item_id = ? AND ((season_number = ? AND number > ?) OR (season_number > ? AND ? > 0))
		 ORDER BY season_number, number LIMIT 1`,
		itemID, season, episode, season, season).Scan(&n.Season, &n.Episode, &n.Title)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return NextEpisode{}, false, fmt.Errorf("playback: reading the next episode: %w", err)
	}
	err = p.db.QueryRowContext(ctx, `
		SELECT id FROM media_file
		 WHERE item_id = ? AND season = ? AND ? BETWEEN episode AND COALESCE(episode_last, episode)
		 ORDER BY id LIMIT 1`, itemID, n.Season, n.Episode).Scan(&n.FileID)
	if errors.Is(err, sql.ErrNoRows) {
		return NextEpisode{}, false, nil
	}
	if err != nil {
		return NextEpisode{}, false, fmt.Errorf("playback: finding the next episode's file: %w", err)
	}
	return n, true, nil
}

// Forget removes the caller's place in a file.
//
// The counterpart to a history that is kept at all: somebody who watched
// something should be able to un-record that without waiting for the retention
// window.
func (p *Positions) Forget(ctx context.Context, fileID int64) error {
	if err := authz.RequirePermission(ctx, authz.PermBrowse); err != nil {
		return err
	}
	actor := authz.FromContext(ctx)
	if actor == nil || actor.UserID <= 0 {
		return nil
	}
	if _, err := p.db.ExecContext(ctx,
		`DELETE FROM playback_position WHERE user_id = ? AND media_file_id = ?`,
		actor.UserID, fileID); err != nil {
		return fmt.Errorf("playback: forgetting a position: %w", err)
	}
	return nil
}

// Purge removes positions older than the retention window.
//
// Playback history is a record of what somebody watched and when, which
// docs/THREAT-MODEL.md lists as an asset in its own right. Keeping it forever
// is a choice nobody made; the retention window is configuration, and this is
// the task that honours it.
//
// Runs with the scheduler's system principal, so it takes no user.
func (p *Positions) Purge(ctx context.Context, olderThan time.Duration) (int64, error) {
	if err := authz.RequirePermission(ctx, authz.PermBrowse); err != nil {
		return 0, err
	}
	if olderThan <= 0 {
		// A zero window would delete everything, which is not what an unset
		// value means. The config lint has a default; this is the second line.
		return 0, fmt.Errorf("playback: refusing to purge with no retention window")
	}
	cutoff := p.now().UTC().Add(-olderThan)
	res, err := p.db.ExecContext(ctx,
		`DELETE FROM playback_position WHERE updated_at < ?`, ts(cutoff))
	if err != nil {
		return 0, fmt.Errorf("playback: purging positions: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
