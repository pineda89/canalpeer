package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"canalpeer.com/core/mobile"
)

const liveStub = `{"channels":[],"peers":{},"noData":false,"waiting":0,"state":"nobody"}`

// noNetwork keeps a test off canalpeer.com and the trackers: lists are not
// reported and Live is a stub.
func noNetwork(t *testing.T) {
	t.Helper()
	mobile.SetListReport(false)
	was := liveFn
	liveFn = func(string, string) string { return liveStub }
	t.Cleanup(func() { liveFn = was })
}

var pngLogo = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

// listServer serves two lists and a logo on loopback.
func listServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/logo.png":
			w.Write(pngLogo)
		case "/a.m3u":
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1 group-title=\"G\",One\nacestream://%040x\n", 1)
		default:
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1 group-title=\"H\",Two\nacestream://%040x\n", 2)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func op(t *testing.T, dir string, z *zapContext, req any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(req)
	out := listsOp(dir, z, string(b))
	var m map[string]any
	if json.Unmarshal([]byte(out), &m) != nil {
		var arr []map[string]any
		if err := json.Unmarshal([]byte(out), &arr); err != nil {
			t.Fatalf("%s: not JSON: %s", b, out)
		}
		m = map[string]any{"rows": arr}
	}
	return m
}

func TestListsOpRoutes(t *testing.T) {
	noNetwork(t)
	dir, srv, z := t.TempDir(), listServer(t), &zapContext{}
	added := op(t, dir, z, map[string]string{"op": "add", "url": srv.URL + "/a.m3u", "name": "Mine"})
	id, _ := added["id"].(string)
	if id == "" || added["channels"] != 1.0 || added["label"] != "Mine" {
		t.Fatalf("add: %v", added)
	}
	if rows := op(t, dir, z, map[string]string{"op": "lists"})["rows"].([]map[string]any); len(rows) != 1 || rows[0]["id"] != id {
		t.Fatalf("lists: %v", rows)
	}
	if rows := op(t, dir, z, map[string]string{"op": "groups", "id": id})["rows"].([]map[string]any); len(rows) != 1 || rows[0]["name"] != "G" {
		t.Fatalf("groups: %v", rows)
	}
	if rows := op(t, dir, z, map[string]string{"op": "channels", "id": id, "group": "G"})["rows"].([]map[string]any); len(rows) != 1 || rows[0]["name"] != "One" {
		t.Fatalf("channels: %v", rows)
	}
	if rows := op(t, dir, z, map[string]string{"op": "search", "q": "one"})["rows"].([]map[string]any); len(rows) != 1 {
		t.Fatalf("search: %v", rows)
	}
	if got := op(t, dir, z, map[string]string{"op": "refresh", "id": id}); got["id"] != id || got["status"] != "fine" {
		t.Fatalf("refresh: %v", got)
	}
	if got := op(t, dir, z, map[string]string{"op": "refreshStale"}); len(got) != 0 {
		t.Fatalf("refreshStale: %v", got)
	}
	edited := op(t, dir, z, map[string]string{"op": "edit", "id": id, "url": srv.URL + "/b.m3u", "name": "Mine"})
	if edited["id"] == id || edited["id"] == nil {
		t.Fatalf("a new link kept the id: %v", edited)
	}
	if got := op(t, dir, z, map[string]string{"op": "edit", "id": "nope", "url": srv.URL + "/c.m3u"}); got["err"] != "not_found" {
		t.Fatalf("edit of a missing list: %v", got)
	}
	if got := listsOp(dir, z, `{"op":"live"}`); got != liveStub {
		t.Fatalf("live: %s", got)
	}
	if got := op(t, dir, z, map[string]string{"op": "remove", "id": edited["id"].(string)}); len(got) != 0 {
		t.Fatalf("remove: %v", got)
	}
	if got := listsOp(dir, z, `{"op":"lists"}`); got != "[]" {
		t.Fatalf("lists after remove: %s", got)
	}
}

func TestListsOpBadRequest(t *testing.T) {
	noNetwork(t)
	for _, req := range []string{"not json", `{"op":"nope"}`, `{}`} {
		if got := listsOp(t.TempDir(), &zapContext{}, req); got != `{"err":"bad_request"}` {
			t.Errorf("%s: %s", req, got)
		}
	}
}

func TestListsOpLogoDataURL(t *testing.T) {
	noNetwork(t)
	srv := listServer(t)
	got := op(t, t.TempDir(), &zapContext{}, map[string]string{"op": "logo", "url": srv.URL + "/logo.png"})
	if u, _ := got["url"].(string); !strings.HasPrefix(u, "data:image/png;base64,") {
		t.Fatalf("logo: %v", got)
	}
	if imageType([]byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`)) != "image/svg+xml" {
		t.Fatal("svg not typed")
	}
}

func TestListsOpPlaySetsZap(t *testing.T) {
	noNetwork(t)
	for _, node := range []string{`["list","G"]`, "recent"} {
		z := &zapContext{}
		req := map[string]any{"op": "play", "node": node, "rows": []zapRow{{"A", "a"}, {"B", "b"}}, "index": 1}
		if got := op(t, t.TempDir(), z, req); len(got) != 0 {
			t.Fatalf("play: %v", got)
		}
		var nav struct{ Node, ID string }
		if json.Unmarshal([]byte(z.nav()), &nav) != nil || nav.Node != node || nav.ID != "B" {
			t.Fatalf("nav %s", z.nav())
		}
	}
}
