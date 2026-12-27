package lists

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const (
	// Stale is the age past which RefreshStale downloads a list again.
	Stale = time.Hour
	// MaxLists caps the lists of a device, the ones a W3U points to included.
	MaxLists    = 20
	reportEvery = 24 * time.Hour
	indexFile   = "lists.json"
)

var (
	ErrTooMany  = errors.New("too_many")
	ErrExists   = errors.New("exists")
	errNotFound = errors.New("not_found")
	errNotAList = errors.New("not_a_list")
)

// Nested is a list a W3U points to that could not be had.
type Nested struct {
	URL   string `json:"url"`
	Err   string `json:"err"`
	Shown string `json:"shown"`
}

// Info describes one list. FetchedAt is when its last good copy was
// downloaded (0 = never); FailedSince is the first failure since (0 = fine).
// Groups, Shown, Label, Status and Slots are derived by describe, never stored.
// Slots is how many of the 20 it takes: itself and the lists it points to.
type Info struct {
	ID          string   `json:"id"`
	URL         string   `json:"url"`
	Name        string   `json:"name"`
	Channels    int      `json:"channels"`
	Unsupported int      `json:"unsupported"`
	FetchedAt   int64    `json:"fetchedAt"`
	FailedSince int64    `json:"failedSince"`
	Err         string   `json:"err"`
	Broken      []Nested `json:"broken"`
	Groups      int      `json:"groups"`
	Shown       string   `json:"shown"`
	Label       string   `json:"label"`
	Status      string   `json:"status"`
	Slots       int      `json:"slots"`
}

// record is what the index keeps per list; the apps only ever see Info.
type record struct {
	Info
	Reported int64    `json:"reported"`
	Nested   []string `json:"nested,omitempty"`
}

// Group is a group of a list and how many channels it has.
type Group struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Row is a channel as the apps show it. Peers is filled in by Live.
type Row struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Logo  string `json:"logo"`
	Peers int    `json:"peers,omitempty"`
}

// Store keeps the user's lists in Dir: the index and the last good copy of
// each list. Views only read the copies; only Add and Refresh download.
type Store struct {
	Dir   string
	Now   func() time.Time
	Fetch func(context.Context, string) (string, error)
	// Report sends one list URL and blocks; nil means it needs no resend.
	Report func(url string) error
}

// Open returns the store of the app data directory.
func Open(dataDir string) *Store {
	return &Store{Dir: filepath.Join(dataDir, "lists"), Now: time.Now, Fetch: Fetch}
}

// indexMu guards the index: every mobile call opens its own Store.
var indexMu sync.Mutex

// reporting holds the lists being reported now (Dir + id), under indexMu.
var reporting = map[string]bool{}

// reports counts the sends in flight.
var reports sync.WaitGroup

// WaitReports blocks until the list reports in flight are done.
func WaitReports() { reports.Wait() }

// parse is a test hook.
var parse = Parse

var (
	parsedMu sync.Mutex
	parsed   = map[string]parsedCopy{}
)

type parsedCopy struct {
	size int64
	mod  time.Time
	p    Parsed
}

func listID(url string) string {
	h := sha256.Sum256([]byte(url))
	return hex.EncodeToString(h[:4])
}

func (s *Store) copyPath(id string) string { return filepath.Join(s.Dir, id+".txt") }

func (s *Store) nestedPath(id, url string) string {
	return filepath.Join(s.Dir, id+"-"+listID(url)+".txt")
}

// readCopy parses a copy, once per version of the file.
func readCopy(path string) Parsed {
	st, err := os.Stat(path)
	if err != nil {
		return Parsed{}
	}
	parsedMu.Lock()
	c, ok := parsed[path]
	parsedMu.Unlock()
	if ok && c.size == st.Size() && c.mod.Equal(st.ModTime()) {
		return c.p
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Parsed{}
	}
	p := parse(string(b))
	parsedMu.Lock()
	parsed[path] = parsedCopy{st.Size(), st.ModTime(), p}
	parsedMu.Unlock()
	return p
}

// readIndex returns the records; a missing or corrupt index is no lists.
func (s *Store) readIndex() []record {
	var recs []record
	b, err := os.ReadFile(filepath.Join(s.Dir, indexFile))
	if err != nil || json.Unmarshal(b, &recs) != nil {
		return nil
	}
	return recs
}

