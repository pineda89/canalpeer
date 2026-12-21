package mobile

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// Tests never report their lists to canalpeer.com.
func init() { listReport = func(string, string) {} }

func TestListsAddReportsURL(t *testing.T) {
	var got []string
	listReport = func(dir, u string) { got = append(got, dir+" "+u) }
	t.Cleanup(func() { listReport = func(string, string) {} })
	dir := t.TempDir()
	u := listServer(t).URL + "/l.m3u"
	if _, err := ListsAdd(dir, u, ""); err != nil {
		t.Fatal(err)
	}
	if want := []string{dir + " " + u}; !slices.Equal(got, want) {
		t.Fatalf("reported %q, want %q", got, want)
	}
}

func listServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1 group-title=\"G\" tvg-logo=\"l\",One\nacestream://%040x\n", 1)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func keys(t *testing.T, s string) []string {
	t.Helper()
	var arr []map[string]any
	if json.Unmarshal([]byte(s), &arr) != nil {
		var obj map[string]any
		if err := json.Unmarshal([]byte(s), &obj); err != nil {
			t.Fatalf("not JSON: %s", s)
		}
		arr = append(arr, obj)
	}
	if len(arr) == 0 {
		t.Fatalf("empty: %s", s)
	}
	var k []string
	for key := range arr[0] {
		k = append(k, key)
	}
	slices.Sort(k)
	return k
}

func TestListsJSONShapes(t *testing.T) {
	dir := t.TempDir()
	srv := listServer(t)
	added, err := ListsAdd(dir, srv.URL+"/l.m3u", "Mine")
	if err != nil {
		t.Fatal(err)
	}
	info := []string{"broken", "channels", "err", "failedSince", "fetchedAt", "id", "name", "unsupported", "url"}
	var id struct{ ID string }
	json.Unmarshal([]byte(added), &id)
	for _, c := range []struct {
		got  string
		want []string
	}{
		{added, info},
		{Lists(dir), info},
		{ListsRefresh(dir, id.ID, true), info},
		{ListGroups(dir, id.ID), []string{"count", "name"}},
		{ListChannels(dir, id.ID, "G"), []string{"id", "logo", "name"}},
		{ListSearch(dir, "one"), []string{"id", "logo", "name"}},
	} {
		if got := keys(t, c.got); !slices.Equal(got, c.want) {
			t.Errorf("%s: keys %v, want %v", c.got, got, c.want)
		}
	}
	if err := ListsRename(dir, id.ID, "B"); err != nil {
		t.Fatal(err)
	}
	if err := ListsRemove(dir, id.ID); err != nil || Lists(dir) != "[]" {
		t.Fatalf("remove: %v, %s", err, Lists(dir))
	}
}

func TestListsEmptyDataDir(t *testing.T) {
	for _, got := range []string{Lists(""), ListsRefresh("", "x", true), ListGroups("", "x"), ListChannels("", "x", ""), ListSearch("", "x"), ListGroups(t.TempDir(), "nope")} {
		if got != "[]" {
			t.Errorf("got %s", got)
		}
	}
	if _, err := ListsAdd("", "https://a/l", ""); err == nil {
		t.Error("add: no error")
	}
	if ListsRemove("", "x") == nil || ListsRename("", "x", "y") == nil {
		t.Error("remove/rename: no error")
	}
	ListsRefreshStale("")
}

func TestListsAddErrorCodes(t *testing.T) {
	dir := t.TempDir()
	srv := listServer(t)
	if _, err := ListsAdd(dir, "nope", ""); err == nil || err.Error() != "bad_url" {
		t.Fatalf("bad url: %v", err)
	}
	for i := 0; i < 20; i++ {
		if _, err := ListsAdd(dir, fmt.Sprintf("%s/%d", srv.URL, i), ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ListsAdd(dir, srv.URL+"/0", ""); err == nil || err.Error() != "exists" {
		t.Fatalf("exists: %v", err)
	}
	if _, err := ListsAdd(dir, srv.URL+"/new", ""); err == nil || err.Error() != "too_many" {
		t.Fatalf("too many: %v", err)
	}
}
