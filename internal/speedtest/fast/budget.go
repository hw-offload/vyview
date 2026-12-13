package fast

import (
	"errors"
	"sync"
)

var errBudgetTruncated = errors.New("request clipped to remaining byte budget")

type budgetDirection int

const (
	budgetDownload budgetDirection = iota
	budgetUpload
)

type byteBudget struct {
	mu sync.Mutex

	maxDownload int64
	maxUpload   int64
	maxTotal    int64

	download int64
	upload   int64
	control  int64

	reservedDownload int64
	reservedUpload   int64
	reservedTotal    int64
}

func newByteBudget(cfg options) *byteBudget {
	return &byteBudget{maxDownload: cfg.MaxDownloadBytes, maxUpload: cfg.MaxUploadBytes, maxTotal: cfg.MaxTotalBytes}
}

// reserve clips work before a request is opened. The returned reservation is
// settled against actual payload after completion; an in-flight overshoot is
// therefore bounded and visible rather than hidden.
func (b *byteBudget) reserve(direction budgetDirection, wanted int64) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if wanted <= 0 {
		return 0
	}
	allowed := wanted
	if direction == budgetDownload && b.maxDownload > 0 {
		allowed = minInt64(allowed, b.maxDownload-b.download-b.reservedDownload)
	}
	if direction == budgetUpload && b.maxUpload > 0 {
		allowed = minInt64(allowed, b.maxUpload-b.upload-b.reservedUpload)
	}
	if b.maxTotal > 0 {
		allowed = minInt64(allowed, b.maxTotal-b.download-b.upload-b.control-b.reservedTotal)
	}
	if allowed <= 0 {
		return 0
	}
	if direction == budgetDownload {
		b.reservedDownload += allowed
	} else {
		b.reservedUpload += allowed
	}
	b.reservedTotal += allowed
	return allowed
}

func (b *byteBudget) settle(direction budgetDirection, reserved, payload, control int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if direction == budgetDownload {
		b.reservedDownload -= reserved
		b.download += payload
	} else {
		b.reservedUpload -= reserved
		b.upload += payload
	}
	b.reservedTotal -= reserved
	b.control += control
}

func (b *byteBudget) totalExhausted() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.maxTotal > 0 && b.download+b.upload+b.control >= b.maxTotal
}

func (b *byteBudget) reserveControl(wanted int64) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.maxTotal > 0 {
		wanted = minInt64(wanted, b.maxTotal-b.download-b.upload-b.control-b.reservedTotal)
	}
	if wanted <= 0 {
		return 0
	}
	b.reservedTotal += wanted
	return wanted
}

func (b *byteBudget) settleControl(reserved, consumed int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reservedTotal -= reserved
	b.control += consumed
}

func (b *byteBudget) addControl(count int64) {
	if count <= 0 {
		return
	}
	b.mu.Lock()
	b.control += count
	b.mu.Unlock()
}

func (b *byteBudget) exhausted(direction budgetDirection) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.maxTotal > 0 && b.download+b.upload+b.control+b.reservedTotal >= b.maxTotal {
		return true
	}
	if direction == budgetDownload && b.maxDownload > 0 && b.download+b.reservedDownload >= b.maxDownload {
		return true
	}
	return direction == budgetUpload && b.maxUpload > 0 && b.upload+b.reservedUpload >= b.maxUpload
}

func (b *byteBudget) actualExhausted(direction budgetDirection) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.maxTotal > 0 && b.download+b.upload+b.control >= b.maxTotal {
		return true
	}
	if direction == budgetDownload && b.maxDownload > 0 && b.download >= b.maxDownload {
		return true
	}
	return direction == budgetUpload && b.maxUpload > 0 && b.upload >= b.maxUpload
}

func (b *byteBudget) snapshot() dataUsage {
	b.mu.Lock()
	defer b.mu.Unlock()
	return dataUsage{
		DownloadBytes: b.download,
		UploadBytes:   b.upload,
		ControlBytes:  b.control,
		TotalBytes:    b.download + b.upload + b.control,
	}
}

func (b *byteBudget) phaseBytes(direction budgetDirection) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if direction == budgetDownload {
		return b.download
	}
	return b.upload
}
