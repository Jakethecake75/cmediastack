package identity

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jakethecake75/cmediastack/internal/authz"
	"github.com/jakethecake75/cmediastack/internal/platform/audit"
)

// Who's watching? (ADR-0087): the sessions a shared device holds for the
// people signed in on it besides the one in use, and the PIN that guards
// choosing one.

// MaxPINFailures is how many wrong PINs in a row end the held session they
// were made against.
const MaxPINFailures = 5

// PIN errors.
var (
	ErrBadPIN = errors.New("a PIN is 4 to 8 digits")
	// ErrWrongPIN is a wrong PIN with tries left.
	ErrWrongPIN = errors.New("identity: wrong PIN")
	// ErrPINLocked is the last wrong PIN: the caller ends the held session.
	ErrPINLocked = errors.New("identity: too many wrong PINs")
)

var pinPattern = regexp.MustCompile(`^[0-9]{4,8}$`)

// PeekSession reads a held session's cookie value without using it: nothing
// rotates, the idle window does not slide (a list of who is held is not
// anybody watching), and a secret that is not the current one is simply not
// a session here — a held value is never superseded unless it was copied.
// Only a full session of an account that can act is returned.
func (s *Store) PeekSession(ctx context.Context, cookie string) (*Session, *User, error) {
	id, secret, ok := strings.Cut(cookie, ".")
	if !ok || id == "" || secret == "" {
		return nil, nil, ErrSessionInvalid
	}
	var (
		userID                           int64
		currentHash                      string
		mfa                              bool
		created, lastSeen, idleExp, absE string
		revoked                          sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id, refresh_hash, mfa_satisfied, created_at, last_seen_at,
		       idle_expires_at, absolute_expires_at, revoked_at
		FROM session WHERE id = ?`, id).
		Scan(&userID, &currentHash, &mfa, &created, &lastSeen, &idleExp, &absE, &revoked)
	if err != nil {
		return nil, nil, ErrSessionInvalid
	}
	now := s.now()
	if revoked.Valid || !mfa ||
		subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(currentHash)) != 1 ||
		now.After(parseTS(idleExp)) || now.After(parseTS(absE)) {
		return nil, nil, ErrSessionInvalid
	}
	user, err := s.UserByID(ctx, userID)
	if err != nil || user.State != authz.StateActive {
		return nil, nil, ErrSessionInvalid
	}
	return &Session{ID: id, UserID: userID, MFASatisfied: true,
		CreatedAt: parseTS(created), LastSeenAt: parseTS(lastSeen),
		IdleExpires: parseTS(idleExp), AbsExpires: parseTS(absE)}, user, nil
}

// CheckPIN checks the PIN for choosing user on a shared device. A user with
// no PIN needs none. A wrong one counts; the fifth in a row is ErrPINLocked
// and starts the count again. A right one resets it. tries is what is left
// after a wrong one.
func (svc *Service) CheckPIN(ctx context.Context, user *User, pin, sourceIP, userAgent string) (tries int, err error) {
	if user.PINHash == "" {
		return 0, nil
	}
	if VerifyPassword(pin, user.PINHash) == nil {
		_, err := svc.store.db.ExecContext(ctx, `UPDATE app_user SET pin_failures = 0 WHERE id = ?`, user.ID)
		return 0, err
	}
	var n int
	if err := svc.store.db.QueryRowContext(ctx,
		`UPDATE app_user SET pin_failures = pin_failures + 1 WHERE id = ? RETURNING pin_failures`,
		user.ID).Scan(&n); err != nil {
		return 0, err
	}
	if n < MaxPINFailures {
		return MaxPINFailures - n, ErrWrongPIN
	}
	if _, err := svc.store.db.ExecContext(ctx, `UPDATE app_user SET pin_failures = 0 WHERE id = ?`, user.ID); err != nil {
		return 0, err
	}
	_ = svc.audit.Write(ctx, audit.Event{
		ActorUserID: &user.ID, ActorLabel: user.Username,
		Action: audit.ActionPINLocked, Outcome: audit.OutcomeDenied,
		SourceIP: sourceIP, UserAgent: userAgent,
		Detail: fmt.Sprintf("%d wrong PINs; removed from the device", MaxPINFailures),
	})
	return 0, ErrPINLocked
}

// SetPIN sets the caller's own PIN, or clears it with "", given the
// account's password.
func (svc *Service) SetPIN(ctx context.Context, password, pin, sourceIP, userAgent string) error {
	p := authz.FromContext(ctx)
	if p == nil || !p.CanAct() {
		return ErrLoginFailed
	}
	if pin != "" && !pinPattern.MatchString(pin) {
		return ErrBadPIN
	}
	user, err := svc.store.UserByID(ctx, p.UserID)
	if err != nil {
		return err
	}
	if err := VerifyPassword(password, user.PasswordHash); err != nil {
		_ = svc.store.RecordAttempt(ctx, "login", "user:"+strings.ToLower(user.Username), false)
		_ = svc.audit.Write(ctx, audit.Event{
			ActorUserID: &user.ID, ActorLabel: user.Username,
			Action: audit.ActionPINChanged, Outcome: audit.OutcomeFailure,
			SourceIP: sourceIP, UserAgent: userAgent, Detail: "password did not verify",
		})
		return ErrLoginFailed
	}
	var hash any // NULL clears
	detail := "cleared"
	if pin != "" {
		h, err := HashPassword(pin, svc.policy.Argon2)
		if err != nil {
			return err
		}
		hash, detail = h, "set"
	}
	if _, err := svc.store.db.ExecContext(ctx,
		`UPDATE app_user SET pin_hash = ?, pin_failures = 0, updated_at = ? WHERE id = ?`,
		hash, ts(svc.now()), user.ID); err != nil {
		return err
	}
	_ = svc.audit.Write(ctx, audit.Event{
		ActorUserID: &user.ID, ActorLabel: user.Username,
		Action: audit.ActionPINChanged, SourceIP: sourceIP, UserAgent: userAgent, Detail: detail,
	})
	return nil
}

// RecordSwitch writes a person chosen on a shared device to the audit log.
func (svc *Service) RecordSwitch(ctx context.Context, to *User, from, sourceIP, userAgent string) {
	detail := "from nobody signed in"
	if from != "" {
		detail = "from " + from
	}
	_ = svc.audit.Write(ctx, audit.Event{
		ActorUserID: &to.ID, ActorLabel: to.Username,
		Action: audit.ActionPersonSwitched, SourceIP: sourceIP, UserAgent: userAgent, Detail: detail,
	})
}
