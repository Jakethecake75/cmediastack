package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jakethecake75/cmediastack/internal/authz"
	"github.com/jakethecake75/cmediastack/internal/metadata"
)

// ADR-0069: Home's Continue watching is the account's own places, under its
// library scope.
func TestContinueWatchingListsMyPlacesAndOnlyWhatICanSee(t *testing.T) {
	w := newScopeWorld(t)
	for _, f := range []int64{w.shownFile, w.hiddenFile} {
		res := w.admin.do(http.MethodPut, "/api/v1/files/"+strconv.FormatInt(f, 10)+"/position",
			map[string]any{"position_ms": 600000, "duration_ms": 6000000})
		if res.Code != http.StatusOK {
			t.Fatalf("saving a place: %d %s", res.Code, res.Raw)
		}
	}
	res := w.admin.get("/api/v1/me/continue")
	items, _ := res.Body["items"].([]any)
	if res.Code != http.StatusOK || len(items) != 2 {
		t.Fatalf("admin's continue watching: %d %s", res.Code, res.Raw)
	}
	first := items[0].(map[string]any)
	if first["file_id"] == nil || first["item_id"] == nil || first["title"] == "" || first["position_ms"] != float64(600000) ||
		first["duration_ms"] != float64(6000000) {
		t.Errorf("an entry lacks what it is: %v", first)
	}
	for _, it := range items { // both titles here are identified, so both have artwork
		if m := it.(map[string]any); m["poster"] == nil {
			t.Errorf("an identified title has no poster: %v", m)
		}
	}

	// The kid's own place in a file it may see is offered; the admin's are not.
	if res := w.kid.do(http.MethodPut, "/api/v1/files/"+strconv.FormatInt(w.shownFile, 10)+"/position",
		map[string]any{"position_ms": 60000, "duration_ms": 6000000}); res.Code != http.StatusOK {
		t.Fatalf("kid saving a place: %d %s", res.Code, res.Raw)
	}
	res = w.kid.get("/api/v1/me/continue")
	kidItems, _ := res.Body["items"].([]any)
	if len(kidItems) != 1 || kidItems[0].(map[string]any)["position_ms"] != float64(60000) {
		t.Errorf("kid's continue watching = %s, want only its own place", res.Raw)
	}
}

// ADR-0069: an account that may only request can search the provider to
// request — and still may not use the library editor's search.
func TestARequesterSearchesToRequest(t *testing.T) {
	r := newRig(t)
	f := &fakeMetadata{matches: []metadata.Match{{ProviderID: 438631, Kind: metadata.KindMovie, Title: "Dune", Year: 2021}}}
	r.withMetadata(f)
	admin := r.bootstrapAdmin()
	code, _ := r.issueInvite(admin, authz.RoleUser, true)
	user := r.redeemAndEnroll(code, "sam", "user-passphrase-1")

	res := user.get("/api/v1/requests/search?kind=movie&title=dune")
	matches, _ := res.Body["matches"].([]any)
	if res.Code != http.StatusOK || len(matches) != 1 {
		t.Fatalf("a requester's search: %d %s", res.Code, res.Raw)
	}
	if res := user.get("/api/v1/metadata/search?kind=movie&title=dune"); res.Code == http.StatusOK {
		t.Errorf("a requester used the library editor's search: %d", res.Code)
	}
}

// ADR-0089: with ?item= the list is one title's, under the same scope; and the
// player is told where the credits begin and which episode follows.
func TestATitlesPlacesAndTheNextEpisode(t *testing.T) {
	w := newScopeWorld(t)
	now := w.r.clk.now().UTC()
	stamp := now.Format(time.RFC3339Nano)
	var files []int64
	for n := 1; n <= 2; n++ {
		rel := "Bluey/Bluey S01E0" + strconv.Itoa(n) + ".mkv"
		full := filepath.Join(w.dirs[w.kidsTV], rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(full, now, now); err != nil {
			t.Fatal(err)
		}
		res, err := w.r.database.ExecContext(t.Context(), `
			INSERT INTO media_file (item_id, root_folder_id, relative_path, size_bytes, quality, imported_at, season, episode)
			VALUES (?, ?, ?, 1, 'WEBDL-1080p', ?, 1, ?)`, w.shownSeries, w.kidsTV, rel, stamp, n)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		files = append(files, id)
		if _, err := w.r.database.ExecContext(t.Context(), `
			INSERT INTO media_probe (media_file_id, size_bytes, mod_time, probed_at, container, duration_ms, credits_ms)
			VALUES (?, 1, ?, ?, 'matroska', 1200000, 1100000)`, id, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}

	res := w.kid.get("/api/v1/files/" + uid(files[0]) + "/playback")
	next, _ := res.Body["next"].(map[string]any)
	if res.Code != http.StatusOK || res.Body["credits_ms"] != float64(1100000) ||
		next["file_id"] != float64(files[1]) || next["series"] != "Bluey" || next["episode"] != float64(2) {
		t.Fatalf("the first episode's playback: %d %s", res.Code, res.Raw)
	}
	if res := w.kid.get("/api/v1/files/" + uid(files[1]) + "/playback"); res.Code != http.StatusOK || res.Body["next"] != nil {
		t.Errorf("the last episode's playback: %d %s", res.Code, res.Raw)
	}

	// Into the first's credits: the second is what to watch.
	if res := w.kid.do(http.MethodPut, "/api/v1/files/"+uid(files[0])+"/position",
		map[string]any{"position_ms": 1110000, "duration_ms": 1200000}); res.Code != http.StatusOK || res.Body["finished"] != true {
		t.Fatalf("saving a place: %d %s", res.Code, res.Raw)
	}
	for path, want := range map[string]int{
		"/api/v1/me/continue":                            1,
		"/api/v1/me/continue?item=" + uid(w.shownSeries): 1,
		"/api/v1/me/continue?item=" + uid(w.shown):       0,
	} {
		res := w.kid.get(path)
		items, _ := res.Body["items"].([]any)
		if res.Code != http.StatusOK || len(items) != want {
			t.Errorf("%s: %d %s, want %d", path, res.Code, res.Raw, want)
			continue
		}
		if want == 1 {
			if it := items[0].(map[string]any); it["file_id"] != float64(files[1]) || it["up_next"] != true {
				t.Errorf("%s offers %v, want the second episode, up next", path, it)
			}
		}
	}
	for _, bad := range []string{"x", "0", "-1"} {
		if res := w.kid.get("/api/v1/me/continue?item=" + bad); res.Code != http.StatusBadRequest {
			t.Errorf("item=%s: %d, want 400", bad, res.Code)
		}
	}
}
