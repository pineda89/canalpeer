package lists

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// web is a fake network: a page is its text, or "ERR:<code>" to fail.
type web struct {
	mu      sync.Mutex
	pages   map[string]string
	fetched []string
}

func (w *web) fetch(_ context.Context, url string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fetched = append(w.fetched, url)
	p, ok := w.pages[url]
	if !ok {
		return "", errUnreachable
	}
	if code, ok := strings.CutPrefix(p, "ERR:"); ok {
		return "", errors.New(code)
	}
	return p, nil
}

func (w *web) set(url, page string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.pages[url] = page
}

func (w *web) took() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.fetched
	w.fetched = nil
	return out
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

var t0 = time.Unix(1_800_000_000, 0)

func cid(n int) string { return fmt.Sprintf("%040x", n) }

// m3u builds a list; each channel is "name|group|n".
func m3u(chans ...string) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for _, c := range chans {
		f := strings.Split(c, "|")
		var n int
		fmt.Sscan(f[2], &n)
		fmt.Fprintf(&b, "#EXTINF:-1 group-title=%q tvg-logo=\"logo%d\",%s\nacestream://%s\n", f[1], n, f[0], cid(n))
	}
	return b.String()
}

func newStore(t *testing.T) (*Store, *web, *clock) {
	t.Helper()
	w := &web{pages: map[string]string{}}
	c := &clock{t: t0}
	s := Open(t.TempDir())
	s.Fetch, s.Now = w.fetch, c.now
	return s, w, c
}

// reopen is a new Store on the same directory, as every mobile call makes.
func reopen(s *Store) *Store {
	n := Open(filepath.Dir(s.Dir))
	n.Fetch, n.Now, n.Report = s.Fetch, s.Now, s.Report
	return n
}

func TestAddFetchesAndStores(t *testing.T) {
	s, w, _ := newStore(t)
	w.set("https://a/l.m3u", m3u("One|G|1", "Two|G|2")+"http://nope\n")
	info, err := s.Add(context.Background(), "https://a/l.m3u", "Mine")
	if err != nil {
		t.Fatal(err)
	}
	if info.Channels != 2 || info.Unsupported != 1 || info.FetchedAt != t0.Unix() || info.Name != "Mine" || len(info.ID) != 8 || info.Err != "" {
		t.Fatalf("info = %+v", info)
	}
	if got := reopen(s).Lists(); len(got) != 1 || !reflect.DeepEqual(got[0], info) {
		t.Fatalf("Lists = %+v, want %+v", got, info)
	}
}

