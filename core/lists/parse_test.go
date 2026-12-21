package lists

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	idA = "e3816fbc661fbc8b2b656aee9483d0a55a1608b6"
	idB = "e572a5178ff72eed7d1d751a18b4b3419699f370"
	idC = "1ab443f5b4beb6d586f19e8b25b9f9646cf2ab78"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func names(p Parsed) []string {
	out := []string{}
	for _, e := range p.Entries {
		out = append(out, e.Name+"="+e.ID[:4])
	}
	return out
}

func TestParseRealM3U(t *testing.T) {
	p := Parse(fixture(t, "real.m3u"))
	if p.Format != "m3u" || p.Unsupported != 0 || len(p.Entries) != 390 {
		t.Fatalf("format %q, unsupported %d, entries %d", p.Format, p.Unsupported, len(p.Entries))
	}
	want := Entry{ID: "c1ee6e1e0ef5928d8261f855c417de21794f437d", Name: "Canal 1 ...37d", Group: "1RFEF"}
	if p.Entries[0] != want {
		t.Fatalf("first entry %+v", p.Entries[0])
	}
}

func TestParseRealW3U(t *testing.T) {
	p := Parse(fixture(t, "real.w3u"))
	if p.Format != "w3u" {
		t.Fatalf("format %q", p.Format)
	}
	if e := p.Entries[0]; !strings.HasPrefix(e.Group, "Formula 1") || !strings.HasPrefix(e.Name, "Dazn F1") {
		t.Fatalf("first entry %+v", e)
	}
	if len(p.Remote) == 0 || p.Unsupported == 0 {
		t.Fatalf("remote %d, unsupported %d", len(p.Remote), p.Unsupported)
	}
}

func TestParseW3URemoteNotUnsupported(t *testing.T) {
	p := Parse(`{"groups":[{"name":"Más","url":"https://x/other.w3u"},{"name":"G","stations":[{"name":"Sin enlace","url":""}]}]}`)
	if !reflect.DeepEqual(p.Remote, []string{"https://x/other.w3u"}) || p.Unsupported != 1 || len(p.Entries) != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestParseCases(t *testing.T) {
	cases := []struct {
		name, text, format string
		want               []string
		unsupported        int
	}{
		{"m3u with commas in attrs and name", "#EXTM3U\n#EXTINF:-1 tvg-id=\"a, b\" group-title=\"F1\",Fórmula 1, carrera\nacestream://" + idA + "\n#EXTINF:-1,MotoGP\nhttp://127.0.0.1:6878/ace/getstream?id=" + strings.ToUpper(idB) + "\n",
			"m3u", []string{"Fórmula 1, carrera=e381", "MotoGP=e572"}, 0},
		{"csv with header and quotes", "nombre,enlace\n\"Liga, Champions\",acestream://" + idA + "\nMotoGP," + idB + "\n", "csv", []string{"Liga, Champions=e381", "MotoGP=e572"}, 1},
		{"csv reversed columns and semicolons", "acestream://" + idA + ";Liga\n" + idB + " ; MotoGP\n", "csv", []string{"Liga=e381", "MotoGP=e572"}, 0},
		{"tab separated", "Liga\tacestream://" + idA + "\n", "csv", []string{"Liga=e381"}, 0},
		{"plain links and ids", "acestream://" + idA + "\nLiga de Campeones - http://127.0.0.1:6878/ace/manifest.m3u8?id=" + idB + "\n" + idC + "\n",
			"text", []string{"=e381", "Liga de Campeones=e572", "=1ab4"}, 0},
		{"duplicates keep the first", "A,acestream://" + idA + "\nB,acestream://" + idA + "\n", "csv", []string{"A=e381", "B=e381"}, 0},
		{"junk lines are reported", "hola\n" + idA + "\nhttp://example.com/x\n", "text", []string{"=e381"}, 2},
		{"windows line ends and BOM", "\ufeff#EXTM3U\r\n#EXTINF:-1,Liga\r\nacestream://" + idA + "\r\n", "m3u", []string{"Liga=e381"}, 0},
		{"a 64-hex id is not a content id", "x," + strings.Repeat("ab", 32) + "\n", "text", []string{}, 1},
		{"w3u as a bare station array", `[{"name":"Liga","url":"acestream://` + idA + `"}]`, "w3u", []string{"Liga=e381"}, 0},
		{"broken json falls back to lines", `{"name": "x", acestream://` + idA, "csv", []string{`{"name": "x"=e381`}, 0},
	}
	for _, c := range cases {
		p := Parse(c.text)
		got := []any{p.Format, names(p), p.Unsupported}
		want := []any{c.format, c.want, c.unsupported}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", c.name, got, want)
		}
	}
}

