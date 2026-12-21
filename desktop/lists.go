package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"

	"canalpeer.com/core/mobile"
)

// liveFn is mobile.Live; tests replace it so no tracker scrape or background
// resolution starts.
var liveFn = mobile.Live

// listsOp answers one request of the launcher's guide (window.cpLists): the
// core's JSON, or {"err": code}. data is both the data and the cache dir.
func listsOp(data string, z *zapContext, req string) string {
	var r struct {
		Op    string   `json:"op"`
		ID    string   `json:"id"`
		URL   string   `json:"url"`
		Name  string   `json:"name"`
		Group string   `json:"group"`
		Q     string   `json:"q"`
		Node  string   `json:"node"`
		Rows  []zapRow `json:"rows"`
		Index int      `json:"index"`
	}
	if json.Unmarshal([]byte(req), &r) != nil {
		return errJSON("bad_request")
	}
	orErr := func(s string, err error) string {
		if err != nil {
			return errJSON(err.Error())
		}
		return s
	}
	switch r.Op {
	case "lists":
		return mobile.Lists(data)
	case "add":
		return orErr(mobile.ListsAdd(data, r.URL, r.Name))
	case "edit":
		return orErr(mobile.ListsEdit(data, r.ID, r.URL, r.Name))
	case "remove":
		return orErr("{}", mobile.ListsRemove(data, r.ID))
	case "refresh":
		return mobile.ListsRefresh(data, r.ID, true)
	case "refreshStale":
		mobile.ListsRefreshStale(data)
		return "{}"
	case "groups":
		return mobile.ListGroups(data, r.ID)
	case "channels":
		return mobile.ListChannels(data, r.ID, r.Group)
	case "search":
		return mobile.ListSearch(data, r.Q)
	case "live":
		return liveFn(data, data)
	case "logo":
		b, err := mobile.Logo(data, r.URL)
		if err != nil {
			return errJSON("no_logo")
		}
		out, _ := json.Marshal(map[string]string{"url": "data:" + imageType(b) + ";base64," + base64.StdEncoding.EncodeToString(b)})
		return string(out)
	case "play":
		z.set(r.Node, r.Rows, r.Index)
		return "{}"
	}
	return errJSON("bad_request")
}

func errJSON(code string) string {
	b, _ := json.Marshal(map[string]string{"err": code})
	return string(b)
}

// imageType is the logo's type for a data: URL; SVG is text to the sniffer.
func imageType(b []byte) string {
	if bytes.Contains(b[:min(len(b), 512)], []byte("<svg")) {
		return "image/svg+xml"
	}
	return http.DetectContentType(b)
}