func TestAddRejects(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	if _, err := s.Add(ctx, "ftp://x/l", ""); err != ErrBadURL || err.Error() != "bad_url" {
		t.Fatalf("bad url: %v", err)
	}
	for i := 0; i < MaxLists; i++ {
		u := fmt.Sprintf("https://a/%d", i)
		w.set(u, m3u("C|G|1"))
		if _, err := s.Add(ctx, u, ""); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := s.Add(ctx, "https://a/0", ""); err != ErrExists || err.Error() != "exists" {
		t.Fatalf("same url: %v", err)
	}
	if _, err := s.Add(ctx, "https://a/new", ""); err != ErrTooMany || err.Error() != "too_many" {
		t.Fatalf("21st: %v", err)
	}
}

// A list of an engine on another device: the link leads back to this one.
func TestFailedLoopbackLinkSaysSo(t *testing.T) {
	s, _, _ := newStore(t)
	for _, u := range []string{"http://127.0.0.1:6878/pl.m3u", "http://LOCALHOST/l"} {
		if info, err := s.Add(context.Background(), u, ""); err != nil || info.Err != "loopback" {
			t.Fatalf("%s: %+v, %v", u, info, err)
		}
	}
}

func TestAddFirstDownloadFails(t *testing.T) {
	s, _, _ := newStore(t)
	info, err := s.Add(context.Background(), "https://down/l", "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Err != "unreachable" || info.Channels != 0 || info.FetchedAt != 0 || info.FailedSince != t0.Unix() {
		t.Fatalf("info = %+v", info)
	}
	if len(reopen(s).Lists()) != 1 {
		t.Fatal("list not kept")
	}
}

func TestRefreshFailureKeepsCopyAndDate(t *testing.T) {
	s, w, c := newStore(t)
	ctx := context.Background()
	u := "https://a/l"
	w.set(u, m3u("One|G|1"))
	info, _ := s.Add(ctx, u, "")
	w.set(u, "ERR:http_500")
	t1 := t0.Add(time.Hour)
	c.t = t1
	info, _ = s.Refresh(ctx, info.ID, true)
	if info.Channels != 1 || info.FetchedAt != t0.Unix() || info.FailedSince != t1.Unix() || info.Err != "http_500" {
		t.Fatalf("first failure: %+v", info)
	}
	if rows, _ := s.Channels(info.ID, "G"); len(rows) != 1 {
		t.Fatalf("copy lost: %v", rows)
	}
	c.t = t1.Add(time.Hour)
	if info, _ = s.Refresh(ctx, info.ID, true); info.FailedSince != t1.Unix() {
		t.Fatalf("second failure: %+v", info)
	}
	w.set(u, m3u("One|G|1"))
	if info, _ = s.Refresh(ctx, info.ID, true); info.FailedSince != 0 || info.Err != "" || info.FetchedAt != c.t.Unix() {
		t.Fatalf("success: %+v", info)
	}
}

func TestRefreshNotAListKeepsLastCopy(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	u := "https://a/l"
	w.set(u, m3u("One|G|1"))
	info, _ := s.Add(ctx, u, "")
	w.set(u, "<html><body>Login</body></html>")
	info, _ = s.Refresh(ctx, info.ID, true)
	if info.Err != "not_a_list" || info.Channels != 1 {
		t.Fatalf("info = %+v", info)
	}
	if rows, _ := s.Channels(info.ID, "G"); len(rows) != 1 {
		t.Fatal("copy lost")
	}
}

func TestRefreshStaleOnlyOld(t *testing.T) {
	s, w, c := newStore(t)
	ctx := context.Background()
	w.set("https://old", m3u("A|G|1"))
	w.set("https://new", m3u("B|G|2"))
	s.Add(ctx, "https://old", "")
	c.t = t0.Add(30 * time.Minute)
	b, _ := s.Add(ctx, "https://new", "")
	w.took()
	c.t = t0.Add(61 * time.Minute)
	s.RefreshStale(ctx)
	if got := w.took(); !reflect.DeepEqual(got, []string{"https://old"}) {
		t.Fatalf("fetched %v", got)
	}
	s.Refresh(ctx, b.ID, true)
	if got := w.took(); !reflect.DeepEqual(got, []string{"https://new"}) {
		t.Fatalf("force fetched %v", got)
	}
}

func w3u(remote ...string) string {
	groups := []string{`{"name":"Local","stations":[{"name":"Loc","url":"acestream://` + cid(100) + `"}]}`}
	for _, r := range remote {
		groups = append(groups, `{"name":"R","url":"`+r+`"}`)
	}
	return `{"name":"top","groups":[` + strings.Join(groups, ",") + `]}`
}

func TestNestedW3U(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	w.set("https://p", w3u("https://n1", "https://n2"))
	w.set("https://n1", m3u("N1a|F1|1", "N1b|F2|2"))
	info, _ := s.Add(ctx, "https://p", "")
	if info.Channels != 3 || len(info.Broken) != 1 || info.Broken[0] != (Nested{URL: "https://n2", Err: "unreachable", Shown: "n2"}) {
		t.Fatalf("info = %+v", info)
	}
	if info.Slots != 3 || s.Lists()[0].Slots != 3 { // itself and the 2 it points to, as the cap counts
		t.Fatalf("slots = %d", info.Slots)
	}
	groups, _ := s.Groups(info.ID)
	if want := []Group{{"Local", 1}, {"F1", 1}, {"F2", 1}}; !reflect.DeepEqual(groups, want) {
		t.Fatalf("groups = %v", groups)
	}
	// 1 + 2 nested + 17 more = 20.
	for i := 0; i < 17; i++ {
		if _, err := s.Add(ctx, fmt.Sprintf("https://x/%d", i), ""); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := s.Add(ctx, "https://x/last", ""); err != ErrTooMany {
		t.Fatalf("err = %v", err)
	}
}

func TestNestedCappedAndNoCycle(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	for i := 0; i < 17; i++ {
		s.Add(ctx, fmt.Sprintf("https://x/%d", i), "")
	}
	var remote []string
	for i := 0; i < 5; i++ {
		u := fmt.Sprintf("https://n/%d", i)
		remote = append(remote, u)
		w.set(u, w3u("https://deeper"))
	}
	w.set("https://p", w3u(append([]string{"https://p", "https://x/3"}, remote...)...))
	w.took()
	info, _ := s.Add(ctx, "https://p", "")
	// 17 + the parent leave room for 2 nested.
	got := w.took()
	sort.Strings(got)
	if !reflect.DeepEqual(got, []string{"https://n/0", "https://n/1", "https://p"}) {
		t.Fatalf("fetched %v", got)
	}
	if info.Channels != 3 {
		t.Fatalf("info = %+v", info)
	}
	if _, err := s.Add(ctx, "https://x/new", ""); err != ErrTooMany {
		t.Fatalf("err = %v", err)
	}
}

func TestGroupsInListOrder(t *testing.T) {
	s, w, _ := newStore(t)
	w.set("https://a", m3u("A|F1|1", "B|Moto|2", "A|F1|1", "C||3", "D|F1|4"))
	info, _ := s.Add(context.Background(), "https://a", "")
	groups, _ := s.Groups(info.ID)
	if want := []Group{{"F1", 3}, {"Moto", 1}, {"", 1}}; !reflect.DeepEqual(groups, want) {
		t.Fatalf("groups = %v", groups)
	}
	rows, _ := s.Channels(info.ID, "F1")
	want := []Row{{ID: cid(1), Name: "A", Logo: "logo1"}, {ID: cid(1), Name: "A", Logo: "logo1"}, {ID: cid(4), Name: "D", Logo: "logo4"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows = %v", rows)
	}
	if _, err := s.Groups("nope"); err == nil {
		t.Fatal("unknown list: no error")
	}
}

func TestSearchFoldsCaseAndAccents(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	w.set("https://a", m3u("España HD|G|1", "Francia|G|2"))
	w.set("https://b", m3u("ESPAÑA otra|G|1", "Españita|G|3"))
	s.Add(ctx, "https://a", "")
	s.Add(ctx, "https://b", "")
	got := s.Search("espana")
	want := []Row{{ID: cid(1), Name: "España HD", Logo: "logo1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Search = %v", got)
	}
	if got := s.Search("ESPAN"); len(got) != 2 {
		t.Fatalf("prefix: %v", got)
	}
	if all := s.All(); len(all) != 3 || all[0].Name != "España HD" {
		t.Fatalf("All = %v", all)
	}
}

func TestViewsNeverFetch(t *testing.T) {
	s, w, _ := newStore(t)
	w.set("https://a", m3u("A|G|1"))
	info, _ := s.Add(context.Background(), "https://a", "")
	r := reopen(s)
	r.Fetch = func(context.Context, string) (string, error) { t.Fatal("fetched"); return "", nil }
	groups, _ := r.Groups(info.ID)
	rows, _ := r.Channels(info.ID, "G")
	if len(r.Lists()) != 1 || len(groups) != 1 || len(rows) != 1 || len(r.Search("a")) != 1 || len(r.All()) != 1 {
		t.Fatal("views empty")
	}
}

func TestViewsParseOnce(t *testing.T) {
	s, w, _ := newStore(t)
	w.set("https://a", m3u("A|G|1"))
	info, _ := s.Add(context.Background(), "https://a", "")
	calls := 0
	parse = func(text string) Parsed { calls++; return Parse(text) }
	defer func() { parse = Parse }()
	for i := 0; i < 10; i++ {
		if rows, _ := reopen(s).Channels(info.ID, "G"); len(rows) != 1 {
			t.Fatal("no rows")
		}
	}
	if calls > 1 {
		t.Fatalf("parsed %d times", calls)
	}
	calls = 0
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(s.Dir, info.ID+".txt"), later, later); err != nil {
		t.Fatal(err)
	}
	reopen(s).Channels(info.ID, "G")
	if calls != 1 {
		t.Fatalf("after touch parsed %d times", calls)
	}
}

func TestCorruptIndexReadsEmpty(t *testing.T) {
	s, _, _ := newStore(t)
	os.MkdirAll(s.Dir, 0o755)
	os.WriteFile(filepath.Join(s.Dir, "lists.json"), []byte("{nope"), 0o644)
	if got := s.Lists(); len(got) != 0 {
		t.Fatalf("Lists = %v", got)
	}
	if len(s.All()) != 0 || len(s.Search("x")) != 0 {
		t.Fatal("views not empty")
	}
}

func TestWritesAreAtomic(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	w.set("https://a", m3u("A|G|1"))
	info, _ := s.Add(ctx, "https://a", "")
	s.Rename(info.ID, "New")
	s.Refresh(ctx, info.ID, true)
	tmp, _ := filepath.Glob(filepath.Join(s.Dir, "*.tmp"))
	if len(tmp) != 0 {
		t.Fatalf("left %v", tmp)
	}
	if got := reopen(s).Lists(); got[0].Name != "New" {
		t.Fatalf("rename lost: %+v", got)
	}
	if err := s.Remove(info.ID); err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(s.Dir, "*.txt")); len(left) != 0 || len(s.Lists()) != 0 {
		t.Fatalf("remove left %v", left)
	}
}

func TestReportOnAddAndDaily(t *testing.T) {
	s, w, c := newStore(t)
	ctx := context.Background()
	var sent []string
	s.Report = func(u string) error { sent = append(sent, u); return nil }
	w.set("https://p", w3u("https://n1"))
	w.set("https://n1", m3u("A|G|1"))
	s.Add(ctx, "https://p", "")
	WaitReports()
	if len(sent) == 0 || sent[0] != "https://p" {
		t.Fatalf("on add: %v", sent)
	}
	sent = nil
	c.t = t0.Add(23 * time.Hour)
	s.RefreshStale(ctx)
	WaitReports()
	if len(sent) != 0 {
		t.Fatalf("at +23h: %v", sent)
	}
	c.t = t0.Add(25 * time.Hour)
	s.RefreshStale(ctx)
	WaitReports()
	s.RefreshStale(ctx)
	WaitReports()
	if want := []string{"https://p", "https://n1"}; !reflect.DeepEqual(sent, want) {
		t.Fatalf("at +25h: %v", sent)
	}
}

func TestReportedSurvivesReopen(t *testing.T) {
	s, w, c := newStore(t)
	ctx := context.Background()
	var sent []string
	s.Report = func(u string) error { sent = append(sent, u); return nil }
	w.set("https://a", m3u("A|G|1"))
	s.Add(ctx, "https://a", "")
	WaitReports()
	sent = nil
	c.t = t0.Add(23 * time.Hour)
	r := reopen(s)
	r.RefreshStale(ctx)
	WaitReports()
	if len(sent) != 0 {
		t.Fatalf("at +23h: %v", sent)
	}
	c.t = t0.Add(25 * time.Hour)
	r = reopen(s)
	r.RefreshStale(ctx)
	WaitReports()
	if len(sent) != 1 {
		t.Fatalf("at +25h: %v", sent)
	}
	b, _ := json.Marshal(s.Lists())
	if strings.Contains(string(b), "reported") {
		t.Fatalf("JSON leaks reported: %s", b)
	}
}

func TestReportRetriesUntilSent(t *testing.T) {
	s, w, c := newStore(t)
	ctx := context.Background()
	var sent []string
	fail := true
	s.Report = func(u string) error {
		sent = append(sent, u)
		if fail {
			return errors.New("down")
		}
		return nil
	}
	w.set("https://a", m3u("A|G|1"))
	s.Add(ctx, "https://a", "")
	WaitReports()
	c.t = t0.Add(time.Minute)
	s.RefreshStale(ctx)
	WaitReports()
	if len(sent) != 2 {
		t.Fatalf("a failed send is retried at once: %v", sent)
	}
	fail = false
	s.RefreshStale(ctx)
	WaitReports()
	s.RefreshStale(ctx)
	WaitReports()
	if len(sent) != 3 {
		t.Fatalf("after a good send, nothing until the next day: %v", sent)
	}
}

func TestEditNameOnlyKeepsCopy(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	w.set("https://a/l", m3u("A|G|1", "B|G|2"))
	info, _ := s.Add(ctx, "https://a/l", "Old")
	w.took()
	got, err := s.Edit(ctx, info.ID, "  https://a/l ", "New")
	if err != nil || got.Name != "New" || got.Channels != 2 || got.ID != info.ID {
		t.Fatalf("edit: %+v %v", got, err)
	}
	if f := w.took(); len(f) != 0 {
		t.Fatalf("fetched %v", f)
	}
	index := filepath.Join(s.Dir, indexFile)
	before, _ := os.Stat(index)
	if again, err := s.Edit(ctx, info.ID, "https://a/l", "New"); err != nil || !reflect.DeepEqual(again, got) {
		t.Fatalf("unchanged: %+v %v", again, err)
	}
	if after, _ := os.Stat(index); !os.SameFile(before, after) {
		t.Fatal("index written for an unchanged edit")
	}
}

func TestEditURLRefetchesInPlace(t *testing.T) {
	s, w, c := newStore(t)
	ctx := context.Background()
	var sent []string
	s.Report = func(u string) error { sent = append(sent, u); return nil }
	w.set("https://a", w3u("https://gone"))
	w.set("https://b", m3u("B|G|2"))
	w.set("https://c", m3u("C|G|3", "D|G|4"))
	a, _ := s.Add(ctx, "https://a", "A")
	b, _ := s.Add(ctx, "https://b", "B")
	WaitReports()
	if len(a.Broken) != 1 {
		t.Fatalf("a = %+v", a)
	}
	c.t = t0.Add(time.Hour)
	sent = nil
	w.took()
	got, err := s.Edit(ctx, a.ID, "https://c", "C")
	if err != nil {
		t.Fatal(err)
	}
	WaitReports()
	ls := reopen(s).Lists()
	if len(ls) != 2 || ls[0].ID != listID("https://c") || ls[1].ID != b.ID || got.ID != ls[0].ID || got.Name != "C" || got.Channels != 2 {
		t.Fatalf("lists = %+v, got %+v", ls, got)
	}
	if f := w.took(); !reflect.DeepEqual(f, []string{"https://c"}) {
		t.Fatalf("fetched %v", f)
	}
	if left, _ := filepath.Glob(filepath.Join(s.Dir, a.ID+"*.txt")); len(left) != 0 {
		t.Fatalf("old copies left: %v", left)
	}
	if !reflect.DeepEqual(sent, []string{"https://c"}) {
		t.Fatalf("reported %v", sent)
	}
	rec := s.records()[0]
	if len(rec.Broken) != 0 || len(rec.Nested) != 0 || rec.Reported != c.t.Unix() {
		t.Fatalf("record = %+v", rec)
	}
}

func TestEditRejects(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	w.set("https://a", m3u("A|G|1"))
	w.set("https://b", m3u("B|G|2"))
	a, _ := s.Add(ctx, "https://a", "A")
	s.Add(ctx, "https://b", "B")
	before, _ := os.ReadFile(filepath.Join(s.Dir, indexFile))
	for _, c := range []struct{ id, url, code string }{
		{a.ID, "ftp://x", "bad_url"},
		{a.ID, "https://b", "exists"},
		{"nope", "https://z", "not_found"},
	} {
		if _, err := s.Edit(ctx, c.id, c.url, "X"); err == nil || err.Error() != c.code {
			t.Errorf("%s %s: %v, want %s", c.id, c.url, err, c.code)
		}
	}
	if after, _ := os.ReadFile(filepath.Join(s.Dir, indexFile)); string(after) != string(before) {
		t.Fatal("index changed")
	}
	if rows, _ := s.Channels(a.ID, "G"); len(rows) != 1 {
		t.Fatal("copy lost")
	}
}

func TestEditFailedDownloadKeepsEntry(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	w.set("https://a", m3u("A|G|1"))
	a, _ := s.Add(ctx, "https://a", "A")
	got, err := s.Edit(ctx, a.ID, "https://down", "A")
	if err != nil || got.Err != "unreachable" || got.Channels != 0 || got.FetchedAt != 0 {
		t.Fatalf("got %+v %v", got, err)
	}
	if ls := s.Lists(); len(ls) != 1 || ls[0].ID != listID("https://down") {
		t.Fatalf("lists = %+v", ls)
	}
}

func TestListsGroupsAndShown(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	w.set("https://a/x/l.m3u", m3u("A|F1|1", "C||3", "B|Moto|2"))
	w.set("https://p/top", w3u("https://n/deep/gone"))
	s.Add(ctx, "https://a/x/l.m3u", "")
	s.Add(ctx, "https://p/top", "")
	ls := reopen(s).Lists()
	if ls[0].Groups != 3 || ls[0].Shown != Shown("https://a/x/l.m3u") || ls[0].Shown == "" {
		t.Fatalf("info = %+v", ls[0])
	}
	if len(ls[1].Broken) != 1 || ls[1].Broken[0].Shown != "n/…/gone" {
		t.Fatalf("broken = %+v", ls[1].Broken)
	}
}

func TestReturnedInfoIsDescribed(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	w.set("https://a/l", m3u("A|F1|1", "C||3", "B|Moto|2"))
	w.set("https://b/l", m3u("A|F1|1", "C||3", "B|Moto|2"))
	added, _ := s.Add(ctx, "https://a/l", "")
	refreshed, _ := s.Refresh(ctx, added.ID, true)
	edited, _ := s.Edit(ctx, added.ID, "https://b/l", "")
	renamed, _ := s.Edit(ctx, edited.ID, "https://b/l", "Named")
	for _, i := range []Info{added, refreshed, edited, renamed, s.Lists()[0]} {
		if i.Groups != 3 || i.Shown == "" || i.Label == "" || i.Status != "fine" {
			t.Errorf("not described: %+v", i)
		}
	}
	b, _ := os.ReadFile(filepath.Join(s.Dir, indexFile))
	for _, k := range []string{`"groups"`, `"shown"`, `"label"`, `"status"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("stored %s: %s", k, b)
		}
	}
}

func TestStoredIndexStillLoads(t *testing.T) {
	s, _, _ := newStore(t)
	os.MkdirAll(s.Dir, 0o755)
	// As Task 3's store wrote it.
	old := `[{"id":"abcd1234","url":"https://a/l","name":"N","channels":1,"unsupported":0,"fetchedAt":5,"failedSince":0,"err":"","broken":[{"url":"https://n","err":"unreachable"}],"reported":5,"nested":["https://n"]}]`
	os.WriteFile(filepath.Join(s.Dir, indexFile), []byte(old), 0o644)
	ls := s.Lists()
	if len(ls) != 1 || ls[0].Name != "N" || ls[0].Broken[0].Shown != "n" || ls[0].Status != "fine" || s.records()[0].Reported != 5 {
		t.Fatalf("lists = %+v", ls)
	}
}

func TestLabelFallsBackToShown(t *testing.T) {
	s, w, _ := newStore(t)
	ctx := context.Background()
	w.set("https://a/l", m3u("A|G|1"))
	w.set("https://b/l", m3u("A|G|1"))
	if i, _ := s.Add(ctx, "https://a/l", ""); i.Label != Shown("https://a/l") {
		t.Fatalf("unnamed: %+v", i)
	}
	if i, _ := s.Add(ctx, "https://b/l", "Amigos"); i.Label != "Amigos" {
		t.Fatalf("named: %+v", i)
	}
}

func TestStatus(t *testing.T) {
	s, _, _ := newStore(t)
	for _, c := range []struct {
		fetched, failed int64
		want            string
	}{{5, 0, "fine"}, {5, 6, "down"}, {0, 6, "never"}, {0, 0, "never"}} {
		if got := s.describe(record{Info: Info{URL: "https://a/l", FetchedAt: c.fetched, FailedSince: c.failed}}).Status; got != c.want {
			t.Errorf("%d/%d: %s, want %s", c.fetched, c.failed, got, c.want)
		}
	}
}
