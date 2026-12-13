package cloudflare

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A hostile endpoint must not make the daemon buffer megabytes of headers.
func TestTransportRejectsOversizedResponseHeaders(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Pad", strings.Repeat("a", 1<<20))
	}))
	defer server.Close()
	client, err := newHTTPClient(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	transport := client.Transport.(*http.Transport).Clone()
	// Only reach the loopback test server; every limit stays as shipped.
	transport.DialContext = (&net.Dialer{}).DialContext
	transport.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	transport.TLSClientConfig.VerifyConnection = nil
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport}).Get(server.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("accepted a 1 MiB response header")
	}
}
