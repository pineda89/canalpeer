package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"

	"canalpeer.com/core/lists"
	"canalpeer.com/core/stats"
)

// The user's channel lists, kept under dataDir. Reads return JSON, "[]" when
// they cannot; writes fail with the codes bad_url, too_many and exists.

var errNoDataDir = errors.New("no_data_dir")

// listReport sends a list URL to canalpeer.com; tests replace it.
var listReport = stats.ReportList

// listReportOff stops reporting lists, for tests and scratch programs.
var listReportOff atomic.Bool

// SetListReport turns the reporting of added lists to canalpeer.com on (the
// default) or off.
func SetListReport(on bool) { listReportOff.Store(!on) }

func listsJSON(v any, err error) string {
	if err != nil {
		return "[]"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func openLists(dataDir string) (*lists.Store, error) {
	if dataDir == "" {
		return nil, errNoDataDir
	}
	s := lists.Open(dataDir)
	if !listReportOff.Load() {
		s.Report = func(u string) error { return listReport(dataDir, u) }
	}
	return s, nil
}

// Lists returns the lists as a JSON array of {"id", "url", "name",
// "channels", "unsupported", "fetchedAt", "failedSince", "err", "broken"
// [{"url", "err", "shown"}], "groups", "shown", "label", "status"}. Apps show
// label and shown, never url; status is "fine", "down" or "never".
func Lists(dataDir string) string {
	s, err := openLists(dataDir)
	if err != nil {
		return "[]"
	}
	return listsJSON(s.Lists(), nil)
}

// ListsAdd adds and downloads a list, returning its JSON object. A failed
// download still adds it, with "err" set.
func ListsAdd(dataDir, url, name string) (string, error) {
	s, err := openLists(dataDir)
	if err != nil {
		return "", err
	}
	info, err := s.Add(context.Background(), url, name)
	if err != nil {
		return "", err
	}
	return listsJSON(info, nil), nil
}

// ListsRemove removes a list.
func ListsRemove(dataDir, id string) error {
	s, err := openLists(dataDir)
	if err != nil {
		return err
	}
	return s.Remove(id)
}

// ListsEdit saves a list as the user left it and returns its JSON object: a
// new name only renames it, a new URL replaces it in place and downloads it.
// Errors: bad_url, exists, not_found.
func ListsEdit(dataDir, id, url, name string) (string, error) {
	s, err := openLists(dataDir)
	if err != nil {
		return "", err
	}
	info, err := s.Edit(context.Background(), id, url, name)
	if err != nil {
		return "", err
	}
	return listsJSON(info, nil), nil
}

// ListsRename renames a list.
func ListsRename(dataDir, id, name string) error {
	s, err := openLists(dataDir)
	if err != nil {
		return err
	}
	return s.Rename(id, name)
}

// ListsRefresh downloads a list again when stale, or always with force, and
// returns its JSON object.
func ListsRefresh(dataDir, id string, force bool) string {
	s, err := openLists(dataDir)
	if err != nil {
		return "[]"
	}
	return listsJSON(s.Refresh(context.Background(), id, force))
}

// ListsRefreshStale refreshes the lists older than 12 h. It blocks: call it
// off the main thread.
func ListsRefreshStale(dataDir string) {
	if s, err := openLists(dataDir); err == nil {
		s.RefreshStale(context.Background())
	}
}

// ListGroups returns a list's groups as a JSON array of {"name", "count"}.
func ListGroups(dataDir, id string) string {
	s, err := openLists(dataDir)
	if err != nil {
		return "[]"
	}
	return listsJSON(s.Groups(id))
}

// ListChannels returns a group's channels as a JSON array of {"id", "name",
// "logo"}.
func ListChannels(dataDir, id, group string) string {
	s, err := openLists(dataDir)
	if err != nil {
		return "[]"
	}
	return listsJSON(s.Channels(id, group))
}

// ListSearch returns the channels of every list whose name holds query, once
// each, as ListChannels does.
func ListSearch(dataDir, query string) string {
	s, err := openLists(dataDir)
	if err != nil {
		return "[]"
	}
	return listsJSON(s.Search(query), nil)
}

// Logo returns a channel logo, cached in cacheDir.
func Logo(cacheDir, url string) ([]byte, error) {
	if cacheDir == "" {
		return nil, errNoDataDir
	}
	return lists.Logo(context.Background(), cacheDir, url)
}
