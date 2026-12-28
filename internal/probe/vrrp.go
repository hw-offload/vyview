package probe

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// VRRP heartbeats are the advertisements only the ACTIVE router sends. The
// probe receives copies passively on raw IP protocol 112 sockets: it never
// joins a group, sends, or touches Keepalived.
const (
	vrrpProtocol     = 112
	vrrpMaxSenders   = 32
	vrrpMaxArrivals  = 3600 // one hour at the default 1 s interval
	vrrpMaxAddresses = 16
)

type VRRPAdvertiser struct {
	Interface  string    `json:"interface"`
	Source     string    `json:"source"`
	VRID       int       `json:"vrid"`
	Priority   int       `json:"priority"`
	Version    int       `json:"version"`
	IntervalMS int       `json:"interval_ms"`
	Addresses  []string  `json:"addresses"`
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
	// Arrivals holds receive times in Unix milliseconds, oldest first, when requested.
	Arrivals []int64 `json:"arrivals,omitempty"`
}

type VRRPSnapshot struct {
	ListeningSince time.Time        `json:"listening_since"`
	Now            time.Time        `json:"now"`
	Advertisers    []VRRPAdvertiser `json:"advertisers"`
}

type vrrpAdvert struct {
	version, vrid, priority, intervalMS int
	addresses                           []string
}

// parseVRRPAdvert accepts VRRPv2 (IPv4) and VRRPv3 advertisements.
func parseVRRPAdvert(b []byte, v6 bool) (vrrpAdvert, bool) {
	if len(b) < 8 || b[0]&0x0f != 1 || b[1] == 0 {
		return vrrpAdvert{}, false
	}
	ad := vrrpAdvert{version: int(b[0] >> 4), vrid: int(b[1]), priority: int(b[2])}
	switch {
	case ad.version == 3:
		ad.intervalMS = (int(b[4]&0x0f)<<8 | int(b[5])) * 10
	case ad.version == 2 && !v6:
		ad.intervalMS = int(b[5]) * 1000
	default:
		return vrrpAdvert{}, false
	}
	size := 4
	if v6 {
		size = 16
	}
	count := int(b[3])
	if ad.intervalMS <= 0 || len(b) < 8+count*size {
		return vrrpAdvert{}, false
	}
	for i := range min(count, vrrpMaxAddresses) {
		addr, _ := netip.AddrFromSlice(b[8+i*size : 8+(i+1)*size])
		ad.addresses = append(ad.addresses, addr.String())
	}
	return ad, true
}

type vrrpKey struct {
	ifindex, vrid int
	source        netip.Addr
}

type vrrpSender struct {
	VRRPAdvertiser
	arrivals []int64 // ring buffer
	next     int
}

type vrrpListener struct {
	mu      sync.Mutex
	since   time.Time
	senders map[vrrpKey]*vrrpSender
	ifName  func(int) string
}

func newVRRPListener(now time.Time) *vrrpListener {
	return &vrrpListener{since: now, senders: make(map[vrrpKey]*vrrpSender), ifName: func(index int) string {
		if iface, err := net.InterfaceByIndex(index); err == nil {
			return iface.Name
		}
		return strconv.Itoa(index)
	}}
}

// record keeps one advertisement. RFC 9568 requires a hop limit of 255, which
// also rejects anything forwarded from off-link.
func (l *vrrpListener) record(ifindex, hopLimit int, source netip.Addr, payload []byte, now time.Time) {
	if hopLimit != 255 || !source.IsValid() {
		return
	}
	ad, ok := parseVRRPAdvert(payload, source.Is6())
	if !ok {
		return
	}
	key := vrrpKey{ifindex, ad.vrid, source}
	l.mu.Lock()
	defer l.mu.Unlock()
	sender := l.senders[key]
	if sender == nil {
		if len(l.senders) >= vrrpMaxSenders {
			var oldest vrrpKey
			for k, s := range l.senders {
				if oldest == (vrrpKey{}) || s.LastSeen.Before(l.senders[oldest].LastSeen) {
					oldest = k
				}
			}
			delete(l.senders, oldest)
		}
		sender = &vrrpSender{VRRPAdvertiser: VRRPAdvertiser{
			Interface: l.ifName(ifindex), Source: source.String(), VRID: ad.vrid, FirstSeen: now,
		}}
		l.senders[key] = sender
	}
	sender.Priority, sender.Version, sender.IntervalMS, sender.Addresses = ad.priority, ad.version, ad.intervalMS, ad.addresses
	sender.LastSeen = now
	if len(sender.arrivals) < vrrpMaxArrivals {
		sender.arrivals = append(sender.arrivals, now.UnixMilli())
	} else {
		sender.arrivals[sender.next] = now.UnixMilli()
		sender.next = (sender.next + 1) % vrrpMaxArrivals
	}
}