// stored is a record as the index keeps it: its shallower empty fields hide
// the derived ones of Info.
type stored struct {
	record
	Groups *int     `json:"groups,omitempty"`
	Shown  *string  `json:"shown,omitempty"`
	Label  *string  `json:"label,omitempty"`
	Status *string  `json:"status,omitempty"`
	Broken []broken `json:"broken"`
}

type broken struct {
	URL string `json:"url"`
	Err string `json:"err"`
}

func (s *Store) writeIndex(recs []record) error {
	out := make([]stored, len(recs))
	for i, r := range recs {
		out[i] = stored{record: r, Broken: []broken{}}
		for _, n := range r.Broken {
			out[i].Broken = append(out[i].Broken, broken{n.URL, n.Err})
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	return writeFile(s.Dir, indexFile, b)
}

// writeFile replaces name atomically: a crash leaves the previous file.
func writeFile(dir, name string, b []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "lists-*.tmp")
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		os.Remove(f.Name())
		return err
	}
	return nil
}

func find(recs []record, id string) int {
	for i, r := range recs {
		if r.ID == id {
			return i
		}
	}
	return -1
}

// used counts the lists, the nested ones included, leaving out skip.
func used(recs []record, skip string) int {
	n := 0
	for _, r := range recs {
		if r.ID != skip {
			n += 1 + len(r.Nested)
		}
	}
	return n
}

// Add adds the list at url and downloads it. A failed download keeps the
// list, with the reason in Info.Err.
func (s *Store) Add(ctx context.Context, url, name string) (Info, error) {
	if err := CheckURL(url); err != nil {
		return Info{}, err
	}
	id := listID(url)
	indexMu.Lock()
	recs := s.readIndex()
	switch {
	case find(recs, id) >= 0:
		indexMu.Unlock()
		return Info{}, ErrExists
	case used(recs, "") >= MaxLists:
		indexMu.Unlock()
		return Info{}, ErrTooMany
	}
	err := s.writeIndex(append(recs, record{Info: Info{ID: id, URL: url, Name: CleanName(name)}}))
	indexMu.Unlock()
	if err != nil {
		return Info{}, err
	}
	info, err := s.Refresh(ctx, id, true)
	if err == nil {
		s.report(id)
	}
	return info, err
}

// Remove drops a list and its copies.
func (s *Store) Remove(id string) error {
	indexMu.Lock()
	defer indexMu.Unlock()
	recs := s.readIndex()
	i := find(recs, id)
	if i < 0 {
		return errNotFound
	}
	if err := s.writeIndex(append(recs[:i], recs[i+1:]...)); err != nil {
		return err
	}
	s.removeCopies(id)
	return nil
}

// removeCopies deletes the copies of list id but the files in keep.
func (s *Store) removeCopies(id string, keep ...string) {
	files, _ := filepath.Glob(filepath.Join(s.Dir, id+"*.txt"))
	for _, f := range files {
		if !slices.Contains(keep, f) {
			os.Remove(f)
			parsedMu.Lock()
			delete(parsed, f)
			parsedMu.Unlock()
		}
	}
}

// Rename names a list.
func (s *Store) Rename(id, name string) error {
	indexMu.Lock()
	defer indexMu.Unlock()
	recs := s.readIndex()
	i := find(recs, id)
	if i < 0 {
		return errNotFound
	}
	recs[i].Name = CleanName(name)
	return s.writeIndex(recs)
}

// Edit saves a list as the user left it: a new name keeps its copy, a new URL
// replaces it in place and downloads it as Add does.
func (s *Store) Edit(ctx context.Context, id, url, name string) (Info, error) {
	url, name = strings.TrimSpace(url), CleanName(name)
	indexMu.Lock()
	recs := s.readIndex()
	i := find(recs, id)
	if i < 0 {
		indexMu.Unlock()
		return Info{}, errNotFound
	}
	if url == recs[i].URL {
		defer indexMu.Unlock()
		if recs[i].Name != name {
			recs[i].Name = name
			if err := s.writeIndex(recs); err != nil {
				return Info{}, err
			}
		}
		return s.describe(recs[i]), nil
	}
	if err := CheckURL(url); err != nil {
		indexMu.Unlock()
		return Info{}, err
	}
	newID := listID(url)
	if find(recs, newID) >= 0 {
		indexMu.Unlock()
		return Info{}, ErrExists
	}
	recs[i] = record{Info: Info{ID: newID, URL: url, Name: name}}
	err := s.writeIndex(recs)
	if err == nil {
		s.removeCopies(id)
	}
	indexMu.Unlock()
	if err != nil {
		return Info{}, err
	}
	info, err := s.Refresh(ctx, newID, true)
	if err == nil {
		s.report(newID)
	}
	return info, err
}

