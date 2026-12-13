package fastly

import (
	"errors"
	"math"
	"net"
	"runtime"
	"testing"
	"time"
)

func TestDefaultPlanTotals(t *testing.T) {
	cfg := defaultConfig()
	derivePlans(&cfg, false, false)
	if got := plannedTransfers(cfg.Download); got != 28 {
		t.Fatalf("download transfers = %d, want 28", got)
	}
	if got := plannedTransfers(cfg.Upload); got != 28 {
		t.Fatalf("upload transfers = %d, want 28", got)
	}
	if got := plannedBytes(cfg.Download); got != 368_800_000 {
		t.Fatalf("download bytes = %d", got)
	}
	if got := plannedBytes(cfg.Upload); got != 268_800_000 {
		t.Fatalf("upload bytes = %d", got)
	}
	if got := plannedBytes(cfg.Download) + plannedBytes(cfg.Upload); got != 637_600_000 {
		t.Fatalf("combined bytes = %d", got)
	}
	if err := normalizeAndValidate(&cfg, false); err != nil {
		t.Fatal(err)
	}
	if cfg.MaxTotalBytes != 737_600_000 {
		t.Fatalf("default byte budget = %d, want 737600000", cfg.MaxTotalBytes)
	}
	if cfg.Download[4].Bytes != 100_000_000 || cfg.Upload[4].Bytes != 50_000_000 {
		t.Fatalf("largest native classes are wrong: %#v %#v", cfg.Download, cfg.Upload)
	}
}

func TestPlanPruningOverrideAndDirection(t *testing.T) {
	cfg := defaultConfig()
	three := 3
	cfg.Iterations = &three
	cfg.MaxPayloadSize = 1_000_000
	derivePlans(&cfg, true, false)
	if len(cfg.Download) != 2 || len(cfg.Upload) != 0 || cfg.Upload == nil {
		t.Fatalf("pruned direction plan = %#v %#v", cfg.Download, cfg.Upload)
	}
	uploadOnly := defaultConfig()
	derivePlans(&uploadOnly, false, true)
	if len(uploadOnly.Download) != 0 || uploadOnly.Download == nil {
		t.Fatalf("upload-only download plan must be non-nil empty slice: %#v", uploadOnly.Download)
	}
	if got := plannedBytes(cfg.Download); got != 3_300_000 {
		t.Fatalf("override total = %d, want 3300000", got)
	}
	if err := normalizeAndValidate(&cfg, false); err != nil {
		t.Fatal(err)
	}
	if cfg.MaxTotalBytes != 103_300_000 {
		t.Fatalf("derived selected budget = %d", cfg.MaxTotalBytes)
	}
}

func TestConfigValidation(t *testing.T) {
	valid := func() Config {
		cfg := defaultConfig()
		derivePlans(&cfg, false, false)
		return cfg
	}
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"http", func(c *Config) { c.BaseURL = "http://example.com" }},
		{"userinfo", func(c *Config) { c.BaseURL = "https://user:secret@example.com" }},
		{"query", func(c *Config) { c.BaseURL = "https://example.com?token=secret" }},
		{"latency zero", func(c *Config) { c.LatencySamples = 0 }},
		{"latency high", func(c *Config) { c.LatencySamples = 1001 }},
		{"timeout low", func(c *Config) { c.Timeout = time.Millisecond }},
		{"duration high", func(c *Config) { c.MaxDuration = 25 * time.Hour }},
		{"failures", func(c *Config) { c.MaxFailures = 101 }},
		{"http version", func(c *Config) { c.HTTPVersion = "3" }},
		{"family", func(c *Config) { c.IPVersion = "5" }},
		{"source hostname", func(c *Config) { c.SourceIP = "localhost" }},
		{"source mismatch", func(c *Config) { c.IPVersion = "4"; c.SourceIP = "::1" }},
		{"progress", func(c *Config) { c.Progress = "yes" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := valid()
			test.mutate(&cfg)
			if err := normalizeAndValidate(&cfg, false); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}

	cfg := valid()
	zero := 0
	cfg.Iterations = &zero
	if err := normalizeAndValidate(&cfg, false); err == nil {
		t.Fatal("zero iterations accepted")
	}
	cfg = valid()
	cfg.MaxTotalBytes = 0
	if err := normalizeAndValidate(&cfg, true); err == nil {
		t.Fatal("zero explicit byte budget accepted")
	}
	cfg = valid()
	cfg.MaxTotalBytes = math.MaxUint64
	if err := normalizeAndValidate(&cfg, true); err != nil {
		t.Fatalf("large explicit positive budget rejected: %v", err)
	}
}