// snapshot returns every sender; with since > 0 it adds arrivals after since (Unix ms).
func (l *vrrpListener) snapshot(since int64, now time.Time) VRRPSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := VRRPSnapshot{ListeningSince: l.since, Now: now, Advertisers: make([]VRRPAdvertiser, 0, len(l.senders))}
	for _, sender := range l.senders {
		ad := sender.VRRPAdvertiser
		ad.Addresses = slices.Clone(ad.Addresses)
		if since > 0 {
			for i := range sender.arrivals {
				if at := sender.arrivals[(sender.next+i)%len(sender.arrivals)]; at > since {
					ad.Arrivals = append(ad.Arrivals, at)
				}
			}
		}
		out.Advertisers = append(out.Advertisers, ad)
	}
	slices.SortFunc(out.Advertisers, func(a, b VRRPAdvertiser) int {
		if a.Interface != b.Interface {
			return cmp.Compare(a.Interface, b.Interface)
		}
		if a.VRID != b.VRID {
			return a.VRID - b.VRID
		}
		return netip.MustParseAddr(a.Source).Compare(netip.MustParseAddr(b.Source))
	})
	return out
}

// startVRRPListener opens the IPv4 and IPv6 receivers; it returns nil when neither opens.
func startVRRPListener(ctx context.Context) *vrrpListener {
	l := newVRRPListener(time.Now())
	opened := false
	var listen net.ListenConfig
	if c, err := listen.ListenPacket(ctx, "ip4:"+strconv.Itoa(vrrpProtocol), "0.0.0.0"); err == nil {
		p := ipv4.NewPacketConn(c)
		if p.SetControlMessage(ipv4.FlagInterface|ipv4.FlagTTL, true) == nil {
			opened = true
			go l.serve(ctx, c, func(buf []byte) (int, int, int, net.Addr, error) {
				n, cm, src, err := p.ReadFrom(buf)
				if cm == nil {
					return n, 0, 0, src, err
				}
				return n, cm.IfIndex, cm.TTL, src, err
			})
		} else {
			_ = c.Close()
		}
	}
	if c, err := listen.ListenPacket(ctx, "ip6:"+strconv.Itoa(vrrpProtocol), "::"); err == nil {
		p := ipv6.NewPacketConn(c)
		if p.SetControlMessage(ipv6.FlagInterface|ipv6.FlagHopLimit, true) == nil {
			opened = true
			go l.serve(ctx, c, func(buf []byte) (int, int, int, net.Addr, error) {
				n, cm, src, err := p.ReadFrom(buf)
				if cm == nil {
					return n, 0, 0, src, err
				}
				return n, cm.IfIndex, cm.HopLimit, src, err
			})
		} else {
			_ = c.Close()
		}
	}
	if !opened {
		return nil
	}
	return l
}

func (l *vrrpListener) serve(ctx context.Context, c net.PacketConn, read func([]byte) (int, int, int, net.Addr, error)) {
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	buf := make([]byte, 1500)
	for {
		n, ifindex, hopLimit, src, err := read(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		ipAddr, ok := src.(*net.IPAddr)
		if !ok {
			continue
		}
		addr, ok := netip.AddrFromSlice(ipAddr.IP)
		if !ok {
			continue
		}
		l.record(ifindex, hopLimit, addr.Unmap(), buf[:n], time.Now())
	}
}
