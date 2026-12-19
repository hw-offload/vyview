package wan

import (
	"math"
	"testing"
)

const chronySources = `^,+,17.253.16.253,1,10,377,187,0.000066056,0.000066056,0.009781804
^,-,162.159.200.1,3,10,377,260,-0.000122577,-0.000806876,0.015909530
^,*,216.239.35.12,1,10,377,221,-0.000317246,-0.001002791,0.003665243
^,?,18.193.41.138,0,6,0,-,0.000000000,0.000000000,0.000000000
=,x,192.0.2.10,3,-2,357,4294967295,0.006101842,0.006071552,0.158743486
`

func TestParseChronySources(t *testing.T) {
	got := ParseChronySources([]byte(chronySources))
	if len(got) != 5 {
		t.Fatalf("sources = %d, want 5", len(got))
	}
	sel := got[2]
	if !sel.Selected || sel.State != "Selected" || sel.Address != "216.239.35.12" || sel.Stratum != 1 || sel.PollSec != 1024 || sel.Reach != 0o377 || sel.LastRxSec != 221 {
		t.Fatalf("selected source parsed wrong: %+v", sel)
	}
	if math.Abs(sel.OffsetMs-(-0.317246)) > 1e-9 || math.Abs(sel.ErrorMs-3.665243) > 1e-9 {
		t.Fatalf("offset/error ms = %v/%v", sel.OffsetMs, sel.ErrorMs)
	}
	if got[0].State != "Combined" || got[1].State != "Not combined" {
		t.Fatalf("states = %q, %q", got[0].State, got[1].State)
	}
	if got[3].State != "Unreachable" || got[3].Reach != 0 || got[3].LastRxSec != -1 {
		t.Fatalf("unreachable source parsed wrong: %+v", got[3])
	}
	if got[4].Mode != "Peer" || got[4].State != "Falseticker" || got[4].PollSec != 0 || got[4].LastRxSec != -1 {
		t.Fatalf("peer/falseticker parsed wrong: %+v", got[4])
	}
	if ReachCount(0o357) != 7 {
		t.Fatalf("reach count of 0o357 = %d, want 7", ReachCount(0o357))
	}
}

func TestDescribeClockOffsetUsesChronySign(t *testing.T) {
	// chronyc tracking "System time" is positive when the system clock is slow of NTP time.
	if got := DescribeClockOffset(0.52289); got != "0.523 ms slow" {
		t.Fatalf("positive offset = %q, want slow", got)
	}
	if got := DescribeClockOffset(-12.5); got != "12.5 ms fast" {
		t.Fatalf("negative offset = %q, want fast", got)
	}
	if got := DescribeClockOffset(-1500); got != "1.50 s fast" {
		t.Fatalf("large offset = %q", got)
	}
	// Frequency is positive when the system clock runs fast without correction.
	if got := DescribeFrequency(29.248); got != "29.248 ppm fast" {
		t.Fatalf("frequency = %q", got)
	}
	if got := DescribeFrequency(-48.811); got != "48.811 ppm slow" {
		t.Fatalf("frequency = %q", got)
	}
}

func TestParseChronySourcesRejectsNaNAndInf(t *testing.T) {
	raw := "^,*,216.239.35.12,1,10,377,221,NaN,0.0,Inf\n"
	got := ParseChronySources([]byte(raw))
	if len(got) != 1 {
		t.Fatalf("sources = %d, want 1", len(got))
	}
	if math.IsNaN(got[0].OffsetMs) || math.IsInf(got[0].ErrorMs, 0) {
		t.Fatalf("accepted non-finite values: offset=%v error=%v", got[0].OffsetMs, got[0].ErrorMs)
	}
}
