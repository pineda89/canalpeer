package mobile

import (
	"testing"
	"time"
)

// stopped is a harness whose broadcast stops after it played: peers stay
// connected and handshaken, the edge (Front+10) never moves, no bytes arrive.
func stopped() *harness {
	return &harness{dialed: 30, handshook: 5, switchAfter: 50 * time.Millisecond, stoppedAfter: 300 * time.Millisecond}
}

func TestStoppedBroadcastIsReportedAndNotRestarted(t *testing.T) {
	h := stopped()
	s := mustStart(t, h.deps(100*time.Millisecond, time.Minute))
	h.runner(t, 0).cfg.Out([]byte("a"))
	waitPhase(t, s, "playing")
	waitPhase(t, s, "stalled")
	n := h.swarms()
	noMoreSwarms(t, h, n) // several stallAfter periods: the swarm is kept
	if st := s.Status(); st.Phase != "stalled" || st.Outbound != "direct" {
		t.Fatalf("status %+v", st)
	}
	if warpCalls, switches, _ := h.counts(); warpCalls != 0 || switches != 0 {
		t.Fatalf("connected peers with no data: warp asked %d times, switched %d", warpCalls, switches)
	}
}

func TestStoppedBroadcastResumesWithBytes(t *testing.T) {
	h := stopped()
	s := mustStart(t, h.deps(100*time.Millisecond, time.Minute))
	h.runner(t, 0).cfg.Out([]byte("a"))
	waitPhase(t, s, "stalled")
	h.runner(t, h.swarms()-1).cfg.Out([]byte("b"))
	waitPhase(t, s, "playing")
}

// New pieces advertised but not yet received: the swarm is replaced as for
// any other stall, and plays again.
func TestStoppedBroadcastRestartsWhenPiecesAdvance(t *testing.T) {
	h := stopped()
	s := mustStart(t, h.deps(100*time.Millisecond, time.Minute))
	h.runner(t, 0).cfg.Out([]byte("a"))
	waitPhase(t, s, "stalled")
	n := h.swarms()
	h.mu.Lock()
	h.front += 5
	h.mu.Unlock()
	waitPhase(t, s, "reconnecting")
	h.runner(t, n).cfg.Out([]byte("b"))
	waitPhase(t, s, "playing")
}

// No peer connected is a network problem, not a stopped broadcast.
func TestNoPeersConnectedKeepsReconnecting(t *testing.T) {
	h := stopped()
	h.gone = true
	s := mustStart(t, h.deps(100*time.Millisecond, time.Minute))
	h.runner(t, 0).cfg.Out([]byte("a"))
	waitPhase(t, s, "playing")
	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		if st := s.Status(); st.Phase == "stalled" {
			t.Fatalf("stalled with no peer connected: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if h.swarms() < 3 {
		t.Fatalf("%d swarms: no reconnects", h.swarms())
	}
}

// Stale peers can fill the pool while the broadcast goes on elsewhere: a
// stalled swarm is still replaced, slowly, with the status kept and no move to
// WARP even when the fresh swarm finds no handshake.
func TestStalledSwarmReplacedAtSlowPace(t *testing.T) {
	h := stopped()
	d := h.deps(100*time.Millisecond, time.Minute)
	d.stoppedRestart = 300 * time.Millisecond
	s := mustStart(t, d)
	h.runner(t, 0).cfg.Out([]byte("a"))
	waitPhase(t, s, "stalled")
	n := h.swarms()
	h.runner(t, n)
	h.mu.Lock()
	h.handshook = 0 // the fresh swarm meets the switch rule's conditions
	h.mu.Unlock()
	if st := s.Status(); st.Phase != "stalled" {
		t.Fatalf("status %+v", st)
	}
	time.Sleep(200 * time.Millisecond)
	if warpCalls, switches, _ := h.counts(); warpCalls != 0 || switches != 0 {
		t.Fatalf("warp asked %d times, switched %d", warpCalls, switches)
	}
}
