package cloudflare

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestFullSchedulePinnedTotals(t *testing.T) {
	schedule := FullSchedule()
	if len(schedule) != 24 {
		t.Fatalf("got %d rows, want 24", len(schedule))
	}
	download, upload, idle, downloads, uploads, err := scheduleTotals(schedule)
	if err != nil {
		t.Fatal(err)
	}
	if idle != 42 || downloads != 33 || uploads != 25 {
		t.Fatalf("counts = idle %d, download %d, upload %d", idle, downloads, uploads)
	}
	if download != 969_000_000 || upload != 296_800_000 || download+upload != 1_265_800_000 {
		t.Fatalf("totals = download %d, upload %d, combined %d", download, upload, download+upload)
	}
	if !schedule[1].BypassMinDuration {
		t.Fatal("initial 100k download must bypass minimum duration stopping")
	}
}

func TestCompactScheduleTotals(t *testing.T) {
	download, upload, idle, downloads, uploads, err := scheduleTotals(CompactSchedule())
	if err != nil {
		t.Fatal(err)
	}
	if download != 2_300_000 || upload != 2_200_000 || download+upload != 4_500_000 {
		t.Fatalf("unexpected compact byte totals: %d, %d", download, upload)
	}
	if idle != 16 || downloads != 5 || uploads != 4 {
		t.Fatalf("unexpected compact counts: %d, %d, %d", idle, downloads, uploads)
	}
}

func TestTargetValidation(t *testing.T) {
	valid := []string{"https://speed.cloudflare.com", "https://h3.speed.cloudflare.com", "https://t0.speed.cloudflare.com", "https://t3.speed.cloudflare.com"}
	for _, target := range valid {
		if _, err := parseTargets(target, false); err != nil {
			t.Errorf("valid target %q: %v", target, err)
		}
	}
	invalid := []string{"http://speed.cloudflare.com", "https://speed.cloudflare.com/__down", "https://speed.cloudflare.com/?x=1", "https://speed.cloudflare.com/#x", "https://user@speed.cloudflare.com", "speed.cloudflare.com", "https://speed.cloudflare.com,,"}
	for _, target := range invalid {
		if _, err := parseTargets(target, false); err == nil {
			t.Errorf("invalid target %q was accepted", target)
		}
	}
	if _, err := parseTargets("http://127.0.0.1:8080", true); err != nil {
		t.Fatalf("local parser compatibility: %v", err)
	}
}

func TestConfigValidation(t *testing.T) {
	cfg := DefaultConfig()
	if err := validateConfig(cfg); err == nil {
		t.Fatal("missing byte cap accepted")
	}
	cfg.MaxTotalBytes = 1
	cfg.PacketLoss = true
	if err := validateConfig(cfg); err == nil || !contains(err.Error(), "WebRTC") {
		t.Fatalf("packet-loss error = %v", err)
	}
	cfg.PacketLoss = false
	cfg.DownloadOnly, cfg.UploadOnly = true, true
	if err := validateConfig(cfg); err == nil {
		t.Fatal("mutually exclusive directions accepted")
	}
	cfg.DownloadOnly, cfg.UploadOnly = false, false
	cfg.RequestTimeout = 0
	if err := validateConfig(cfg); err == nil {
		t.Fatal("unbounded request timeout accepted")
	}
	cfg.RequestTimeout = time.Second
	cfg.SourceIP = "not-an-ip"
	if err := validateConfig(cfg); err == nil {
		t.Fatal("invalid source-ip accepted")
	}
	cfg.SourceIP = "127.0.0.1"
	cfg.IPVersion = "6"
	if err := validateConfig(cfg); err == nil {
		t.Fatal("IPv4 source-ip with ip-version 6 accepted")
	}
	cfg.SourceIP = "::1"
	cfg.IPVersion = "4"
	if err := validateConfig(cfg); err == nil {
		t.Fatal("IPv6 source-ip with ip-version 4 accepted")
	}
	cfg.SourceIP = "127.0.0.1"
	cfg.IPVersion = "4"
	if err := validateConfig(cfg); err != nil {
		t.Fatalf("valid IPv4 source-ip rejected: %v", err)
	}
	cfg.SourceIP = "::1"
	cfg.IPVersion = "6"
	if err := validateConfig(cfg); err != nil {
		t.Fatalf("valid IPv6 source-ip rejected: %v", err)
	}
}

func TestLedgerOverflowAndNoRefund(t *testing.T) {
	ledger := ledger{max: 100}
	if err := ledger.reserve(30, 2); err != nil {
		t.Fatal(err)
	}
	if err := ledger.reserve(41, 1); err == nil {
		t.Fatal("over-cap reservation accepted")
	}
	if err := ledger.reserve(40, 1); err != nil {
		t.Fatal(err)
	}
	attempted, remaining := ledger.snapshot()
	if attempted != 100 || remaining != 0 {
		t.Fatalf("ledger = %d/%d", attempted, remaining)
	}
	if err := ledger.reserve(math.MaxUint64, 2); err == nil {
		t.Fatal("overflow accepted")
	}
	if err := ledger.reserve(0, 1); err != nil {
		t.Fatalf("zero probe should remain allowed at the cap: %v", err)
	}
}

func TestRetryDelay(t *testing.T) {
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	if got := retryDelay("2.5", now); got != 2500*time.Millisecond {
		t.Fatalf("numeric delay = %s", got)
	}
	if got := retryDelay(now.Add(3*time.Second).Format("Mon, 02 Jan 2006 15:04:05 GMT"), now); got != 3*time.Second {
		t.Fatalf("HTTP-date delay = %s", got)
	}
	if got := retryDelay(now.Add(-time.Second).Format("Mon, 02 Jan 2006 15:04:05 GMT"), now); got != 0 {
		t.Fatalf("past HTTP-date delay = %s", got)
	}
	for _, value := range []string{"", "invalid", "-1", "NaN"} {
		if got := retryDelay(value, now); got != 5*time.Second {
			t.Errorf("fallback for %q = %s", value, got)
		}
	}
}

func contains(value, substring string) bool {
	return len(value) >= len(substring) && (value == substring || len(substring) == 0 || strings.Contains(value, substring))
}
