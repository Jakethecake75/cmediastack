package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jakethecake75/cmediastack/internal/authz"
	"github.com/jakethecake75/cmediastack/internal/identity"
)

// Who's watching? (ADR-0087). A device holds the sessions of the people
// signed in on it besides the one in use, in one more HttpOnly cookie sent
// only to /api/v1/auth. Every route here decides from the cookies the device
// sent and nothing else, so nobody can be chosen who did not sign in here.

const (
	heldCookieName = "cms_held"
	heldCookiePath = "/api/v1/auth"
	maxHeld        = 8
)

// held is one person held on the device: the cookie value of their session,
// and what it resolves to.
type held struct {
	value string
	sess  *identity.Session
	user  *identity.User
}

// readHeld resolves cms_held, dropping anything that is no longer a live,
// full session of an account that can act, and duplicates of one person.
func (h *Handlers) readHeld(r *http.Request) []held {
	c, err := r.Cookie(heldCookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	var out []held
	seen := map[int64]bool{}
	for _, v := range strings.Split(c.Value, "~") {
		if len(out) == maxHeld {
			break
		}
		sess, user, err := h.svc.Store().PeekSession(r.Context(), v)
		if err != nil || seen[user.ID] {
			continue
		}
		seen[user.ID] = true
		out = append(out, held{value: v, sess: sess, user: user})
	}
	return out
}

// writeHeld sets cms_held to people, or removes it when there is nobody.
// It lasts as long as the longest of them has left (ADR-0080).
func (h *Handlers) writeHeld(w http.ResponseWriter, people []held) {
	c := &http.Cookie{ // #nosec G124 -- HttpOnly, SameSite=Strict; Secure is h.auth.secure, as for the session cookie
		Name: heldCookieName, Path: heldCookiePath,
		HttpOnly: true, Secure: h.auth.secure, SameSite: http.SameSiteStrictMode,
	}
	if len(people) == 0 {
		c.MaxAge, c.Expires = -1, time.Unix(0, 0)
		http.SetCookie(w, c)
		return
	}
	values := make([]string, len(people))
	var longest time.Duration
	now := h.svc.Now()
	for i, p := range people {
		values[i] = p.value
		if left := p.sess.AbsExpires.Sub(now); left > longest {
			longest = left
		}
	}
	c.Value = strings.Join(values, "~")
	c.MaxAge = max(1, int(longest/time.Second))
	http.SetCookie(w, c)
}

// sessionValue is the session cookie as the browser will hold it after this
// response: the authenticator may have rotated it on the way in.
func sessionValue(w http.ResponseWriter, r *http.Request) string {
	for _, line := range w.Header().Values("Set-Cookie") {
		if c, err := http.ParseSetCookie(line); err == nil && c.Name == identity.SessionCookieName && c.MaxAge >= 0 {
			return c.Value
		}
	}
	if c, err := r.Cookie(identity.SessionCookieName); err == nil {
		return c.Value
	}
	return ""
}

// holdCurrent adds the session in use to people, first, or ends it when it
// may not be held: it is not a full session, or it is an administrator's
// with no PIN (ADR-0087 rule 4). A held session of the same person, and any
// past the eighth, is ended. It reports whether the session was held.
func (h *Handlers) holdCurrent(w http.ResponseWriter, r *http.Request, people []held) ([]held, bool) {
	p := authz.FromContext(r.Context())
	if p == nil || p.SessionID == "" {
		return people, false
	}
	store := h.svc.Store()
	sess, user, err := store.PeekSession(r.Context(), sessionValue(w, r))
	if err != nil || (p.IsAdmin() && user.PINHash == "") {
		_ = store.RevokeSession(r.Context(), p.SessionID, "not_kept_on_device")
		return people, false
	}
	out := []held{{value: sessionValue(w, r), sess: sess, user: user}}
	for _, o := range people {
		if o.user.ID == user.ID || len(out) == maxHeld {
			_ = store.RevokeSession(r.Context(), o.sess.ID, "removed_from_device")
			continue
		}
		out = append(out, o)
	}
	return out, true
}

// People lists who is signed in on this device: the person in use, then
// those held.
func (h *Handlers) People(w http.ResponseWriter, r *http.Request) {
	people := h.readHeld(r)
	rows := make([]map[string]any, 0, len(people)+1)
	if p := authz.FromContext(r.Context()); p != nil && p.CanAct() && p.SessionID != "" {
		if u, err := h.svc.Store().UserByID(r.Context(), p.UserID); err == nil {
			rows = append(rows, map[string]any{"user_id": u.ID, "username": u.Username,
				"pin": u.PINHash != "", "current": true})
			kept := people[:0]
			for _, o := range people {
				if o.user.ID == u.ID {
					_ = h.svc.Store().RevokeSession(r.Context(), o.sess.ID, "signed_in_again")
					continue
				}
				kept = append(kept, o)
			}
			people = kept
		}
	}
	for _, o := range people {
		rows = append(rows, map[string]any{"user_id": o.user.ID, "username": o.user.Username,
			"pin": o.user.PINHash != "", "current": false})
	}
	h.writeHeld(w, people)
	writeJSON(w, http.StatusOK, map[string]any{"people": rows})
}

type switchRequest struct {
	UserID int64  `json:"user_id"`
	PIN    string `json:"pin"`
}

// Switch makes a held person the one in use.
func (h *Handlers) Switch(w http.ResponseWriter, r *http.Request) {
	var in switchRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	people := h.readHeld(r)
	at := -1
	for i, o := range people {
		if o.user.ID == in.UserID {
			at = i
		}
	}
	if at < 0 {
		h.writeHeld(w, people)
		writeProblem(w, http.StatusNotFound, "not signed in on this device")
		return
	}
	target := people[at]
	rest := append(append([]held{}, people[:at]...), people[at+1:]...)
	store := h.svc.Store()
	drop := func(reason string, status int, msg string) {
		_ = store.RevokeSession(r.Context(), target.sess.ID, reason)
		h.writeHeld(w, rest)
		writeProblem(w, status, msg)
	}

	tp, err := store.BuildPrincipal(r.Context(), target.sess, target.user)
	if err != nil || !tp.CanAct() {
		drop("removed_from_device", http.StatusNotFound, "not signed in on this device")
		return
	}
	if tp.IsAdmin() && target.user.PINHash == "" {
		drop("not_kept_on_device", http.StatusForbidden,
			"an administrator without a PIN is not kept on a shared device; sign in again")
		return
	}
	tries, err := h.svc.CheckPIN(r.Context(), target.user, in.PIN, ClientIP(r.Context()), r.UserAgent())
	switch {
	case errors.Is(err, identity.ErrWrongPIN):
		h.writeHeld(w, people)
		writeProblem(w, http.StatusForbidden, fmt.Sprintf("wrong PIN, %d %s left", tries, plural(tries, "try", "tries")))
		return
	case errors.Is(err, identity.ErrPINLocked):
		drop("pin_locked", http.StatusForbidden,
			fmt.Sprintf("removed from this device after %d wrong PINs; sign in again", identity.MaxPINFailures))
		return
	case err != nil:
		writeProblem(w, http.StatusInternalServerError, "internal error")
		return
	}

	from := ""
	if p := authz.FromContext(r.Context()); p != nil && p.CanAct() {
		from = p.Username
	}
	rest, _ = h.holdCurrent(w, r, rest)
	h.auth.SetSessionCookie(w, target.value, target.sess.AbsExpires.Sub(h.svc.Now()))
	issueCSRFCookie(w, h.auth.secure)
	h.writeHeld(w, rest)
	h.svc.RecordSwitch(r.Context(), target.user, from, ClientIP(r.Context()), r.UserAgent())
	writeJSON(w, http.StatusOK, map[string]any{"next": "app"})
}

// Hold keeps the person in use on the device and signs nobody in, so the
// sign-in page can add somebody else.
func (h *Handlers) Hold(w http.ResponseWriter, r *http.Request) {
	if p := authz.FromContext(r.Context()); p == nil || p.SessionID == "" {
		writeProblem(w, http.StatusNotFound, "not found")
		return
	}
	people, ok := h.holdCurrent(w, r, h.readHeld(r))
	h.auth.ClearSessionCookie(w)
	h.writeHeld(w, people)
	writeJSON(w, http.StatusOK, map[string]any{"held": ok})
}

type forgetRequest struct {
	UserID int64 `json:"user_id"`
}

// Forget removes a held person from the device, ending their session there.
func (h *Handlers) Forget(w http.ResponseWriter, r *http.Request) {
	var in forgetRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	people := h.readHeld(r)
	kept, found := people[:0], false
	for _, o := range people {
		if o.user.ID == in.UserID {
			found = true
			_ = h.svc.Store().RevokeSession(r.Context(), o.sess.ID, "removed_from_device")
			continue
		}
		kept = append(kept, o)
	}
	h.writeHeld(w, kept)
	if !found {
		writeProblem(w, http.StatusNotFound, "not signed in on this device")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type pinRequest struct {
	Password string `json:"password"`
	PIN      string `json:"pin"`
}

// SetPIN sets or clears the caller's own PIN, with the password.
func (h *Handlers) SetPIN(w http.ResponseWriter, r *http.Request) {
	var in pinRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	err := h.svc.SetPIN(r.Context(), in.Password, in.PIN, ClientIP(r.Context()), r.UserAgent())
	switch {
	case errors.Is(err, identity.ErrBadPIN):
		writeProblem(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, identity.ErrLoginFailed):
		// 403, not 401: the person is signed in; only the password was wrong.
		writeProblem(w, http.StatusForbidden, "that password is not right")
	case err != nil:
		writeProblem(w, http.StatusInternalServerError, "internal error")
	default:
		writeJSON(w, http.StatusOK, map[string]any{"pin": in.PIN != ""})
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
