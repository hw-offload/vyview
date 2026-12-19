package waveform

import (
	"bytes"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNetworkConfigurationValidationWithoutDialing(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*config)
	}{
		{"IPv4 conflict", func(c *config) { c.ipVersion = "4"; c.sourceIP = "::1" }},
		{"IPv6 conflict", func(c *config) { c.ipVersion = "6"; c.sourceIP = "192.0.2.1" }},
		{"bad source", func(c *config) { c.sourceIP = "not-an-ip" }},
		{"bad IP version", func(c *config) { c.ipVersion = "5" }},
		{"bad timeout", func(c *config) { c.requestTimeout = 0 }},
		{"bad byte cap", func(c *config) { c.maxTotalBytes = -1 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := defaultConfig()
			test.mutate(&config)
			if err := config.validate(); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestCAErrorsAndValidPEMAreVerifiedConfiguration(t *testing.T) {
	config := defaultConfig()
	config.caCertificate = filepath.Join(t.TempDir(), "missing.pem")
	if _, err := config.httpClient(); err == nil {
		t.Fatal("missing CA accepted")
	}
	invalid := filepath.Join(t.TempDir(), "invalid.pem")
	if err := os.WriteFile(invalid, []byte("not PEM"), 0o600); err != nil {
		t.Fatal(err)
	}
	config.caCertificate = invalid
	if _, err := config.httpClient(); err == nil {
		t.Fatal("invalid PEM accepted")
	}
}

func TestForcedSourceAndDirectionConfiguration(t *testing.T) {
	config := defaultConfig()
	config.latencySource = sourceCloudflare
	config.uploadOnly = true
	if err := config.validate(); err != nil {
		t.Fatal(err)
	}
	directions := config.requestedDirections()
	if len(directions) != 1 || directions[0] != upload {
		t.Fatalf("directions=%v", directions)
	}
}

func TestHTTPClientDisablesCompressionAndRedirects(t *testing.T) {
	var seenAcceptEncoding string
	targetCalled := false
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer redirectTarget.Close()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/check" {
			seenAcceptEncoding = r.Header.Get("Accept-Encoding")
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method == http.MethodPost {
			w.Header().Set("Location", redirectTarget.URL+"/steal")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Location", redirectTarget.URL+"/downgrade")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()

	caPath := filepath.Join(t.TempDir(), "ca.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := defaultConfig()
	cfg.caCertificate = caPath
	client, err := cfg.httpClient()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Get(server.URL + "/check")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if seenAcceptEncoding != "" {
		t.Fatalf("unexpected Accept-Encoding header injected: %q", seenAcceptEncoding)
	}

	resp, err = client.Get(server.URL + "/redirect")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound || targetCalled {
		t.Fatalf("GET redirect followed: status=%d targetCalled=%v", resp.StatusCode, targetCalled)
	}

	resp, err = client.Post(server.URL+"/test-results", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || targetCalled {
		t.Fatalf("POST 307 redirect followed: status=%d targetCalled=%v", resp.StatusCode, targetCalled)
	}
}

func TestHTTPClientSetsResponseHeaderTimeout(t *testing.T) {
	cfg := defaultConfig()
	cfg.requestTimeout = 3 * time.Second
	client, err := cfg.httpClient()
	if err != nil {
		t.Fatal(err)
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport=%T, want *http.Transport", client.Transport)
	}
	if transport.ResponseHeaderTimeout != 3*time.Second {
		t.Fatalf("ResponseHeaderTimeout=%v, want 3s", transport.ResponseHeaderTimeout)
	}
}
