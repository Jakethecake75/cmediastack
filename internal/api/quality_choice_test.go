package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jakethecake75/cmediastack/internal/authz"
)

// ADR-0084: the quality a title is fetched in is chosen when it is asked for
// or added, starting on the default.

// itemProfile is the profile the only library item names, 0 for the default.
func (r *rig) itemProfile(t *testing.T) int64 {
	t.Helper()
	var id int64
	if err := r.database.QueryRowContext(t.Context(),
		`SELECT COALESCE(quality_profile_id, 0) FROM media_item`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (r *rig) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := r.database.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestARequestersQualityChoicesAreNamesAndTheDefault(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	code, _ := r.issueInvite(admin, authz.RoleUser, true)
	sam := r.redeemAndEnroll(code, "sam", "regular-passphrase-1")

	res := sam.get("/api/v1/requests/quality-profiles")
	if res.Code != http.StatusOK {
		t.Fatalf("choices: %d %s", res.Code, res.Raw)
	}
	if hd := profileID(t, admin, "HD-1080p"); res.Body["default_id"] != float64(hd) {
		t.Errorf("default_id %v, want HD-1080p's %d", res.Body["default_id"], hd)
	}
	choices, _ := res.Body["profiles"].([]any)
	if len(choices) != 4 {
		t.Fatalf("%d choices: %s", len(choices), res.Raw)
	}
	for _, c := range choices {
		m := c.(map[string]any)
		if len(m) != 2 || m["id"] == nil || m["name"] == nil {
			t.Errorf("a choice is more than an id and a name: %v", m)
		}
	}
}

func TestARequestsQualityIsTheTitlesBeforeItIsSearchedFor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		choose string
	}{{"chosen", "Ultra-HD"}, {"not chosen", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			admin := r.bootstrapAdmin()
			atSearch := int64(-1)
			r.filmReadyWith(t, func(string) bool { atSearch = r.itemProfile(t); return true })
			code, _ := r.issueInvite(admin, authz.RoleUser, true)
			sam := r.redeemAndEnroll(code, "sam", "regular-passphrase-1")

			body := map[string]any{"kind": "movie", "title": "Dune", "year": 2021, "tmdb_id": 438631}
			var want int64
			if tc.choose != "" {
				want = profileID(t, admin, tc.choose)
				body["profile_id"] = want
			}
			id := requestID(t, sam.post("/api/v1/requests", body))

			// Whoever approves it sees what was asked for.
			row := requestRow(t, admin.get("/api/v1/requests"), "Dune")
			if got, _ := row["quality_profile"].(string); got != tc.choose {
				t.Errorf("the approver sees quality %q, want %q", got, tc.choose)
			}
			if res := admin.post("/api/v1/requests/"+id+"/approve", nil); res.Code != http.StatusOK {
				t.Fatalf("approve: %d %s", res.Code, res.Raw)
			}
			if atSearch != want {
				t.Errorf("when the search started the film's profile was %d, want %d", atSearch, want)
			}
		})
	}
}

func TestARequestDoesNotChangeTheQualityOfATitleAlreadyThere(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	r.filmReady(t)
	if res := admin.post("/api/v1/media", map[string]any{"kind": "movie", "tmdb_id": 438631}); res.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", res.Code, res.Raw)
	}
	code, _ := r.issueInvite(admin, authz.RoleUser, true)
	sam := r.redeemAndEnroll(code, "sam", "regular-passphrase-1")
	id := requestID(t, sam.post("/api/v1/requests", map[string]any{"kind": "movie", "title": "Dune",
		"year": 2021, "tmdb_id": 438631, "profile_id": profileID(t, admin, "Ultra-HD")}))
	res := admin.post("/api/v1/requests/"+id+"/approve", nil)
	if msg, _ := res.Body["message"].(string); res.Code != http.StatusOK ||
		!strings.Contains(msg, "Its quality was left as it is") {
		t.Errorf("approve: %d %s", res.Code, res.Raw)
	}
	if got := r.itemProfile(t); got != 0 {
		t.Errorf("a request changed the title's profile to %d", got)
	}
}

func TestJoiningARequestKeepsItsQuality(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	uhd, hd720 := profileID(t, admin, "Ultra-HD"), profileID(t, admin, "HD-720p")
	code, _ := r.issueInvite(admin, authz.RoleUser, true)
	sam := r.redeemAndEnroll(code, "sam", "regular-passphrase-1")
	code, _ = r.issueInvite(admin, authz.RoleUser, true)
	kim := r.redeemAndEnroll(code, "kim", "regular-passphrase-2")

	ask := map[string]any{"kind": "movie", "title": "Dune", "year": 2021, "profile_id": uhd}
	requestID(t, sam.post("/api/v1/requests", ask))
	ask["profile_id"] = hd720
	res := kim.post("/api/v1/requests", ask)
	msg, _ := res.Body["message"].(string)
	if res.Code != http.StatusOK || res.Body["quality_profile"] != "Ultra-HD" ||
		!strings.Contains(msg, "keeps the quality it was first asked for in") {
		t.Errorf("joining: %d %s", res.Code, res.Raw)
	}
}

func TestAQualityThatCannotBeUsedIsRefused(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	r.filmReady(t)
	for _, id := range []int{999, -1} {
		for path, body := range map[string]map[string]any{
			"/api/v1/requests": {"kind": "movie", "title": "Dune", "year": 2021, "profile_id": id},
			"/api/v1/media":    {"kind": "movie", "tmdb_id": 438631, "profile_id": id},
		} {
			if res := admin.post(path, body); res.Code != http.StatusBadRequest ||
				!strings.Contains(res.Raw, "quality profile") {
				t.Errorf("%s with profile %d: %d %s", path, id, res.Code, res.Raw)
			}
		}
	}
	// Music and books are not judged by a profile, so one is refused, not ignored.
	for _, kind := range []string{"artist", "book"} {
		if res := admin.post("/api/v1/media", map[string]any{"kind": kind, "profile_id": 1}); res.Code != http.StatusBadRequest ||
			!strings.Contains(res.Raw, "quality profile") {
			t.Errorf("a profile for a %s: %d %s", kind, res.Code, res.Raw)
		}
	}
	if items, reqs := r.count(t, "media_item"), r.count(t, "media_request"); items != 0 || reqs != 0 {
		t.Errorf("a refusal left %d item(s) and %d request(s)", items, reqs)
	}
}

func TestATitleIsAddedInTheQualityChosen(t *testing.T) {
	r := newRig(t)
	admin := r.bootstrapAdmin()
	atSearch := int64(-1)
	r.filmReadyWith(t, func(string) bool { atSearch = r.itemProfile(t); return true })
	uhd := profileID(t, admin, "Ultra-HD")
	res := admin.post("/api/v1/media", map[string]any{"kind": "movie", "tmdb_id": 438631, "profile_id": uhd})
	if res.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", res.Code, res.Raw)
	}
	if got := res.Body["item"].(map[string]any)["quality_profile_id"]; got != float64(uhd) || atSearch != uhd {
		t.Errorf("answered %v, and %d when the search started; want %d", got, atSearch, uhd)
	}
}
