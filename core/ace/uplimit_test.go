package ace

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"canalpeer.com/core/uplimit"
)

// setLevel sets the process-wide upload level for this test and restores
// "unlimited" after it; uplimit is global, so these tests never run in parallel.
func setLevel(t *testing.T, l string) {
	t.Helper()
	uplimit.Set(l)
	t.Cleanup(func() { uplimit.Set("unlimited") })
}

// runFloodPeer downloads from a fake peer that floods us with REQUESTs, until
// the test ends.
func runFloodPeer(t *testing.T) (*fakePeer, *liveSource, *collector) {
	t.Helper()
	src := newLiveSource(testPieceLen, testChunkLen, 600)
	fp := startFakePeer(t, src, fakePeerOpts{infohash: testIH, flood: true})
	out := &collector{}
	coord := NewCoordinator(out.write, testPieceLen, testChunkLen, PieceSigLen, fastTuning())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { RunPeer(ctx, &net.Dialer{}, fp.addr(), testPeerConfig(t, testIH), coord); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return fp, src, out
}

func TestUploadThrottled(t *testing.T) {
	setLevel(t, "0.5")
	fp, _, _ := runFloodPeer(t)
	time.Sleep(3 * time.Second)
	got := fp.pieceBytes.Load()
	if max := int64(62500*3 + uplimit.Burst); got > max {
		t.Fatalf("peer received %d PIECE bytes in 3s at 0.5 Mbps, want <= %d", got, max)
	}
	if got < 62500 { // the flood was answered at all: the bound above is not vacuous
		t.Fatalf("peer received only %d PIECE bytes", got)
	}
}

func TestThrottledUploadNeverBlocksDownload(t *testing.T) {
	setLevel(t, "0.5")
	fp, src, out := runFloodPeer(t)
	// A read loop waiting on our 0.5 Mbps uplink would take a few messages a
	// second; the live rate (50 pieces/s) needs it to keep reading.
	want := 100 * (testPieceLen - PieceSigLen)
	out.waitFor(t, want, 10*time.Second)
	src.assertContiguous(t, out.bytes(), want)
	if n := fp.pieceBytes.Load(); n == 0 {
		t.Fatal("no upload at all: the throttled path was not exercised")
	}
}

func TestOffSendsNoHaveAndNoPiece(t *testing.T) {
	setLevel(t, "off")
	src := newLiveSource(testPieceLen, testChunkLen, 600)
	seeder := startFakePeer(t, src, fakePeerOpts{infohash: testIH})
	l := startLeech(t, leechOpts{})
	sw := startUploadSwarm(t, seeder.addr(), l.addr())

	l.waitFor(t, "pieces played", func() bool { return sw.coord.Stats().Played > src.first+3 })
	n := sw.coord.Stats().Played - 1
	l.send(t, BuildMessage(MsgInterested, nil))
	l.send(t, BuildRequest(n, 0))
	l.send(t, BuildMessage(MsgInterested, nil)) // the second UNCHOKE means the request was read
	l.waitFor(t, "second UNCHOKE", func() bool { return len(l.received(MsgUnchoke)) == 2 })
	time.Sleep(700 * time.Millisecond) // two haveLoop ticks (300ms)
	if p, h := len(l.received(MsgPiece)), len(l.received(MsgHave)); p != 0 || h != 0 {
		t.Fatalf("off: sent %d PIECEs and %d HAVEs", p, h)
	}

	uplimit.Set("unlimited")
	l.waitFor(t, "HAVE after unlimited", func() bool { return len(l.received(MsgHave)) > 0 })
	h := int64(binary.BigEndian.Uint64(l.received(MsgHave)[0]))
	if h <= n {
		t.Fatalf("first HAVE %d is not a piece completed after the switch (played %d before)", h, n)
	}
	l.send(t, BuildRequest(h, 0))
	l.waitFor(t, "PIECE after unlimited", func() bool { return len(l.received(MsgPiece)) > 0 })
}

func TestOffDuringWaitSendsNothing(t *testing.T) {
	setLevel(t, "0.5")
	src := newLiveSource(testPieceLen, testChunkLen, 600)
	seeder := startFakePeer(t, src, fakePeerOpts{infohash: testIH})
	l := startLeech(t, leechOpts{})
	sw := startUploadSwarm(t, seeder.addr(), l.addr())
	l.waitFor(t, "pieces played", func() bool { return sw.coord.Stats().Played > src.first+3 })
	n := sw.coord.Stats().Played - 1

	// Spend the bucket and ~2s more, so the PIECE below waits on the limiter.
	for range 3 {
		uplimit.Limiter().ReserveN(time.Now(), uplimit.Burst)
	}
	l.send(t, BuildRequest(n, 0))
	time.Sleep(300 * time.Millisecond)
	uplimit.Set("off")
	time.Sleep(3 * time.Second) // past when the wait would have ended
	if p := len(l.received(MsgPiece)); p != 0 {
		t.Fatalf("%d PIECEs sent after switching off mid-wait", p)
	}

	uplimit.Set("unlimited") // the connection survived: new requests are answered
	l.send(t, BuildMessage(MsgInterested, nil))
	l.waitFor(t, "UNCHOKE", func() bool { return len(l.received(MsgUnchoke)) > 0 })
	l.send(t, BuildRequest(sw.coord.Stats().Played-1, 0))
	l.waitFor(t, "PIECE after unlimited", func() bool { return len(l.received(MsgPiece)) > 0 })
}
