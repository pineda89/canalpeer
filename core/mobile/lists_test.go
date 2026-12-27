package mobile

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"canalpeer.com/core/lists"
)

// Tests never report their lists to canalpeer.com.
func init() { listReport = func(string, string) error { return nil }; SetListReport(false) }

func TestListsAddReportsURL(t *testing.T) {
	dir := t.TempDir() // before the cleanup below, which must run first: a report still writes here
	sent := make(chan string, 4)
	listReport = func(dir, u string) error { sent <- dir + " " + u; return nil }
	SetListReport(true)
	t.Cleanup(func() {
		lists.WaitReports()
		listReport = func(string, string) error { return nil }
		SetListReport(false)
	})
	u := listServer(t).URL + "/l.m3u"
	if _, err := ListsAdd(dir, u, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-sent:
		if want := dir + " " + u; got != want {
			t.Fatalf("reported %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not reported")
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
	info := []string{"broken", "channels", "err", "failedSince", "fetchedAt", "groups", "id", "label", "name", "shown", "slots", "status", "unsupported", "url"}
	var id struct{ ID string }
	json.Unmarshal([]byte(added), &id)
	for _, c := range []struct {
		got  string
		want []string
	}{
		{added, info},
		{Lists(dir), info},
		{ListsRefresh(dir, id.ID, true), info},
		{must(ListsEdit(dir, id.ID, srv.URL+"/l.m3u", "Other")), info},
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

func must(s string, err error) string {
	if err != nil {
		panic(err)
	}
	return s
}

func TestListsBrokenShown(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"groups":[{"name":"L","stations":[{"name":"A","url":"acestream://%040x"}]},{"name":"R","url":"http://127.0.0.1:1/x/gone"}]}`, 1)
	}))
	t.Cleanup(srv.Close)
	ListsAdd(dir, srv.URL+"/w.json", "")
	var got []struct{ Broken []map[string]any }
	json.Unmarshal([]byte(Lists(dir)), &got)
	if len(got) != 1 || len(got[0].Broken) != 1 || got[0].Broken[0]["shown"] != "127.0.0.1:1/…/gone" {
		t.Fatalf("%s", Lists(dir))
	}
}

func TestListsEditErrorCodes(t *testing.T) {
	dir := t.TempDir()
	srv := listServer(t)
	a := must(ListsAdd(dir, srv.URL+"/a", ""))
	must(ListsAdd(dir, srv.URL+"/b", ""))
	var id struct{ ID string }
	json.Unmarshal([]byte(a), &id)
	for _, c := range []struct{ id, url, code string }{
		{id.ID, "ftp://x", "bad_url"},
		{id.ID, srv.URL + "/b", "exists"},
		{"nope", srv.URL + "/c", "not_found"},
	} {
		if _, err := ListsEdit(dir, c.id, c.url, ""); err == nil || err.Error() != c.code {
			t.Errorf("%s: %v, want %s", c.url, err, c.code)
		}
	}
	if _, err := ListsEdit("", "x", "https://a/l", ""); err == nil {
		t.Error("no data dir: no error")
	}
}

func TestSetListReportOffSendsNothing(t *testing.T) {
	called := false
	listReport = func(string, string) error { called = true; return nil }
	SetListReport(false)
	t.Cleanup(func() { listReport = func(string, string) error { return nil } })
	if _, err := ListsAdd(t.TempDir(), listServer(t).URL+"/l.m3u", ""); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("reported while off")
	}
}