func TestActiveAndFailureBudgetBoundaries(t *testing.T) {
	if activeBudgetExceeded(30 * time.Second) {
		t.Fatal("exactly 30 seconds must continue")
	}
	if !activeBudgetExceeded(30*time.Second + time.Nanosecond) {
		t.Fatal("strictly over 30 seconds must skip")
	}
	if failureBudgetExceeded(8, 7) || !failureBudgetExceeded(8, 8) {
		t.Fatal("default failure budget must stop at eighth failure")
	}
	if failureBudgetExceeded(0, 0) || !failureBudgetExceeded(0, 1) {
		t.Fatal("zero failure allowance must stop at first failure")
	}
}

func TestRemoteAddressPolicy(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.0.0.1", "::1", "fe80::1", "0.0.0.0", "224.0.0.1", "169.254.1.1",
		"100.64.0.1", "192.0.2.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "240.0.0.1",
		"100::1", "2001:db8::1",
		"64:ff9b::1", "64:ff9b::127.0.0.1", "64:ff9b:1::1",
		"::127.0.0.1", "::7f00:1", "::ffff:0:127.0.0.1", "::ffff:0:7f00:1",
		"fec0::1", "2002:7f00:1::1", "2001::1", "2001:2::1", "2001:10::1", "2001:20::1",
	}
	for _, value := range blocked {
		ip := net.ParseIP(value)
		if ip == nil {
			t.Fatalf("net.ParseIP(%q) returned nil", value)
		}
		if allowedRemoteIP(ip) {
			t.Errorf("private/non-global/special-use address %s was allowed", value)
		}
	}
	for _, allowed := range []string{"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		if !allowedRemoteIP(net.ParseIP(allowed)) {
			t.Fatalf("global unicast address %s was rejected", allowed)
		}
	}
}

func TestInterfaceConfigValidation(t *testing.T) {
	valid := func() Config {
		cfg := defaultConfig()
		derivePlans(&cfg, false, false)
		return cfg
	}

	cfg := valid()
	cfg.Interface = "nonexistent-fastly-iface0"
	if err := normalizeAndValidate(&cfg, false); err == nil {
		t.Fatal("nonexistent interface accepted")
	}

	if runtime.GOOS != "linux" {
		return
	}

	previous := interfaceAddrsByName
	t.Cleanup(func() { interfaceAddrsByName = previous })
	interfaceAddrsByName = func(name string) ([]net.IP, error) {
		switch name {
		case "empty0":
			return nil, nil
		case "v4only0":
			return []net.IP{net.ParseIP("198.51.100.10")}, nil
		case "v6only0":
			return []net.IP{net.ParseIP("2001:db8::10")}, nil
		case "dual0":
			return []net.IP{net.ParseIP("198.51.100.10"), net.ParseIP("2001:db8::10")}, nil
		default:
			return nil, errors.New("no such interface")
		}
	}

	rejects := []struct {
		name   string
		mutate func(*Config)
	}{
		{"missing", func(c *Config) { c.Interface = "missing0" }},
		{"no addrs", func(c *Config) { c.Interface = "empty0" }},
		{"v4-only with ipv6", func(c *Config) { c.Interface = "v4only0"; c.IPVersion = "6" }},
		{"v6-only with ipv4", func(c *Config) { c.Interface = "v6only0"; c.IPVersion = "4" }},
		{"source-ip not on interface", func(c *Config) { c.Interface = "v4only0"; c.SourceIP = "198.51.100.99" }},
	}
	for _, tc := range rejects {
		t.Run(tc.name, func(t *testing.T) {
			c := valid()
			tc.mutate(&c)
			if err := normalizeAndValidate(&c, false); err == nil {
				t.Fatalf("%s unexpectedly passed validation", tc.name)
			}
		})
	}

	c := valid()
	c.Interface = "dual0"
	c.IPVersion = "4"
	c.SourceIP = "198.51.100.10"
	if err := normalizeAndValidate(&c, false); err != nil {
		t.Fatalf("valid interface+source-ip rejected: %v", err)
	}
}
