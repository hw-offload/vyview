package wan

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicIPFallsBackAndValidates(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/down":
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case "/wrong-family":
			fmt.Fprint(w, "2001:db8::1\n")
		case "/private":
			fmt.Fprint(w, "10.1.2.3")
		case "/html":
			fmt.Fprint(w, "<html>"+strings.Repeat("x", 200)+"</html>")
		case "/ok":
			fmt.Fprint(w, " 203.0.113.7\n")
		}
	}))
	defer srv.Close()

	l := &PublicIPLookup{
		V4:      []string{srv.URL + "/down", srv.URL + "/wrong-family", srv.URL + "/private", srv.URL + "/html", srv.URL + "/ok"},
		Timeout: 2 * time.Second,
		Client:  func(string) *http.Client { return srv.Client() },
	}
	got := l.Lookup(context.Background(), 4)
	if got.Addr != "203.0.113.7" || got.Source != strings.TrimPrefix(srv.URL, "https://") || got.Err != "" {
		t.Fatalf("lookup = %+v", got)
	}
	if hits.Load() != 5 {
		t.Fatalf("endpoint hits = %d, want 5 (stop at first valid answer)", hits.Load())
	}

	l.V4 = []string{srv.URL + "/down", srv.URL + "/private"}
	if got := l.Lookup(context.Background(), 4); got.Addr != "" || got.Err == "" {
		t.Fatalf("all-invalid lookup = %+v, want error", got)
	}
}

func TestPublicIPNoIPv6Route(t *testing.T) {
	l := &PublicIPLookup{
		V6:      []string{"https://[2001:db8::1]/"},
		Timeout: time.Second,
		Client: func(string) *http.Client {
			return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, fmt.Errorf("dial tcp6 [2001:db8::1]:443: connect: network is unreachable")
			})}
		},
	}
	if got := l.Lookup(context.Background(), 6); got.Err != "No IPv6 connectivity" {
		t.Fatalf("unreachable IPv6 = %+v", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