func code(err error) string {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return errUnreachable.Error()
	}
	return err.Error()
}

// Refresh downloads the list when its copy is older than Stale, or always
// with force, and the lists its W3U points to. A failed download keeps the
// last good copy; only an unknown id is an error.
func (s *Store) Refresh(ctx context.Context, id string, force bool) (Info, error) {
	indexMu.Lock()
	recs := s.readIndex()
	i := find(recs, id)
	if i < 0 {
		indexMu.Unlock()
		return Info{}, errNotFound
	}
	rec := recs[i]
	budget := MaxLists - used(recs, id) - 1
	others := map[string]bool{}
	for _, r := range recs {
		others[r.URL] = true
	}
	indexMu.Unlock()
	if !force && rec.FetchedAt != 0 && s.Now().Sub(time.Unix(rec.FetchedAt, 0)) < Stale {
		return s.describe(rec), nil
	}

	text, err := s.Fetch(ctx, rec.URL)
	if err != nil && loopback(rec.URL) {
		err = errLoopback
	}
	var p Parsed
	if err == nil {
		if p = parse(text); len(p.Entries) == 0 && len(p.Remote) == 0 {
			err = errNotAList
		}
	}
	type result struct {
		text string
		err  error
	}
	var nested []string
	var results []result
	if err == nil {
		// One level only, never a list already added, at most budget of them.
		for _, u := range p.Remote {
			if len(nested) < budget && !others[u] && CheckURL(u) == nil {
				others[u] = true
				nested = append(nested, u)
			}
		}
		results = make([]result, len(nested))
		var wg sync.WaitGroup
		for j, u := range nested {
			wg.Add(1)
			go func() {
				defer wg.Done()
				t, err := s.Fetch(ctx, u)
				if err == nil {
					if np := parse(t); len(np.Entries) == 0 {
						err = errNotAList
					}
				}
				results[j] = result{t, err}
			}()
		}
		wg.Wait()
	}

	indexMu.Lock()
	defer indexMu.Unlock()
	recs = s.readIndex()
	if i = find(recs, id); i < 0 {
		return Info{}, errNotFound
	}
	r := &recs[i]
	now := s.Now().Unix()
	if err != nil {
		r.Err = code(err)
		if r.FailedSince == 0 {
			r.FailedSince = now
		}
	} else if werr := writeFile(s.Dir, id+".txt", []byte(text)); werr != nil {
		return s.describe(*r), werr
	} else {
		r.Err, r.FailedSince, r.FetchedAt = "", 0, now
		r.Nested, r.Broken = nested, nil
		keep := []string{s.copyPath(id)}
		for j, u := range nested {
			keep = append(keep, s.nestedPath(id, u))
			if results[j].err != nil {
				r.Broken = append(r.Broken, Nested{URL: u, Err: code(results[j].err)})
			} else if werr := writeFile(s.Dir, filepath.Base(s.nestedPath(id, u)), []byte(results[j].text)); werr != nil {
				return s.describe(*r), werr
			}
		}
		s.removeCopies(id, keep...)
	}
	r.Channels, r.Unsupported = 0, 0
	for _, p := range s.copies(*r) {
		r.Channels += len(p.Entries)
		r.Unsupported += p.Unsupported
	}
	return s.describe(*r), s.writeIndex(recs)
}

// RefreshStale refreshes the lists older than Stale and reports the lists not
// reported for a day.
func (s *Store) RefreshStale(ctx context.Context) {
	for _, info := range s.Lists() {
		s.Refresh(ctx, info.ID, false)
		s.report(info.ID)
	}
}

