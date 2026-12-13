package fast

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

type targetRefreshFunc func(context.Context) ([]Target, error)

type targetSelector struct {
	mu sync.Mutex

	targets   []Target
	next      int
	urlFailed map[string]bool
	hostFails map[string]int
	siteFails map[string]int
	refused   map[string]bool

	refresh       targetRefreshFunc
	refreshNeeded bool
	refreshing    chan struct{}
	terminalErr   error
}

func newTargetSelector(targets []Target, refresh ...targetRefreshFunc) *targetSelector {
	selector := &targetSelector{
		targets:       targets,
		urlFailed:     make(map[string]bool),
		hostFails:     make(map[string]int),
		siteFails:     make(map[string]int),
		refused:       make(map[string]bool),
		refreshNeeded: len(targets) < 3,
	}
	if len(refresh) > 0 {
		selector.refresh = refresh[0]
	}
	return selector
}

func (s *targetSelector) acquire(ctx context.Context) (Target, error) {
	for {
		s.mu.Lock()
		if s.terminalErr != nil {
			err := s.terminalErr
			s.mu.Unlock()
			return Target{}, err
		}
		if s.refreshing != nil {
			done := s.refreshing
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return Target{}, ctx.Err()
			case <-done:
				continue
			}
		}
		if s.refreshNeeded && s.refresh != nil {
			done := make(chan struct{})
			s.refreshing = done
			s.refreshNeeded = false
			s.mu.Unlock()
			targets, err := s.refresh(ctx)
			s.mu.Lock()
			if err != nil && ctx.Err() != nil {
				// This attempt ended mid-refresh; the next one refreshes again.
				s.refreshNeeded = true
				s.refreshing = nil
				close(done)
				s.mu.Unlock()
				return Target{}, ctx.Err()
			}
			if err != nil {
				// Do not continue with old signed targets after refresh failure:
				// their validity cannot be established safely.
				s.terminalErr = fmt.Errorf("target refresh failed: %w", err)
			} else {
				s.targets = targets
				s.next = 0
			}
			s.refreshing = nil
			close(done)
			terminalErr := s.terminalErr
			s.mu.Unlock()
			if terminalErr != nil {
				return Target{}, terminalErr
			}
			continue
		}
		target, err := s.selectLocked()
		s.mu.Unlock()
		return target, err
	}
}

func (s *targetSelector) selectLocked() (Target, error) {
	if len(s.targets) == 0 {
		return Target{}, errors.New("no usable targets remain")
	}
	var fallback *Target
	for offset := 0; offset < len(s.targets); offset++ {
		index := (s.next + offset) % len(s.targets)
		target := s.targets[index]
		if s.refused[target.Host] {
			continue
		}
		if fallback == nil {
			copy := target
			fallback = &copy
		}
		if !s.urlFailed[target.URL] && s.hostFails[target.Host] < 2 && s.siteFails[siteKey(target.Host)] < 3 {
			s.next = (index + 1) % len(s.targets)
			return target, nil
		}
	}
	// Web-compatible fallback is safe only after permanently refused targets
	// have been removed. It cannot bypass a 403 or 429 refusal.
	if fallback != nil {
		s.next = (fallback.ID + 1) % len(s.targets)
		return *fallback, nil
	}
	return Target{}, errors.New("all discovered targets are refused")
}

func (s *targetSelector) fail(target Target, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var status *httpStatusError
	if errors.As(err, &status) && status.refusal() {
		s.refused[target.Host] = true
		s.terminalErr = err
		return
	}
	s.urlFailed[target.URL] = true
	s.hostFails[target.Host]++
	s.siteFails[siteKey(target.Host)]++
	if s.usableLocked() < 3 {
		s.refreshNeeded = true
	}
}

func (s *targetSelector) usableLocked() int {
	count := 0
	for _, target := range s.targets {
		if !s.refused[target.Host] && !s.urlFailed[target.URL] && s.hostFails[target.Host] < 2 && s.siteFails[siteKey(target.Host)] < 3 {
			count++
		}
	}
	return count
}

func siteKey(host string) string {
	parts := strings.Split(host, ".")
	if len(parts) >= 3 {
		return parts[2]
	}
	return host
}
