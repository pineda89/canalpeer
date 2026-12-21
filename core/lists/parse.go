// Package lists reads the channel lists users add by URL: M3U, W3U (JSON),
// CSV and plain lists of links, even mixed. It is a port of the web's
// channeltext.ts, except that it keeps duplicates (each list shows what it
// lists) and leaves a missing name empty (the apps word the fallback).
package lists

import (
	"encoding/json"
	"regexp"
	"strings"

	"canalpeer.com/core/ace"
)

// InfohashPrefix marks a channel known only by its swarm's infohash
// (?infohash= links); the same prefix mobile uses for infohash ids.
const InfohashPrefix = "ih-"

// MaxName is the longest channel name kept, in runes.
const MaxName = 80

// Entry is one channel of a list. ID is a 40-hex content id, lowercase, or
// InfohashPrefix and an infohash.
type Entry struct {
	ID, Name, Group, Logo string
}

// Parsed is a list read by Parse. Format is "m3u", "w3u", "csv" or "text".
// Unsupported counts entries without a recognised AceStream link; Remote holds
// the W3U groups that only point to another list, in order.
type Parsed struct {
	Format      string
	Entries     []Entry
	Unsupported int
	Remote      []string
}

var (
	// The link forms, in the order match tries them, as mobile.Normalize does:
	// an id= query value (the engine's http://127.0.0.1:6878/ace/getstream?id=...
	// links) wins over infohash= in the same link.
	queryIDRe  = regexp.MustCompile(`(?i)[?&](?:id|content_id)=([0-9a-f]{40})\b`)
	infohashRe = regexp.MustCompile(`(?i)[?&]infohash=([0-9a-f]{40})\b`)
	prefixedRe = regexp.MustCompile(`(?i)\bih-([0-9a-f]{40})\b`)
	// A content id after acestream://, or bare (which covers
	// https://canalpeer.com/live/<id>/).
	cidRe = regexp.MustCompile(`(?i)(?:acestream://)?\b([0-9a-f]{40})\b`)
)

// ChannelID returns the channel a link (or a line holding one) points to.
func ChannelID(link string) (string, bool) {
	id, _, ok := match(link)
	return id, ok
}

// match also returns the matched text, which nameFromLine leaves out of the name.
func match(s string) (id, link string, ok bool) {
	for _, f := range []struct {
		re     *regexp.Regexp
		prefix string
	}{{queryIDRe, ""}, {infohashRe, InfohashPrefix}, {prefixedRe, InfohashPrefix}, {cidRe, ""}} {
		if m := f.re.FindStringSubmatch(s); m != nil {
			id, err := ace.NormalizeContentID(m[1])
			return f.prefix + id, m[0], err == nil
		}
	}
	return "", "", false
}

// Parse reads a list. It never fails: what it cannot read is counted in
// Unsupported.
func Parse(text string) Parsed {
	text = strings.TrimPrefix(text, "\ufeff")
	var p Parsed
	if t := strings.TrimSpace(text); (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) && parseW3U(t, &p) {
		p.Format = "w3u"
	} else {
		parseLines(text, &p)
	}
	for i := range p.Entries {
		p.Entries[i].Name = CleanName(p.Entries[i].Name)
	}
	return p
}

func parseLines(text string, p *Parsed) {
	var pending Entry
	sawExtinf, sawSeparated := false, false
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if len(line) >= 7 && strings.EqualFold(line[:7], "#EXTINF") {
			sawExtinf = true
			pending = Entry{Name: extinfName(line), Group: attr(line, "group-title"), Logo: attr(line, "tvg-logo")}
			continue
		}
		if strings.HasPrefix(line, "#") { // #EXTM3U, #EXTGRP, comments
			continue
		}
		id, link, ok := match(line)
		if !ok {
			p.Unsupported++
			pending = Entry{}
			continue
		}
		e := pending
		e.ID = id
		if e.Name == "" {
			var separated bool
			e.Name, separated = nameFromLine(line, link)
			sawSeparated = sawSeparated || separated
		}
		p.Entries = append(p.Entries, e)
		pending = Entry{}
	}
	switch {
	case sawExtinf:
		p.Format = "m3u"
	case sawSeparated:
		p.Format = "csv"
	default:
		p.Format = "text"
	}
}

