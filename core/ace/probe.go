package ace

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// ProbeResult is how a channel looks from its swarm right now.
type ProbeResult struct {
	// Real counts peers that completed the handshake and stated a live window.
	// Trackers list many dead peers (~98% never answer, measured), so their
	// count means nothing.
	Real int
	// Online means at least one peer delivered a valid chunk when asked.
	Online bool
}

// Probe joins a channel's swarm for up to window to measure it, without
// playing it: it dials up to maxPeers advertised peers at once, and asks each
// one that unchokes for a single chunk.
func Probe(ctx context.Context, d Dialer, desc Descriptor, window time.Duration, maxPeers int) (ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, window)
	defer cancel()
	peerID := NewPeerID()
	peers, err := AnnounceAll(ctx, d, desc.Trackers, desc.InfoHash, peerID, 8621, 200)
	if err != nil && len(peers) == 0 {
		return ProbeResult{}, err
	}
	if len(peers) > maxPeers {
		peers = peers[:maxPeers]
	}
	_, key, _ := ed25519.GenerateKey(nil)
	var real atomic.Int64
	var online atomic.Bool
	var wg sync.WaitGroup
	for _, p := range peers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			isReal, gotChunk := probePeer(ctx, d, p, desc, peerID, key)
			if isReal {
				real.Add(1)
			}
			if gotChunk {
				online.Store(true)
			}
		}()
	}
	wg.Wait()
	return ProbeResult{Real: int(real.Load()), Online: online.Load()}, nil
}

func probePeer(ctx context.Context, d Dialer, addr netip.AddrPort, desc Descriptor, peerID [20]byte, key ed25519.PrivateKey) (isReal, gotChunk bool) {
	conn, err := d.DialContext(ctx, "tcp", addr.String())
	if err != nil {
		return false, false
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if _, err := conn.Write(BuildHandshake(desc.InfoHash, peerID)); err != nil {
		return false, false
	}
	hsBuf := make([]byte, HandshakeLen)
	if _, err := io.ReadFull(conn, hsBuf); err != nil {
		return false, false
	}
	if hs, err := ParseHandshake(hsBuf); err != nil || hs.Protocol != PSTR || hs.InfoHash != desc.InfoHash {
		return false, false
	}
	ext, err := BuildExtHandshake(8621, net.IP(addr.Addr().AsSlice()), key)
	if err != nil {
		return false, false
	}
	conn.Write(append(BuildMessage(MsgExtended, ext), BuildMessage(MsgInterested, nil)...))
	var max int64 = -1
	unchoked, requested := false, false
	for {
		id, payload, err := ReadMessage(conn, MaxMessageLen)
		if err != nil {
			return isReal, false
		}
		switch id {
		case MsgExtended:
			if len(payload) > 0 && payload[0] == 0 {
				if v, err := Decode(payload[1:]); err == nil {
					d, _ := v.(map[string]any)
					mi, _ := d["mi"].(map[string]any)
					if mx, ok := dictInt(mi, "max_piece"); ok && mx >= 0 {
						max = mx
						isReal = true
					}
				}
			}
		case MsgHave:
			if pi, err := ParseHave(payload); err == nil && pi > max {
				max, isReal = pi, true
			}
		case MsgUnchoke:
			unchoked = true
		case MsgPiece:
			if pc, err := ParsePiece(payload); err == nil && int64(len(pc.Data)) == desc.ChunkLength {
				return true, true
			}
		}
		if unchoked && isReal && !requested {
			if _, err := conn.Write(BuildRequest(max, 0)); err != nil {
				return isReal, false
			}
			requested = true
		}
	}
}

func (r ProbeResult) String() string { return fmt.Sprintf("real=%d online=%v", r.Real, r.Online) }
