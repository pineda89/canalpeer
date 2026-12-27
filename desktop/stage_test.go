package main

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeStage is a stage over a fake mpv and a launcher window that always shows.
type fakeStage struct {
	*stage
	ctl      *fakeCtl
	starts   []string
	plays    []string
	focused  int // the player took the keyboard
	launcher int // the launcher took it back
	stops    int
	done     chan struct{}
	gone     *sync.Once
	shown    bool
	at       rect
	screen   rect
}

func newFakeStage() *fakeStage {
	f := &fakeStage{ctl: newFakeCtl(), shown: true, at: rect{700, 100, 320, 180}, screen: rect{0, 30, 1920, 1050}}
	f.stage = &stage{
		start: func(link string, at rect, keys func(string) bool) (*miniRun, error) {
			f.starts = append(f.starts, link)
			done, gone := make(chan struct{}), &sync.Once{}
			f.done, f.gone = done, gone
			return &miniRun{m: f.ctl, play: func(l string) { f.plays = append(f.plays, l) },
				focus: func() { f.focused++ }, done: done, stop: func() {
					f.stops++
					go func() { // mpv takes a moment to go
						time.Sleep(50 * time.Millisecond)
						gone.Do(func() { close(done) })
					}()
				}}, nil
		},
		frame: func(cssRect) (rect, rect, rect, bool, bool, bool) {
			return f.at, f.at, f.screen, f.shown, true, true
		},
		focusLauncher: func() { f.launcher++ },
	}
	return f
}

var slot = cssRect{W: 320, H: 180, DPR: 1}

func (f *fakeStage) set(prop string) []any {
	f.ctl.mu.Lock()
	defer f.ctl.mu.Unlock()
	var vals []any
	for _, c := range f.ctl.cmds {
		if c[0] == "set" && c[1] == prop {
			vals = append(vals, c[2])
		}
	}
	return vals
}

func TestStageNoneMiniFullMiniNone(t *testing.T) {
	f := newFakeStage()
	if m := f.pick("a", false, slot); m != stageMini || len(f.starts) != 1 || f.starts[0] != "a" {
		t.Fatalf("first pick: %v, starts %v", m, f.starts)
	}
	if g := f.set("geometry"); len(g) == 0 || g[len(g)-1] != "320x180+700+100" {
		t.Fatalf("geometry %v", g)
	}
	if m := f.pick("a", true, slot); m != stageFull || f.focused != 1 {
		t.Fatalf("playing row again: %v, focused %d", m, f.focused)
	}
	if len(f.plays) != 1 || f.plays[0] != "a" { // the player ignores it unless the channel failed
		t.Fatalf("playing row again must reach the player: %v", f.plays)
	}
	if fs := f.set("fullscreen"); fs[len(fs)-1] != "yes" {
		t.Fatalf("fullscreen %v", fs)
	}
	if !f.key("esc") || f.mode != stageMini || f.launcher != 2 { // once at start, once back from full
		t.Fatalf("esc in full: %v, launcher %d", f.mode, f.launcher)
	}
	if fs := f.set("fullscreen"); fs[len(fs)-1] != "no" {
		t.Fatalf("fullscreen %v", fs)
	}
	f.esc()
	if f.mode != stageNone || f.stops != 1 {
		t.Fatalf("esc in the guide: %v, stops %d", f.mode, f.stops)
	}
	f.esc() // again: nothing
	if f.stops != 1 {
		t.Fatalf("a second Esc stopped again")
	}
}

// The guide's Full screen button: only the mini goes full; with nothing playing it does nothing.
func TestStageOpFull(t *testing.T) {
	f, z := newFakeStage(), &zapContext{}
	full := func() string {
		s, ok := f.op(z, `{"op":"full"}`)
		if !ok {
			t.Fatal("not a stage op")
		}
		return s
	}
	if s := full(); !strings.Contains(s, `"mode":"none"`) || len(f.starts) != 0 {
		t.Fatalf("nothing playing: %s, starts %v", s, f.starts)
	}
	f.pick("a", false, slot)
	for range 2 { // again while full: it stays
		if s := full(); !strings.Contains(s, `"mode":"full"`) || f.focused != 1 {
			t.Fatalf("%s, focused %d", s, f.focused)
		}
	}
}

