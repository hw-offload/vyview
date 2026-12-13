package fast

type requestPlan struct {
	size  int64
	upper int64
	whole bool
}

type requestSizer struct {
	fixed         int64
	attempt       int
	hostCompleted map[string]int64
}

func newRequestSizer(fixed int64) *requestSizer {
	return &requestSizer{fixed: fixed, attempt: 1, hostCompleted: make(map[string]int64)}
}

func (s *requestSizer) next(target Target, activeWorkers int, maximumConnections int, progressSupported bool) requestPlan {
	if s.fixed > 0 {
		return requestPlan{size: s.fixed, upper: s.fixed - 1}
	}
	if s.hostCompleted[target.Host] == 0 {
		// Bug-compatible first effective probe for the pinned web profile:
		// upper bound 2048 means 2,049 actual bytes, not 2,048.
		return requestPlan{size: 2049, upper: 2048}
	}
	upper := maxObjectSize - s.hostCompleted[target.Host]
	if upper < 0 {
		upper = 0
	}
	actual := upper + 1
	if actual > maxObjectSize {
		actual = maxObjectSize
	}
	whole := progressSupported && s.attempt >= 3 && activeWorkers > 0 && int64(activeWorkers)*maxObjectSize < aggregateSizeBudget
	if whole {
		// The whole resource is always 25 MiB. The adaptive per-host decrement
		// applies only to bounded /range/0-N requests.
		return requestPlan{size: maxObjectSize, upper: maxObjectSize - 1, whole: true}
	}
	return requestPlan{size: actual, upper: upper}
}

func (s *requestSizer) complete(target Target) {
	if s.fixed == 0 {
		s.hostCompleted[target.Host]++
	}
}