// report sends list id and its nested lists to Report in the background, at
// most once a day. The day starts only once every send went through, so a
// failed one is tried again the next time report runs.
func (s *Store) report(id string) {
	if s.Report == nil {
		return
	}
	key := s.Dir + "\x00" + id
	indexMu.Lock()
	recs := s.readIndex()
	i := find(recs, id)
	if i < 0 || reporting[key] || s.Now().Sub(time.Unix(recs[i].Reported, 0)) < reportEvery {
		indexMu.Unlock()
		return
	}
	reporting[key] = true
	url := recs[i].URL
	urls := append([]string{url}, recs[i].Nested...)
	indexMu.Unlock()
	reports.Add(1)
	go func() {
		defer reports.Done()
		ok := true
		for _, u := range urls {
			if s.Report(u) != nil {
				ok = false
			}
		}
		indexMu.Lock()
		defer indexMu.Unlock()
		delete(reporting, key)
		recs := s.readIndex()
		// shortcut: an edit during the send keeps its own record; only the same URL is marked.
		if i := find(recs, id); ok && i >= 0 && recs[i].URL == url {
			recs[i].Reported = s.Now().Unix()
			s.writeIndex(recs)
		}
	}()
}

// copies are the parsed copies of a list and of the lists it points to.
func (s *Store) copies(r record) []Parsed {
	out := []Parsed{readCopy(s.copyPath(r.ID))}
	for _, u := range r.Nested {
		out = append(out, readCopy(s.nestedPath(r.ID, u)))
	}
	return out
}

func (s *Store) records() []record {
	indexMu.Lock()
	defer indexMu.Unlock()
	return s.readIndex()
}

// Lists returns the lists in the order they were added.
func (s *Store) Lists() []Info {
	out := []Info{}
	for _, r := range s.records() {
		out = append(out, s.describe(r))
	}
	return out
}

// describe is the record as the apps see it: broken always an array in JSON,
// and the derived fields filled in.
func (s *Store) describe(r record) Info {
	i := r.Info
	i.Broken = []Nested{}
	for _, n := range r.Broken {
		n.Shown = Shown(n.URL)
		i.Broken = append(i.Broken, n)
	}
	groups := map[string]bool{}
	for _, p := range s.copies(r) {
		for _, e := range p.Entries {
			groups[e.Group] = true
		}
	}
	i.Groups, i.Shown, i.Label, i.Slots = len(groups), Shown(r.URL), r.Name, 1+len(r.Nested)
	if i.Label == "" {
		i.Label = i.Shown
	}
	switch {
	case r.FetchedAt == 0:
		i.Status = "never"
	case r.FailedSince > 0:
		i.Status = "down"
	default:
		i.Status = "fine"
	}
	return i
}

func (s *Store) entries(id string) ([]Entry, error) {
	recs := s.records()
	i := find(recs, id)
	if i < 0 {
		return nil, errNotFound
	}
	var out []Entry
	for _, p := range s.copies(recs[i]) {
		out = append(out, p.Entries...)
	}
	return out, nil
}

// Groups returns the groups of a list in order of first appearance; channels
// without a group are under "".
func (s *Store) Groups(id string) ([]Group, error) {
	es, err := s.entries(id)
	if err != nil {
		return nil, err
	}
	out := []Group{}
	at := map[string]int{}
	for _, e := range es {
		i, ok := at[e.Group]
		if !ok {
			i = len(out)
			at[e.Group] = i
			out = append(out, Group{Name: e.Group})
		}
		out[i].Count++
	}
	return out, nil
}

// Channels returns the channels of a group as the list has them, duplicates
// included.
func (s *Store) Channels(id, group string) ([]Row, error) {
	es, err := s.entries(id)
	if err != nil {
		return nil, err
	}
	out := []Row{}
	for _, e := range es {
		if e.Group == group {
			out = append(out, Row{ID: e.ID, Name: e.Name, Logo: e.Logo})
		}
	}
	return out, nil
}

// All returns every channel of every list once, the first list's name and
// logo winning.
func (s *Store) All() []Row {
	out := []Row{}
	seen := map[string]bool{}
	for _, r := range s.records() {
		for _, p := range s.copies(r) {
			for _, e := range p.Entries {
				if !seen[e.ID] {
					seen[e.ID] = true
					out = append(out, Row{ID: e.ID, Name: e.Name, Logo: e.Logo})
				}
			}
		}
	}
	return out
}

// Search returns the channels whose name holds q, ignoring case and accents,
// once each as All has them.
func (s *Store) Search(q string) []Row {
	out := []Row{}
	if q = fold(strings.TrimSpace(q)); q == "" {
		return out
	}
	for _, r := range s.All() {
		if strings.Contains(fold(r.Name), q) {
			out = append(out, r)
		}
	}
	return out
}

// fold lowercases s and drops its accents: "España" -> "espana".
func fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	f, _, err := transform.String(t, s)
	if err != nil {
		f = s
	}
	return strings.ToLower(f)
}
