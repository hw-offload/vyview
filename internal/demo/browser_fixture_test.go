package demo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/mihakralj/vyview/internal/auth"
)

// TestBrowserFixtureServer is an opt-in entry point for the browser harness.
// The ordinary test suite never opens a listener.
func TestBrowserFixtureServer(t *testing.T) {
	mode := os.Getenv("VYVIEW_BROWSER_FIXTURE")
	if mode == "" {
		t.Skip("browser harness only")
	}
	ui, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	switch mode {
	case "1":
		bandwidth, err := HandlerWithProvider(bandwidthChartProvider{})
		if err != nil {
			t.Fatal(err)
		}
		mux := http.NewServeMux()
		mux.Handle("/", ui)
		mux.HandleFunc("/test/wan-bandwidth", func(w http.ResponseWriter, r *http.Request) {
			r.URL.Path = "/internet"
			bandwidth.ServeHTTP(w, r)
		})
		t.Fatal(http.ListenAndServe("127.0.0.1:18765", mux))
	case "auth":
		user, password := os.Getenv("TEST_OPERATOR"), os.Getenv("TEST_PASSWORD")
		if user == "" || password == "" {
			t.Fatal("test credentials required")
		}
		manager := auth.NewManager(auth.Config{
			Mode: "vyos", Hostname: "fixture-router",
			Verify: func(_ context.Context, u, p string) error {
				if u != user || p != password {
					return errors.New("invalid test credentials")
				}
				return nil
			},
		})
		server := httptest.NewTLSServer(manager.Wrap(ui))
		defer server.Close()
		fmt.Println(server.URL)
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown browser fixture mode %q", mode)
	}
}
