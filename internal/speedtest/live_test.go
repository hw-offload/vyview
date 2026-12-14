package speedtest

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestLiveProvider is opt-in: it saturates the link and consumes provider data.
func TestLiveProvider(t *testing.T) {
	name := os.Getenv("VYVIEW_LIVE_SPEEDTEST")
	if name == "" {
		t.Skip("set VYVIEW_LIVE_SPEEDTEST to one provider to measure the live link")
	}
	providers, err := Select(name)
	if err != nil || len(providers) != 1 {
		t.Fatalf("select one provider: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), providers[0].Timeout)
	defer cancel()
	start := time.Now()
	final, ok, err := providers[0].Measure(ctx)
	data, marshalErr := json.Marshal(final)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	t.Logf("%s elapsed=%s result=%s err=%v", name, time.Since(start), data, err)
	if err != nil || !ok || (final.Status != "complete" && final.Status != "partial") {
		t.Fatalf("measurement failed: reported=%t err=%v", ok, err)
	}
	for _, rate := range []*float64{final.DownloadBPS, final.UploadBPS} {
		if rate == nil || *rate <= 0 {
			t.Fatal("measurement must report positive download and upload")
		}
		for name, rate := range map[string]*float64{
			"VYVIEW_LIVE_MIN_DOWNLOAD_BPS": final.DownloadBPS,
			"VYVIEW_LIVE_MIN_UPLOAD_BPS":   final.UploadBPS,
		} {
			if text := os.Getenv(name); text != "" {
				minimum, err := strconv.ParseFloat(text, 64)
				if err != nil || minimum <= 0 || math.IsNaN(minimum) || math.IsInf(minimum, 0) {
					t.Fatalf("invalid %s=%q", name, text)
				}
				if rate == nil || *rate < minimum {
					if rate == nil {
						t.Errorf("%s: no measurement, want at least %.0f bit/s", name, minimum)
					} else {
						t.Errorf("%s: measured %.0f, want at least %.0f bit/s", name, *rate, minimum)
					}
				}
			}
		}
	}
}
