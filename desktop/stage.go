package main

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// The guide's mini video: one mpv window, borderless and floating over the
// launcher's mini slot (mpv cannot be put inside the web view), that goes full
// screen and comes back. The launcher keeps the keyboard while it is small.

type stageMode int

const (
	stageNone stageMode = iota // no video
	stageMini                  // small, over the guide's slot
	stageFull                  // full screen, with the keyboard
)

func (m stageMode) String() string { return [...]string{"none", "mini", "full"}[m] }

// rect is a window rectangle in the units mpv's --geometry takes.
type rect struct{ X, Y, W, H int }

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (r rect) geometry() string { return fmt.Sprintf("%dx%d+%d+%d", r.W, r.H, r.X, r.Y) }

// cssRect is the mini slot as the page measures it: CSS pixels inside the
// web view, and the page's devicePixelRatio.
type cssRect struct{ X, Y, W, H, DPR float64 }

// windowFrame is the launcher window as the mini needs it: where the slot is
// on screen (start for mpv's --geometry, move for setting it later), the
// visible area of the window's screen in move's units (zero where unknown),
// whether the window shows (not minimised or hidden) and whether it has the
// keyboard. !ok when there is no window to measure.
type windowFrame func(slot cssRect) (start, move, screen rect, shown, active, ok bool)

// miniRun is one mpv started for the mini.
type miniRun struct {
	m     mpvCtl
	play  func(link string) // another channel in the same mpv
	focus func()            // the player window takes the keyboard
	stop  func()            // ends mpv; done closes once it is gone
	done  <-chan struct{}
}

// wait is until mpv is gone, at most 2 s (a stuck one is killed by then).
func (r *miniRun) wait() {
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
	}
}

// stage is the mini/full state machine. keys are mpv's (the player's
// goroutine); pick, esc and report the page's; tick a ticker's.
type stage struct {
	start         func(link string, at rect, keys func(k string) bool) (*miniRun, error)
	frame         windowFrame
	focusLauncher func()
	refocus       bool // mpv may take the keyboard by itself (Windows, X11): the launcher takes it back

	mu     sync.Mutex
	mode   stageMode
	run    *miniRun
	slot   cssRect
	placed rect // what mpv was last told, while small
	hidden bool
	ontop  bool
	settle time.Time // until then the mini is placed again on every tick: leaving full screen animates
	cover  bool      // a dialog of the launcher is open: the mini must not sit over it
	screen rect      // the visible area of the screen mpv's window is on
}

// pick is a channel row chosen in the guide (a click or Enter). playing: it is
// the row playing now. Nothing plays: the mini starts; the playing row: full
// screen; another row: the mini switches to it. none: no mini could start.
func (s *stage) pick(id string, playing bool, slot cssRect) stageMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.slot = slot
	switch {
	case s.mode == stageNone:
		start, move, screen, _, _, ok := s.frame(slot)
		if !ok || slot.W <= 0 {
			return s.mode
		}
		run, err := s.start(id, start, s.key)
		if err != nil {
			return s.mode
		}
		s.run, s.mode, s.placed, s.hidden, s.ontop, s.screen = run, stageMini, move, false, true, screen
		run.m.command("set", "geometry", move.geometry()) // --geometry counts from mpv's screen, this from the main one
		s.tellMini()
		s.focusLauncher() // where mpv cannot be told not to take the keyboard (Windows, X11)
		go s.watch(run)
		go s.follow(run)
	case playing:
		s.run.play(id) // retries it if it failed, else nothing
		s.full()
	default:
		s.run.play(id)
	}
	return s.mode
}

// esc is Esc in the guide: the mini stops; without one it does nothing.
func (s *stage) esc() {
	s.mu.Lock()
	var run *miniRun
	if s.mode == stageMini {
		run = s.end()
	}
	s.mu.Unlock()
	if run != nil {
		run.wait() // unlocked: mpv's last keys may be waiting for the lock
	}
}

// report is the page's latest measure of the slot, and whether a dialog
// covers the page; the mode is its answer.
func (s *stage) report(slot cssRect, cover bool) stageMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot.W > 0 {
		s.slot = slot
	}
	s.cover = cover
	return s.mode
}

// stop ends the video, whatever the mode: the launcher is going away.
func (s *stage) stop() {
	s.mu.Lock()
	var run *miniRun
	if s.mode != stageNone {
		run = s.end()
	}
	s.mu.Unlock()
	if run != nil {
		run.wait()
	}
}

// key takes mpv's keys that move between the modes; false leaves the key to the player.
func (s *stage) key(k string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.mode == stageFull && (k == "esc" || k == "stop" || k == "guide" || k == "fullscreen"):
		s.mini()
	case s.mode == stageMini && (k == "esc" || k == "stop"):
		s.end() // no wait: this is mpv's own goroutine
	case s.mode == stageMini && (k == "guide" || k == "fullscreen" || k == "full"):
		s.full() // the mini clicked, or Enter while it has the keyboard
	case k == "vpn-state": // the controls just loaded: tell them the size too
		s.tellMini()
		return false
	default:
		return false
	}
	return true
}