func TestStageOtherRowSwitchesTheMini(t *testing.T) {
	f := newFakeStage()
	f.pick("a", false, slot)
	if m := f.pick("b", false, slot); m != stageMini || len(f.starts) != 1 || len(f.plays) != 1 || f.plays[0] != "b" {
		t.Fatalf("%v starts %v plays %v", m, f.starts, f.plays)
	}
}

func TestStageEscTable(t *testing.T) {
	for _, c := range []struct {
		from stageMode
		key  string
		want stageMode
		took bool
	}{
		{stageFull, "esc", stageMini, true},
		{stageFull, "stop", stageMini, true},
		{stageFull, "guide", stageMini, true},
		{stageFull, "fullscreen", stageMini, true},
		{stageFull, "back60", stageFull, false}, // a zap is the player's
		{stageMini, "esc", stageNone, true},
		{stageMini, "stop", stageNone, true},
		{stageMini, "full", stageFull, true}, // the mini clicked
		{stageMini, "guide", stageFull, true},
		{stageMini, "pause", stageMini, false},
	} {
		f := newFakeStage()
		f.pick("a", false, slot)
		if c.from == stageFull {
			f.pick("a", true, slot)
		}
		if took := f.key(c.key); took != c.took || f.mode != c.want {
			t.Errorf("%v + %s: took %v, now %v; want %v, %v", c.from, c.key, took, f.mode, c.took, c.want)
		}
	}
}

func TestStageFollowsTheLauncher(t *testing.T) {
	f := newFakeStage()
	f.pick("a", false, slot)
	f.at = rect{750, 120, 320, 180}
	f.tick(f.run)
	if g := f.set("geometry"); g[len(g)-1] != "320x180+750+120" {
		t.Fatalf("moved: %v", g)
	}
	f.shown = false
	f.tick(f.run)
	if m := f.set("window-minimized"); m[len(m)-1] != "yes" {
		t.Fatalf("minimised launcher: %v", m)
	}
	f.shown = true
	f.tick(f.run)
	if m := f.set("window-minimized"); m[len(m)-1] != "no" {
		t.Fatalf("restored launcher: %v", m)
	}
}

func TestStageMpvGoneIsNone(t *testing.T) {
	f := newFakeStage()
	f.pick("a", false, slot)
	f.gone.Do(func() { close(f.done) })
	for i := 0; i < 100 && f.report(cssRect{}, false) != stageNone; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if f.report(cssRect{}, false) != stageNone {
		t.Fatal("mpv quit, the mini still plays")
	}
	if f.pick("b", false, slot); len(f.starts) != 2 {
		t.Fatalf("a new pick starts a new mpv: %v", f.starts)
	}
}

func TestStageOpPickUsesTheZapContext(t *testing.T) {
	f := newFakeStage()
	z := &zapContext{}
	pick := func(i int) map[string]string {
		b, _ := json.Marshal(map[string]any{"op": "pick", "node": "live", "index": i, "slot": slot,
			"rows": []zapRow{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}})
		out, ok := f.op(z, string(b))
		if !ok {
			t.Fatal("pick not taken")
		}
		var r map[string]string
		json.Unmarshal([]byte(out), &r)
		return r
	}
	if r := pick(0); r["mode"] != "mini" || r["name"] != "A" {
		t.Fatalf("%v", r)
	}
	if r := pick(1); r["mode"] != "mini" || r["name"] != "B" {
		t.Fatalf("%v", r)
	}
	if r := pick(1); r["mode"] != "full" {
		t.Fatalf("the playing row again: %v", r)
	}
	if _, ok := f.op(z, `{"op":"lists"}`); ok {
		t.Fatal("not a mini op")
	}
}

