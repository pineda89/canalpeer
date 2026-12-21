package main

import (
	"encoding/json"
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
	shown    bool
	at       rect
}

func newFakeStage() *fakeStage {
	f := &fakeStage{ctl: newFakeCtl(), shown: true, at: rect{700, 100, 320, 180}}
	f.stage = &stage{
		start: func(link string, at rect, keys func(string) bool) (*miniRun, error) {
			f.starts = append(f.starts, link)
			f.done = make(chan struct{})
			return &miniRun{m: f.ctl, play: func(l string) { f.plays = append(f.plays, l) },
				focus: func() { f.focused++ }, stop: func() { f.stops++ }, done: f.done}, nil
		},
		frame: func(cssRect) (rect, rect, bool, bool, bool) {
			return f.at, f.at, f.shown, true, true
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
	close(f.done)
	for i := 0; i < 100 && f.report(cssRect{}) != stageNone; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if f.report(cssRect{}) != stageNone {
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
