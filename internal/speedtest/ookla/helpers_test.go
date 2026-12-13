package ookla

func sampleResult() Result {
	loss := 2.5
	return Result{
		Profile: nativeProfile, Type: "result", Timestamp: "2026-01-02T03:04:05Z",
		Ping:       pingResult{Latency: 1.961, Jitter: 0.011, Low: 1.952, High: 1.981},
		Download:   transferResult{Bandwidth: 100000000, Bytes: 1000000, Elapsed: 10, Connections: 2, Latency: &LatencyStats{IQM: 2, Jitter: 0.2, Low: 1, High: 3}},
		Upload:     transferResult{Bandwidth: 50000000, Bytes: 500000, Elapsed: 10, Latency: &LatencyStats{IQM: 4, Jitter: 0.4, Low: 2, High: 5}},
		PacketLoss: &loss, ISP: "Example ISP", Server: Server{ID: 42, Host: "test.example", Port: 8080, Name: "Test", Location: "City", Country: "Country"},
		Result: persistenceState{ID: "synthetic", Persisted: true},
	}
}

const wantSampleCompactJSON = `{"type":"result","timestamp":"2026-01-02T03:04:05Z","ping":{"jitter":0.011,"latency":1.961,"low":1.952,"high":1.981},"download":{"bandwidth":100000000,"bytes":1000000,"elapsed":10,"latency":{"iqm":2.000,"low":1.000,"high":3.000,"jitter":0.200}},"upload":{"bandwidth":50000000,"bytes":500000,"elapsed":10,"latency":{"iqm":4.000,"low":2.000,"high":5.000,"jitter":0.400}},"packetLoss":2.5,"isp":"Example ISP","server":{"id":42,"host":"test.example","port":8080,"name":"Test","location":"City","country":"Country"},"result":{"id":"synthetic","persisted":true}}` + "\n"

const wantSamplePrettyJSON = `{
  "type": "result",
  "timestamp": "2026-01-02T03:04:05Z",
  "ping": {
    "jitter": 0.011,
    "latency": 1.961,
    "low": 1.952,
    "high": 1.981
  },
  "download": {
    "bandwidth": 100000000,
    "bytes": 1000000,
    "elapsed": 10,
    "latency": {
      "iqm": 2.000,
      "low": 1.000,
      "high": 3.000,
      "jitter": 0.200
    }
  },
  "upload": {
    "bandwidth": 50000000,
    "bytes": 500000,
    "elapsed": 10,
    "latency": {
      "iqm": 4.000,
      "low": 2.000,
      "high": 5.000,
      "jitter": 0.400
    }
  },
  "packetLoss": 2.5,
  "isp": "Example ISP",
  "server": {
    "id": 42,
    "host": "test.example",
    "port": 8080,
    "name": "Test",
    "location": "City",
    "country": "Country"
  },
  "result": {
    "id": "synthetic",
    "persisted": true
  }
}` + "\n"
