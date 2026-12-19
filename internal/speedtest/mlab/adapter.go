package mlab

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"sync"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/netutil"
	"github.com/m-lab/ndt7-client-go"
	"github.com/m-lab/ndt7-client-go/spec"
)

type clientOptions struct {
	download   bool
	upload     bool
	server     string
	serviceURL *url.URL
	locator    ndt7.Locator
	ipVersion  string
	sourceIP   netip.Addr
	version    string
}

type measurementClient interface {
	StartDownload(context.Context) (<-chan spec.Measurement, error)
	StartUpload(context.Context) (<-chan spec.Measurement, error)
	ServerFQDN() string
}

type directionConnTrackerKey struct{}

type directionConnTracker struct {
	ctx    context.Context
	mu     sync.Mutex
	closed bool
	conns  map[*trackedConn]struct{}
}

func newDirectionConnTracker(ctx context.Context) (*directionConnTracker, func() bool) {
	tracker := &directionConnTracker{
		ctx:   ctx,
		conns: make(map[*trackedConn]struct{}),
	}
	stop := context.AfterFunc(ctx, tracker.closeAll)
	return tracker, stop
}

func (t *directionConnTracker) track(conn net.Conn) (net.Conn, error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		_ = conn.Close()
		if err := t.ctx.Err(); err != nil {
			return nil, err
		}
		return nil, net.ErrClosed
	}
	wrapped := &trackedConn{Conn: conn, tracker: t}
	t.conns[wrapped] = struct{}{}
	t.mu.Unlock()
	return wrapped, nil
}

func (t *directionConnTracker) untrack(conn *trackedConn) {
	t.mu.Lock()
	delete(t.conns, conn)
	t.mu.Unlock()
}

func (t *directionConnTracker) closeAll() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	conns := make([]*trackedConn, 0, len(t.conns))
	for conn := range t.conns {
		conns = append(conns, conn)
	}
	clear(t.conns)
	t.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

type trackedConn struct {
	net.Conn
	tracker  *directionConnTracker
	once     sync.Once
	closeErr error
}

func (c *trackedConn) Close() error {
	c.once.Do(func() {
		c.tracker.untrack(c)
		c.closeErr = c.Conn.Close()
	})
	return c.closeErr
}

type officialClient struct {
	client     *ndt7.Client
	serviceURL *url.URL
}

func newOfficialClient(options clientOptions) (measurementClient, error) {
	client := ndt7.NewClient(applicationName, options.version)
	client.Scheme = "wss"
	client.Dialer.HandshakeTimeout = ndt7.DefaultWebSocketHandshakeTimeout
	// Keep normal roots and hostname verification; no plaintext or no-verify path exists.
	client.Dialer.TLSClientConfig = nil
	client.Dialer.NetDialTLSContext = nil
	if options.locator != nil {
		client.Locate = options.locator
	}
	if options.server != "" {
		client.Server = options.server
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if options.sourceIP.IsValid() {
		dialer.LocalAddr = &net.TCPAddr{IP: net.IP(options.sourceIP.Unmap().AsSlice())}
	}
	client.Dialer.NetDialContext = func(dialCtx context.Context, network, address string) (net.Conn, error) {
		conn, err := netutil.SafeDialContext(dialer, dialNetwork(options.ipVersion, options.sourceIP, network))(dialCtx, network, address)
		if err != nil {
			return nil, err
		}
		if tracker, ok := dialCtx.Value(directionConnTrackerKey{}).(*directionConnTracker); ok && tracker != nil {
			return tracker.track(conn)
		}
		return conn, nil
	}

	wrapped := &officialClient{client: client}
	if options.serviceURL != nil {
		copyOfURL := *options.serviceURL
		wrapped.serviceURL = &copyOfURL
	}
	return wrapped, nil
}

func (c *officialClient) startDirection(ctx context.Context, start func(context.Context) (<-chan spec.Measurement, error)) (<-chan spec.Measurement, error) {
	tracker, stop := newDirectionConnTracker(ctx)
	trackedCtx := context.WithValue(ctx, directionConnTrackerKey{}, tracker)
	channel, err := start(trackedCtx)
	if err != nil {
		stop()
		tracker.closeAll()
		return nil, err
	}
	return channel, nil
}

func (c *officialClient) StartDownload(ctx context.Context) (<-chan spec.Measurement, error) {
	if c.serviceURL != nil {
		custom := *c.serviceURL
		custom.Path = "/ndt/v7/download"
		custom.RawPath = ""
		c.client.ServiceURL = &custom
	}
	return c.startDirection(ctx, c.client.StartDownload)
}

func (c *officialClient) StartUpload(ctx context.Context) (<-chan spec.Measurement, error) {
	if c.serviceURL != nil {
		custom := *c.serviceURL
		custom.Path = "/ndt/v7/upload"
		custom.RawPath = ""
		c.client.ServiceURL = &custom
	}
	return c.startDirection(ctx, c.client.StartUpload)
}

func (c *officialClient) ServerFQDN() string { return c.client.FQDN }
