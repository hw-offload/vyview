package cloudflare

import "math"

var classifications = [...]string{"bad", "poor", "average", "good", "great"}

func thresholdIndex(value float64, thresholds []float64) int {
	index := 0
	for index < len(thresholds) && value >= thresholds[index] {
		index++
	}
	return index
}

func metricPoints(value float64, thresholds []float64, points []int) int {
	return points[thresholdIndex(value, thresholds)]
}

func packetLossPoints(value float64) int {
	return metricPoints(value, []float64{0.01, 0.05, 0.25, 0.5}, []int{10, 5, 0, -10, -20})
}

func latencyPoints(value float64) int {
	return metricPoints(value, []float64{10, 20, 50, 100, 500}, []int{20, 10, 5, 0, -10, -20})
}

func jitterPoints(value float64) int {
	return metricPoints(value, []float64{10, 20, 100, 500}, []int{10, 5, 0, -10, -20})
}

func downloadPoints(value float64) int {
	return metricPoints(value, []float64{1e6, 10e6, 50e6, 100e6}, []int{0, 5, 10, 20, 30})
}

func calculateAIM(summary Summary, packetLoss *float64, packetLossConfigured bool) *AIMResult {
	result := &AIMResult{
		Experiences:     make(map[string]AIMScore),
		BandwidthSeries: "browser_like_adjusted_bps_p90",
		PacketLossInput: "omitted_never_configured",
	}
	if packetLossConfigured {
		result.PacketLossInput = "zero_points_when_unavailable"
	}
	points := make(map[string]int)
	available := make(map[string]bool)
	if summary.Latency.P50MS != nil {
		points["latency"] = latencyPoints(*summary.Latency.P50MS)
		available["latency"] = true
	}
	if summary.Latency.JitterMS != nil {
		points["jitter"] = jitterPoints(*summary.Latency.JitterMS)
		available["jitter"] = true
	}
	if summary.Download != nil && summary.Download.BrowserLikeAdjustedP90BPS != nil {
		points["download"] = downloadPoints(*summary.Download.BrowserLikeAdjustedP90BPS)
		available["download"] = true
	}
	if summary.LoadedLatencyIncreaseMS != nil {
		points["loadedLatencyIncrease"] = latencyPoints(*summary.LoadedLatencyIncreaseMS)
		available["loadedLatencyIncrease"] = true
	}
	if packetLossConfigured {
		available["packetLoss"] = true
		if packetLoss != nil && !math.IsNaN(*packetLoss) && !math.IsInf(*packetLoss, 0) {
			points["packetLoss"] = packetLossPoints(*packetLoss)
		}
	}
	definitions := []struct {
		name       string
		inputs     []string
		thresholds []float64
	}{
		{name: "streaming", inputs: []string{"latency", "download", "loadedLatencyIncrease"}, thresholds: []float64{15, 20, 40, 60}},
		{name: "gaming", inputs: []string{"latency", "loadedLatencyIncrease"}, thresholds: []float64{5, 15, 25, 30}},
		{name: "rtc", inputs: []string{"latency", "jitter", "loadedLatencyIncrease"}, thresholds: []float64{5, 15, 25, 40}},
	}
	for _, definition := range definitions {
		inputs := definition.inputs
		if packetLossConfigured {
			inputs = append(append([]string(nil), inputs...), "packetLoss")
		}
		complete := true
		total := 0
		for _, input := range inputs {
			if !available[input] {
				complete = false
				break
			}
			total += points[input]
		}
		if !complete {
			continue
		}
		total = max(0, total)
		index := thresholdIndex(float64(total), definition.thresholds)
		result.Experiences[definition.name] = AIMScore{Points: total, ClassificationIndex: index, ClassificationName: classifications[index]}
	}
	return result
}