func (s *stage) full() {
	s.mode = stageFull
	s.tellMini()
	s.run.m.command("set", "osd-scale", "1")
	s.run.m.command("set", "ontop", "no") // other windows above it again once it is left
	s.run.m.command("set", "fullscreen", "yes")
	s.run.focus()
}

func (s *stage) mini() {
	s.mode = stageMini
	s.run.m.command("set", "fullscreen", "no")
	s.settle = time.Now().Add(1500 * time.Millisecond)
	s.place(true)
	s.ontop = true // the launcher is taking the keyboard: the mini must stay above it
	s.run.m.command("set", "ontop", "yes")
	s.tellMini()
	s.focusLauncher()
}

// end stops mpv and returns its run, for the caller to wait on once unlocked.
func (s *stage) end() *miniRun {
	run := s.run
	s.mode, s.run = stageNone, nil
	run.stop()
	return run
}

func (s *stage) tellMini() {
	if s.run != nil {
		s.run.m.command("script-message", "canalpeer-mini", yesNo(s.mode == stageMini))
	}
}

// place puts the mini over the slot, out of sight with the launcher and
// above other windows only while the launcher has the keyboard.
func (s *stage) place(force bool) {
	_, move, screen, shown, active, ok := s.frame(s.slot)
	if !ok {
		return
	}
	m := s.run.m
	shown = shown && !s.cover
	if shown == s.hidden || force {
		s.hidden = !shown
		m.command("set", "window-minimized", yesNo(s.hidden))
	}
	if shown && screen != s.screen && screen != (rect{}) && s.screen != (rect{}) {
		// macOS keeps a moved window touching the screen it is on: a jump to
		// another one goes through a rect still touching it but mostly off it.
		m.command("set", "geometry", bridge(move, s.screen).geometry())
		force = true
	}
	if shown {
		s.screen = screen
	}
	if shown && (move != s.placed || force) {
		s.placed = move
		m.command("set", "geometry", move.geometry())
		// mpv scales its text to 720 lines: about 14 px in the mini, whatever its size.
		m.command("set", "osd-scale", fmt.Sprintf("%.2f", max(1, 252/float64(max(move.H, 1)))))
	}
	if active != s.ontop || force {
		s.ontop = active
		m.command("set", "ontop", yesNo(active))
	}
}

// bridge is t moved the least for it to keep touching screen o (mpv's
// constrainFrameRect: a column or row of it on o, its top not above o's).
func bridge(t, o rect) rect {
	t.X = min(max(t.X, o.X-t.W+1), o.X+o.W-1)
	t.Y = min(max(t.Y, o.Y), o.Y+o.H-1)
	return t
}

// tick follows the launcher window while the video is small.
func (s *stage) tick(run *miniRun) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == run && s.mode == stageMini {
		s.place(time.Now().Before(s.settle))
		if f, _ := run.m.get("focused"); s.refocus && f == true {
			s.focusLauncher()
		}
	}
}

func (s *stage) follow(run *miniRun) {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-run.done:
			return
		case <-t.C:
			s.tick(run)
		}
	}
}

// watch notices mpv gone on its own (its Quit): no video any more.
func (s *stage) watch(run *miniRun) {
	<-run.done
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == run {
		s.mode, s.run = stageNone, nil
	}
}

// op answers the page's requests about the mini (through window.cpLists):
// pick, full, esc and stage (the slot's measure, polled); false for any other op.
// The answer is the mode and the playing row, for the page to follow zaps.
func (s *stage) op(z *zapContext, req string) (string, bool) {
	var r struct {
		Op    string   `json:"op"`
		Node  string   `json:"node"`
		Rows  []zapRow `json:"rows"`
		Index int      `json:"index"`
		Slot  cssRect  `json:"slot"`
		Cover bool     `json:"cover"`
	}
	if json.Unmarshal([]byte(req), &r) != nil {
		return "", false
	}
	var m stageMode
	switch r.Op {
	case "pick":
		if r.Index < 0 || r.Index >= len(r.Rows) {
			return errJSON("bad_request"), true
		}
		id := r.Rows[r.Index].ID
		playing := z.playing().ID == id
		z.set(r.Node, r.Rows, r.Index)
		m = s.pick(id, playing, r.Slot)
	case "full":
		s.key("full") // as the mini clicked
		m = s.report(cssRect{}, r.Cover)
	case "esc":
		s.esc()
		m = s.report(cssRect{}, r.Cover)
	case "stage":
		m = s.report(r.Slot, r.Cover)
	default:
		return "", false
	}
	row := z.playing()
	b, _ := json.Marshal(map[string]string{"mode": m.String(), "nav": z.nav(), "name": row.Name})
	return string(b), true
}
