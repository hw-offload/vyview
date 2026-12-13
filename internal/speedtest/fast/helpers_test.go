package fast

import "time"

func syntheticResult() result {
	cfg := defaultOptions()
	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	value := newResult(cfg, started)
	value.Status = "complete"
	value.EndTime = started.Add(7 * time.Second)
	value.Phases = append(value.Phases, phaseRecord{Name: "download", StartTime: started, EndTime: value.EndTime, Status: "complete"})
	value.Download.BitsPerSecond = floatPointer(93751234.5)
	value.Download.Bytes = int64Pointer(84500000)
	value.Download.ElapsedMS = int64Pointer(7210)
	value.Download.ActiveTimeMS = floatPointer(6980)
	value.Download.StopReason = "stable"
	value.Download.Stable = true
	value.Download.Workers.Final = 8
	value.Download.Requests = requestSummary{Started: 24, Completed: 24}
	value.Download.Targets = []SanitizedTarget{{ID: 0, Host: "oca-01.example", Location: location{City: "Example, \"City\"", Country: "EX"}}}
	value.Download.HTTPVersions = []string{"HTTP/2"}
	value.Download.IPVersions = []string{"IPv6"}
	value.Latency.LoadedDownload.ValueMS = floatPointer(31.75)
	value.Latency.LoadedDownload.Samples = 51
	value.Latency.LoadedDownload.EligibleWorkers = 5
	value.Latency.LoadedDownload.Reason = nil
	value.DataUsage = dataUsage{DownloadBytes: 84500000, ControlBytes: 10, TotalBytes: 84500010}
	return value
}
