package ace

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestProbeCountsRealPeersAndDetectsServing(t *testing.T) {
	src := newLiveSource(testPieceLen, testChunkLen, 400)
	serving := startFakePeer(t, src, fakePeerOpts{infohash: testIH})
	silent := startFakePeer(t, src, fakePeerOpts{infohash: testIH, startChoked: time.Hour}) // real, never serves
	wrong := startFakePeer(t, src, fakePeerOpts{infohash: [20]byte{7}})
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := netip.MustParseAddrPort(dead.Addr().String())
	dead.Close()
	desc := Descriptor{InfoHash: testIH, PieceLength: testPieceLen, ChunkLength: testChunkLen}

	desc.Trackers = []string{startFakeTracker(t, serving.addr(), silent.addr(), wrong.addr(), deadAddr).url()}
	r, err := Probe(context.Background(), &net.Dialer{}, desc, 2*time.Second, 40)
	if err != nil || r.Real != 2 || !r.Online {
		t.Fatalf("%v %v (want real=2 online)", r, err)
	}

	desc.Trackers = []string{startFakeTracker(t, silent.addr(), deadAddr).url()}
	r, err = Probe(context.Background(), &net.Dialer{}, desc, time.Second, 40)
	if err != nil || r.Real != 1 || r.Online {
		t.Fatalf("%v %v (want real=1 offline)", r, err)
	}
}

func TestProbeRespectsItsWindow(t *testing.T) {
	src := newLiveSource(testPieceLen, testChunkLen, 400)
	silent := startFakePeer(t, src, fakePeerOpts{infohash: testIH, startChoked: time.Hour})
	desc := Descriptor{InfoHash: testIH, PieceLength: testPieceLen, ChunkLength: testChunkLen,
		Trackers: []string{startFakeTracker(t, silent.addr()).url()}}
	start := time.Now()
	Probe(context.Background(), &net.Dialer{}, desc, 500*time.Millisecond, 40)
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Fatalf("probe overran its window: %v", took)
	}
}

type refusingDialer struct{}

func (refusingDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("refused by test dialer")
}

func TestProbeUsesOnlyTheDialer(t *testing.T) {
	src := newLiveSource(testPieceLen, testChunkLen, 400)
	peer := startFakePeer(t, src, fakePeerOpts{infohash: testIH})
	tracker := startFakeTracker(t, peer.addr())
	desc := Descriptor{InfoHash: testIH, PieceLength: testPieceLen, ChunkLength: testChunkLen,
		Trackers: []string{tracker.url()}}
	r, _ := Probe(context.Background(), refusingDialer{}, desc, time.Second, 40)
	if r != (ProbeResult{}) {
		t.Fatalf("got %v, want zero result", r)
	}
	time.Sleep(50 * time.Millisecond) // let any stray datagram or connection land
	peer.connectionsMu.Lock()
	conns := len(peer.conns)
	peer.connectionsMu.Unlock()
	if n := tracker.packets.Load(); n != 0 || conns != 0 {
		t.Fatalf("bypassed the dialer: tracker saw %d packets, peer saw %d connections", n, conns)
	}
}