func TestPlayerLeavesModeKeysToTheMini(t *testing.T) {
	m := newFakeCtl()
	p := newPlayer(m, nil, "")
	var got []string
	p.keys = func(k string) bool { got = append(got, k); return k == "esc" }
	p.key("esc")
	if m.count("quit") != 0 || m.count("set", "fullscreen") != 0 || len(got) != 1 {
		t.Fatalf("the player acted on a key the mini took: %v", m.cmds)
	}
	p.key("pause")
	if m.count("cycle", "pause") != 1 {
		t.Fatal("a key the mini left was lost")
	}
}

func TestStageStopWaitsForMpv(t *testing.T) {
	for name, end := range map[string]func(*fakeStage){
		"esc in the guide":     func(f *fakeStage) { f.esc() },
		"the launcher closing": func(f *fakeStage) { f.stop() },
	} {
		f := newFakeStage()
		f.pick("a", false, slot)
		done := f.done
		end(f)
		select {
		case <-done:
		default:
			t.Errorf("%s returned with mpv still running", name)
		}
	}
}

func TestStageEscInMpvDoesNotWaitForItself(t *testing.T) {
	f := newFakeStage()
	f.pick("a", false, slot)
	f.key("esc") // on mpv's goroutine, which ends only once this returns
	select {
	case <-f.done:
		t.Fatal("the key waited for mpv to end")
	default:
	}
}

func TestMiniSocketIsNewEveryTime(t *testing.T) {
	if a, b := miniIPC("mpv"), miniIPC("mpv"); a == b {
		t.Fatalf("two minis share %s: the ending one would remove the new one's", a)
	}
}

func TestStageHidesUnderADialog(t *testing.T) {
	f := newFakeStage()
	f.pick("a", false, slot)
	f.report(slot, true)
	f.tick(f.run)
	if m := f.set("window-minimized"); m[len(m)-1] != "yes" {
		t.Fatalf("dialog open: %v", m)
	}
	f.report(slot, false)
	f.tick(f.run)
	if m := f.set("window-minimized"); m[len(m)-1] != "no" {
		t.Fatalf("dialog closed: %v", m)
	}
}

func TestStageScalesTextToTheMini(t *testing.T) {
	f := newFakeStage()
	f.pick("a", false, slot)
	f.at = rect{700, 100, 320, 180}
	f.placed = rect{}
	f.tick(f.run)
	if o := f.set("osd-scale"); len(o) == 0 || o[len(o)-1] != "1.40" {
		t.Fatalf("mini text: %v", o)
	}
	f.pick("a", true, slot)
	if o := f.set("osd-scale"); o[len(o)-1] != "1" {
		t.Fatalf("full screen text: %v", o)
	}
}

func TestStageTakesTheKeyboardBack(t *testing.T) {
	f := newFakeStage()
	f.refocus = true
	f.pick("a", false, slot)
	was := f.launcher
	f.ctl.mu.Lock()
	f.ctl.props["focused"] = true
	f.ctl.mu.Unlock()
	f.tick(f.run)
	if f.launcher != was+1 {
		t.Fatal("mpv kept the keyboard in the mini")
	}
}

func TestStageCrossesToAnotherScreen(t *testing.T) {
	f := newFakeStage()
	f.pick("a", false, slot)
	right := rect{1920, 0, 1920, 1080}
	for _, c := range []struct {
		at, screen rect
		want       []any // geometry sets on this tick
	}{
		{rect{2400, 200, 320, 180}, right, []any{"320x180+1919+200", "320x180+2400+200"}},                 // jumped right
		{rect{2500, 200, 320, 180}, right, []any{"320x180+2500+200"}},                                     // moved on the same screen
		{rect{300, 200, 320, 180}, rect{0, 30, 1920, 1050}, []any{"320x180+1601+200", "320x180+300+200"}}, // and back
	} {
		before := len(f.set("geometry"))
		f.at, f.screen = c.at, c.screen
		f.tick(f.run)
		got := f.set("geometry")[before:]
		if len(got) != len(c.want) {
			t.Fatalf("to %v: %v, want %v", c.at, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("to %v: %v, want %v", c.at, got, c.want)
			}
		}
	}
}