func TestParseLogoAndGroup(t *testing.T) {
	p := Parse("#EXTINF:-1 tvg-logo=\"https://x/l.png\" group-title=\"F1\",Name\nacestream://" + idA + "\n")
	if len(p.Entries) != 1 || p.Entries[0].Logo != "https://x/l.png" || p.Entries[0].Group != "F1" {
		t.Fatalf("%+v", p.Entries)
	}
}

// linkForms are the inputs crosscheck_test.go compares with mobile.Normalize.
var linkForms = map[string]string{
	"acestream://" + idA:                            idA,
	"http://127.0.0.1:6878/ace/getstream?id=" + idA: idA,
	"https://canalpeer.com/live/" + idA + "/":       idA,
	idA: idA,
	"http://h:6878/ace/getstream?infohash=" + idB:                InfohashPrefix + idB,
	"http://example.com/stream.m3u8":                             "",
	InfohashPrefix + idB:                                         InfohashPrefix + idB,
	"http://h:6878/ace/getstream?id=" + idA + "&infohash=" + idB: idA,
}

func TestParseLinkForms(t *testing.T) {
	for in, want := range linkForms {
		p := Parse(in)
		if want == "" {
			if len(p.Entries) != 0 || p.Unsupported != 1 {
				t.Errorf("%s: %+v", in, p)
			}
			continue
		}
		if len(p.Entries) != 1 || p.Entries[0].ID != want || p.Unsupported != 0 {
			t.Errorf("%s: %+v, want %s", in, p, want)
		}
	}
}

func TestParseKeepsDuplicatesInGroups(t *testing.T) {
	p := Parse("#EXTINF:-1 group-title=\"A\",One\nacestream://" + idA + "\n#EXTINF:-1 group-title=\"B\",Two\nacestream://" + idA + "\n#EXTINF:-1 group-title=\"A\",Three\nacestream://" + idA + "\n")
	want := []Entry{{ID: idA, Name: "One", Group: "A"}, {ID: idA, Name: "Two", Group: "B"}, {ID: idA, Name: "Three", Group: "A"}}
	if !reflect.DeepEqual(p.Entries, want) {
		t.Fatalf("%+v", p.Entries)
	}
}

func TestCleanName(t *testing.T) {
	if got := CleanName("  a\tb\n c "); got != "a b c" {
		t.Errorf("got %q", got)
	}
	if got := CleanName(strings.Repeat("x", 200)); utf8.RuneCountInString(got) != MaxName {
		t.Errorf("got %d runes", utf8.RuneCountInString(got))
	}
	if got := CleanName("ma\x00la\x1b[31m"); strings.ContainsFunc(got, func(r rune) bool { return r < 0x20 || (r >= 0x7f && r <= 0x9f) }) {
		t.Errorf("control chars in %q", got)
	}
	// Names in a parsed list are cleaned too.
	for _, e := range Parse("#EXTINF:-1," + strings.Repeat("x", 200) + "\nacestream://" + idA + "\nma\x00la\x1b[31m," + idB + "\n").Entries {
		if utf8.RuneCountInString(e.Name) > MaxName || strings.ContainsRune(e.Name, 0x1b) || strings.ContainsRune(e.Name, 0) {
			t.Errorf("name %q", e.Name)
		}
	}
}

func TestChannelID(t *testing.T) {
	if id, ok := ChannelID("https://canalpeer.com/live/" + idA); !ok || id != idA {
		t.Errorf("got %q %v", id, ok)
	}
	if id, ok := ChannelID("https://lists.example.org/playlist.m3u"); ok {
		t.Errorf("got %q", id)
	}
}
