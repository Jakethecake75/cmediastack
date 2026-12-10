package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jakethecake75/cmediastack/internal/authz"
	"github.com/jakethecake75/cmediastack/internal/identity"
)

// ADR-0087: several people signed in on one device.

func (c *client) put(path string, b any) response { return c.do(http.MethodPut, path, b) }

// person makes an account that can act, signed in on a client of its own.
func (r *rig) person(admin *client, name string) (*client, int64) {
	r.t.Helper()
	code, _ := r.issueInvite(admin, authz.RoleUser, true)
	c := r.redeemAndEnroll(code, name, "passphrase-of-"+name)
	return c, int64(c.get("/api/v1/me").Body["id"].(float64))
}

// signInOn puts other's session on the device, as signing in there would.
func signInOn(device, other *client) {
	device.cookies[identity.SessionCookieName] = other.cookies[identity.SessionCookieName]
}

// people is the device's list: "name" for each, "name*" for the one in use.
func people(t *testing.T, device *client) string {
	t.Helper()
	res := device.get("/api/v1/auth/people")
	if res.Code != http.StatusOK {
		t.Fatalf("people: %d %s", res.Code, res.Raw)
	}
	var out []string
	for _, p := range res.Body["people"].([]any) {
		m := p.(map[string]any)
		s := m["username"].(string)
		if m["current"] == true {
			s += "*"
		}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

func (r *rig) revoked(t *testing.T, sessionCookie string) bool {
	t.Helper()
	id, _, _ := strings.Cut(sessionCookie, ".")
	var at *string
	if err := r.database.QueryRowContext(t.Context(),
		`SELECT revoked_at FROM session WHERE id = ?`, id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at != nil
}

// Only somebody signed in on the device can be chosen: not another account,
// not one signed in elsewhere, and not one named in a forged cms_held.
func TestASwitchReachesOnlySomebodyHeldOnTheDevice(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	tv, ann := r.person(admin, "ann")
	bobC, _ := r.person(admin, "bob")
	carlC, carl := r.person(admin, "carl")

	if res := tv.post("/api/v1/auth/hold", nil); res.Code != http.StatusOK || res.Body["held"] != true {
		t.Fatalf("hold: %d %s", res.Code, res.Raw)
	}
	signInOn(tv, bobC)
	if got := people(t, tv); got != "bob*,ann" {
		t.Fatalf("the device lists %q, want bob*,ann", got)
	}

	adminID := int64(admin.get("/api/v1/me").Body["id"].(float64))
	for _, id := range []int64{carl, adminID} {
		if res := tv.post("/api/v1/auth/switch", map[string]any{"user_id": id}); res.Code != http.StatusNotFound {
			t.Errorf("switched to %d, who never signed in here: %d %s", id, res.Code, res.Raw)
		}
	}
	id, _, _ := strings.Cut(carlC.cookies[identity.SessionCookieName], ".")
	tv.cookies[heldCookieName] += "~" + id + ".forged-secret"
	if res := tv.post("/api/v1/auth/switch", map[string]any{"user_id": carl}); res.Code != http.StatusNotFound {
		t.Errorf("a forged held cookie reached carl: %d %s", res.Code, res.Raw)
	}

	if res := tv.post("/api/v1/auth/switch", map[string]any{"user_id": ann}); res.Code != http.StatusOK {
		t.Fatalf("switch to ann: %d %s", res.Code, res.Raw)
	}
	if me := tv.get("/api/v1/me"); me.Body["username"] != "ann" {
		t.Errorf("after the switch the device is %v", me.Body["username"])
	}
	if got := people(t, tv); got != "ann*,bob" {
		t.Errorf("after the switch the device lists %q, want ann*,bob", got)
	}
}

// A wrong PIN says how many tries are left; a right one starts the count
// again; the fifth wrong one in a row ends the held session and drops it.
func TestFiveWrongPINsRemoveAPersonFromTheDevice(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	tv, ann := r.person(admin, "ann")
	bobC, bob := r.person(admin, "bob")
	if res := tv.put("/api/v1/me/pin", map[string]any{"password": "passphrase-of-ann", "pin": "2468"}); res.Code != http.StatusOK {
		t.Fatalf("set PIN: %d %s", res.Code, res.Raw)
	}
	annSession := tv.cookies[identity.SessionCookieName]
	tv.post("/api/v1/auth/hold", nil)
	signInOn(tv, bobC)

	wrong := func(left string) {
		t.Helper()
		res := tv.post("/api/v1/auth/switch", map[string]any{"user_id": ann, "pin": "1111"})
		if res.Code != http.StatusForbidden || !strings.Contains(res.Raw, left) {
			t.Fatalf("a wrong PIN: %d %s, want 403 %q", res.Code, res.Raw, left)
		}
	}
	for _, left := range []string{"4 tries", "3 tries", "2 tries", "1 try"} {
		wrong(left)
	}
	if res := tv.post("/api/v1/auth/switch", map[string]any{"user_id": ann, "pin": "2468"}); res.Code != http.StatusOK {
		t.Fatalf("the right PIN: %d %s", res.Code, res.Raw)
	}
	tv.post("/api/v1/auth/switch", map[string]any{"user_id": bob}) // bob has no PIN

	// The right PIN started the count again: four more are not the last.
	for _, left := range []string{"4 tries", "3 tries", "2 tries", "1 try"} {
		wrong(left)
	}
	res := tv.post("/api/v1/auth/switch", map[string]any{"user_id": ann, "pin": "1111"})
	if res.Code != http.StatusForbidden || !strings.Contains(res.Raw, "removed from this device") {
		t.Fatalf("the fifth wrong PIN: %d %s", res.Code, res.Raw)
	}
	if got := people(t, tv); got != "bob*" {
		t.Errorf("after five wrong PINs the device lists %q, want bob*", got)
	}
	if !r.revoked(t, annSession) {
		t.Error("ann's held session was dropped but not ended")
	}
}

// An administrator with no PIN is ended rather than held, whether somebody
// is added or the device switches away; with a PIN they are held; one whose
// PIN was cleared while held is refused and dropped.
func TestAnAdministratorWithoutAPINIsNotHeld(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	bobC, bob := r.person(admin, "bob")
	adminSession := admin.cookies[identity.SessionCookieName]

	if res := admin.post("/api/v1/auth/hold", nil); res.Code != http.StatusOK || res.Body["held"] != false {
		t.Fatalf("hold of an administrator without a PIN: %d %s", res.Code, res.Raw)
	}
	if !r.revoked(t, adminSession) {
		t.Error("the administrator's session survived being added past")
	}

	signIn := func(c *client) {
		t.Helper()
		r.clk.advance(31 * time.Second) // a code is used once
		c.visitPage("/login")
		c.post("/api/v1/auth/login", map[string]any{"username": "jacob", "password": "correct-horse-battery"})
		if res := c.post("/api/v1/auth/login/mfa", map[string]any{"code": r.mustCode(r.adminSecret)}); res.Code != http.StatusOK {
			t.Fatalf("admin sign-in: %d %s", res.Code, res.Raw)
		}
	}

	tv := r.client()
	signInOn(tv, bobC)
	tv.cookies[CSRFCookieName] = bobC.cookies[CSRFCookieName]
	tv.post("/api/v1/auth/hold", nil)
	signIn(tv)
	adminSession = tv.cookies[identity.SessionCookieName]
	if res := tv.post("/api/v1/auth/switch", map[string]any{"user_id": bob}); res.Code != http.StatusOK {
		t.Fatalf("switch to bob: %d %s", res.Code, res.Raw)
	}
	if got := people(t, tv); got != "bob*" || !r.revoked(t, adminSession) {
		t.Errorf("switching away from an administrator without a PIN: lists %q, ended %v", got, r.revoked(t, adminSession))
	}

	// With a PIN the administrator is held.
	tv.post("/api/v1/auth/hold", nil)
	signIn(tv)
	if res := tv.put("/api/v1/me/pin", map[string]any{"password": "correct-horse-battery", "pin": "9753"}); res.Code != http.StatusOK {
		t.Fatalf("admin PIN: %d %s", res.Code, res.Raw)
	}
	adminID := int64(tv.get("/api/v1/me").Body["id"].(float64))
	tv.post("/api/v1/auth/switch", map[string]any{"user_id": bob})
	if got := people(t, tv); got != "bob*,jacob" {
		t.Fatalf("an administrator with a PIN: lists %q, want bob*,jacob", got)
	}

	// Cleared while held: refused and dropped.
	if _, err := r.database.ExecContext(t.Context(), `UPDATE app_user SET pin_hash = NULL WHERE id = ?`, adminID); err != nil {
		t.Fatal(err)
	}
	if res := tv.post("/api/v1/auth/switch", map[string]any{"user_id": adminID}); res.Code != http.StatusForbidden {
		t.Errorf("a held administrator without a PIN was chosen: %d %s", res.Code, res.Raw)
	}
	if got := people(t, tv); got != "bob*" {
		t.Errorf("the refused administrator is still listed: %q", got)
	}
}

// Suspension ends every session, held ones included: they leave the list.
func TestSuspendingAnAccountEndsItsHeldSessions(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	tv, ann := r.person(admin, "ann")
	bobC, _ := r.person(admin, "bob")
	tv.post("/api/v1/auth/hold", nil)
	signInOn(tv, bobC)

	if res := admin.post("/api/v1/admin/users/"+itoa(int(ann))+"/suspend", map[string]any{"reason": "testing"}); res.Code != http.StatusOK {
		t.Fatalf("suspend: %d %s", res.Code, res.Raw)
	}
	if got := people(t, tv); got != "bob*" {
		t.Errorf("a suspended account is still listed: %q", got)
	}
	if res := tv.post("/api/v1/auth/switch", map[string]any{"user_id": ann}); res.Code != http.StatusNotFound {
		t.Errorf("a suspended account was chosen: %d %s", res.Code, res.Raw)
	}
}

// A PIN needs the password, is 4 to 8 digits, is kept as a hash, and is never
// sent back.
func TestSettingAPINNeedsThePassword(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	ann, id := r.person(admin, "ann")

	if res := ann.put("/api/v1/me/pin", map[string]any{"password": "not-it", "pin": "2468"}); res.Code != http.StatusForbidden {
		t.Errorf("a wrong password set a PIN: %d %s", res.Code, res.Raw)
	}
	for _, pin := range []string{"123", "123456789", "12a4", " 1234"} {
		if res := ann.put("/api/v1/me/pin", map[string]any{"password": "passphrase-of-ann", "pin": pin}); res.Code != http.StatusBadRequest {
			t.Errorf("PIN %q was accepted: %d", pin, res.Code)
		}
	}
	if ann.get("/api/v1/me").Body["pin"] != false {
		t.Fatal("a refused PIN was kept")
	}
	res := ann.put("/api/v1/me/pin", map[string]any{"password": "passphrase-of-ann", "pin": "24680"})
	if res.Code != http.StatusOK || strings.Contains(res.Raw, "24680") {
		t.Fatalf("set: %d %s", res.Code, res.Raw)
	}
	var hash string
	if err := r.database.QueryRowContext(t.Context(), `SELECT pin_hash FROM app_user WHERE id = ?`, id).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Errorf("the PIN is kept as %q", hash)
	}
	if me := ann.get("/api/v1/me"); me.Body["pin"] != true || strings.Contains(me.Raw, hash) {
		t.Errorf("me after setting: %s", me.Raw)
	}
	if res := ann.put("/api/v1/me/pin", map[string]any{"password": "passphrase-of-ann", "pin": ""}); res.Code != http.StatusOK || ann.get("/api/v1/me").Body["pin"] != false {
		t.Errorf("clearing: %d %s", res.Code, res.Raw)
	}
}
