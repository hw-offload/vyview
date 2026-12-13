package output

import (
	"math"
	"sync"
	"testing"
)

func floatPtr(v float64) *float64 { return &v }
func uintPtr(v uint64) *uint64    { return &v }

func TestRecorderKeepsNewestStampedSnapshot(t *testing.T) {
	recorder := NewRecorder("fast")
	if _, ok := recorder.Final(); ok {
		t.Fatal("Final() reported a snapshot before any was recorded")
	}
	recorder.Snapshot(Instrumentation{Phase: PhaseDownload, Status: StatusRunning, DownloadBPS: floatPtr(1e6)})
	recorder.Snapshot(Instrumentation{Status: StatusError})
	recorder.Snapshot(Instrumentation{Phase: PhaseComplete, Status: StatusPartial, StopReason: "byte_budget", DownloadBytes: uintPtr(42)})

	final, ok := recorder.Final()
	if !ok {
		t.Fatal("Final() reported no snapshot")
	}
	if final.SchemaVersion != InstrumentationSchemaVersion || final.Type != "instrumentation" || final.Provider != "fast" {
		t.Fatalf("stamp = %q %q %q", final.SchemaVersion, final.Type, final.Provider)
	}
	if final.Sequence != 2 || final.Phase != PhaseComplete || final.Status != StatusPartial || final.StopReason != "byte_budget" {
		t.Fatalf("final = %+v, want the second phase-bearing snapshot", final)
	}
	if final.DownloadBPS != nil || final.DownloadBytes == nil || *final.DownloadBytes != 42 || final.Timestamp.IsZero() {
		t.Fatalf("final fields = %+v", final)
	}
}

func TestRecorderCopiesPointersAndSanitizesNonFinite(t *testing.T) {
	recorder := NewRecorder("test")
	rate := 5e6
	recorder.Snapshot(Instrumentation{Phase: PhaseDownload, Status: StatusRunning, DownloadBPS: &rate, LatencyMS: floatPtr(math.Inf(1)), UploadBPS: floatPtr(math.NaN())})
	rate = 1

	final, _ := recorder.Final()
	if final.DownloadBPS == nil || *final.DownloadBPS != 5e6 {
		t.Fatalf("DownloadBPS = %v, want a copy of 5e6", final.DownloadBPS)
	}
	if final.LatencyMS != nil || final.UploadBPS != nil {
		t.Fatalf("non-finite values were not cleared: %+v", final)
	}
	*final.DownloadBPS = 7
	again, _ := recorder.Final()
	if *again.DownloadBPS != 5e6 {
		t.Fatal("Final() exposed the recorder's internal pointer")
	}
}

func TestRecorderCopiesJitterAndDropsNonFinite(t *testing.T) {
	recorder := NewRecorder("test")
	jitter := 1.5
	recorder.Snapshot(Instrumentation{Phase: PhaseLatency, Status: StatusRunning, JitterMS: &jitter})
	jitter = 9

	final, _ := recorder.Final()
	if final.JitterMS == nil || *final.JitterMS != 1.5 {
		t.Fatalf("JitterMS = %v, want a copy of 1.5", final.JitterMS)
	}

	recorder.Snapshot(Instrumentation{Phase: PhaseLatency, Status: StatusRunning, JitterMS: floatPtr(math.NaN())})
	if final, _ = recorder.Final(); final.JitterMS != nil {
		t.Fatalf("non-finite jitter was kept: %v", *final.JitterMS)
	}
}

func TestRecorderConcurrentSnapshots(t *testing.T) {
	recorder := NewRecorder("test")
	var workers sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := 0; index < 100; index++ {
				rate := float64(index)
				recorder.Snapshot(Instrumentation{Phase: PhaseDownload, Status: StatusRunning, DownloadBPS: &rate})
				recorder.Final()
			}
		}()
	}
	workers.Wait()
	if final, _ := recorder.Final(); final.Sequence != 400 {
		t.Fatalf("Sequence = %d, want 400", final.Sequence)
	}
}