// extinfName is the title after the first comma outside quoted attributes:
// #EXTINF:-1 tvg-id="a, b" group-title="x",Name, with comma
func extinfName(line string) string {
	inQuotes := false
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '"':
			inQuotes = !inQuotes
		case line[i] == ',' && !inQuotes:
			return strings.TrimSpace(line[i+1:])
		}
	}
	return ""
}

func attr(line, name string) string {
	_, rest, ok := strings.Cut(line, name+`="`)
	if !ok {
		return ""
	}
	v, _, ok := strings.Cut(rest, `"`)
	if !ok {
		return ""
	}
	return v
}

// csvFields splits one CSV record, lenient about quotes: a field that starts
// with a quote is quoted ("" escapes a quote); quotes anywhere else are literal.
func csvFields(line, sep string) []string {
	var out []string
	i := 0
	for {
		var field strings.Builder
		if i < len(line) && line[i] == '"' {
			for i++; i < len(line); i++ {
				if line[i] != '"' {
					field.WriteByte(line[i])
				} else if i+1 < len(line) && line[i+1] == '"' {
					field.WriteByte('"')
					i++
				} else {
					i++
					break
				}
			}
		}
		// Anything between a closing quote and the separator belongs to the field too.
		next := strings.Index(line[i:], sep)
		if next < 0 {
			next = len(line)
		} else {
			next += i
		}
		field.WriteString(line[i:next])
		i = next
		out = append(out, field.String())
		if i >= len(line) {
			return out
		}
		i += len(sep)
	}
}

// nameFromLine finds the channel name in a CSV row (the first field that is
// not the link) or around the link in a plain line. The flag says whether the
// line had CSV separators.
func nameFromLine(line, link string) (string, bool) {
	for _, sep := range []string{"\t", ";", ",", "|"} {
		if !strings.Contains(line, sep) {
			continue
		}
		fields := csvFields(line, sep)
		if len(fields) < 2 {
			continue
		}
		for _, f := range fields {
			f = strings.TrimSpace(f)
			if f != "" && !strings.Contains(f, link) && !cidRe.MatchString(f) {
				return f, true
			}
		}
		return "", true
	}
	// A plain line: the name is what surrounds the word holding the link (the
	// whole URL, not just its id).
	var words []string
	for _, w := range strings.Fields(line) {
		if !strings.Contains(w, link) {
			words = append(words, w)
		}
	}
	return strings.Trim(strings.Join(words, " "), ` -–—:|·"'`), false
}

// parseW3U reads the stations of a W3U document: in "stations" at the top and
// in every group, nested groups included. Groups that only point to another
// list go to Remote, not fetched here.
func parseW3U(text string, p *Parsed) bool {
	var doc any
	if json.Unmarshal([]byte(text), &doc) != nil {
		return false
	}
	str := func(v any) string { s, _ := v.(string); return s }
	var walk func(node map[string]any, group string)
	walk = func(node map[string]any, group string) {
		stations, _ := node["stations"].([]any)
		for _, s := range stations {
			st, _ := s.(map[string]any)
			id, _, ok := match(str(st["url"]))
			if !ok {
				p.Unsupported++
				continue
			}
			p.Entries = append(p.Entries, Entry{ID: id, Name: strings.TrimSpace(str(st["name"])), Group: group, Logo: str(st["image"])})
		}
		groups, _ := node["groups"].([]any)
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			_, hasStations := gm["stations"].([]any)
			_, hasGroups := gm["groups"].([]any)
			if url := str(gm["url"]); url != "" && !hasStations && !hasGroups {
				p.Remote = append(p.Remote, url)
				continue
			}
			walk(gm, strings.TrimSpace(str(gm["name"])))
		}
	}
	switch d := doc.(type) {
	case []any:
		walk(map[string]any{"stations": d}, "")
	case map[string]any:
		walk(d, "")
	default:
		return false
	}
	return true
}

// CleanName makes a name one line of at most MaxName runes: control
// characters become spaces and whitespace collapses.
func CleanName(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return ' '
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > MaxName {
		s = string(r[:MaxName])
	}
	return strings.TrimSpace(s)
}
