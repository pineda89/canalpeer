// Package ssproxy builds the dialer the swarm code uses, so all its traffic
// (resolver HTTP, tracker UDP, peer TCP) can leave through a Shadowsocks server.
package ssproxy

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"canalpeer.com/core/ace"
	"golang.getoutline.org/sdk/transport"
	"golang.getoutline.org/sdk/transport/shadowsocks"
)

// New returns a direct dialer for "", or a Shadowsocks one (TCP and UDP) for
// ss://cipher:password@host:port.
// The userinfo may also be base64 (SIP002).
func New(spec string) (ace.Dialer, error) {
	if spec == "" {
		return &net.Dialer{Timeout: 10 * time.Second}, nil
	}
	u, err := url.Parse(spec)
	if err != nil || u.Scheme != "ss" || u.Host == "" || u.User == nil {
		return nil, fmt.Errorf("ssproxy: want ss://cipher:password@host:port")
	}
	cipher, password := u.User.Username(), ""
	if p, ok := u.User.Password(); ok {
		password = p
	} else if raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(cipher, "=")); err == nil {
		cipher, password, _ = strings.Cut(string(raw), ":")
	}
	key, err := shadowsocks.NewEncryptionKey(cipher, password)
	if err != nil {
		return nil, fmt.Errorf("ssproxy: %w", err)
	}
	sd, err := shadowsocks.NewStreamDialer(&transport.TCPEndpoint{Address: u.Host}, key)
	if err != nil {
		return nil, fmt.Errorf("ssproxy: %w", err)
	}
	pl, err := shadowsocks.NewPacketListener(&transport.UDPEndpoint{Address: u.Host}, key)
	if err != nil {
		return nil, fmt.Errorf("ssproxy: %w", err)
	}
	d := &ssDialer{stream: sd, packet: &transport.PacketListenerDialer{Listener: pl}}
	// Measured against a Shadowsocks server: UDP to an IP is relayed, UDP to a
	// hostname gets no answer. So hostnames are resolved here, with DNS that
	// itself goes through the tunnel (no lookups leak outside the tunnel).
	d.dns = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.packet.DialPacket(ctx, tunnelDNS)
		},
	}
	return d, nil
}

const tunnelDNS = "1.1.1.1:53"

type ssDialer struct {
	stream transport.StreamDialer
	packet transport.PacketDialer
	dns    *net.Resolver
}

func (d *ssDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4":
		return d.stream.DialStream(ctx, address)
	case "udp", "udp4":
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if net.ParseIP(host) == nil {
			ips, err := d.dns.LookupIP(ctx, "ip4", host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("ssproxy: no IPv4 address for %s", host)
			}
			address = net.JoinHostPort(ips[0].String(), port)
		}
		return d.packet.DialPacket(ctx, address)
	}
	return nil, fmt.Errorf("ssproxy: unsupported network %q", network)
}
