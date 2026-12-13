package mlab

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	v2 "github.com/m-lab/locate/api/v2"
	"github.com/m-lab/ndt7-client-go"
)

const (
	downloadURLKey = "wss:///ndt/v7/download"
	uploadURLKey   = "wss:///ndt/v7/upload"
)

type candidateRecord struct {
	candidate Candidate
	hostnames []string
}

type runObserver struct {
	mu              sync.Mutex
	result          *Result
	emitter         *eventEmitter
	instrumentation *runInstrumentation
	records         []candidateRecord
	started         bool
	discoveryErr    error
}

func newRunObserver(result *Result, emitter *eventEmitter, instrumenters ...*runInstrumentation) *runObserver {
	instrumentation := &runInstrumentation{}
	if len(instrumenters) > 0 && instrumenters[0] != nil {
		instrumentation = instrumenters[0]
	}
	return &runObserver{result: result, emitter: emitter, instrumentation: instrumentation}
}

func (o *runObserver) discoveryStarted() {
	o.mu.Lock()
	alreadyStarted := o.started
	o.started = true
	o.mu.Unlock()
	if !alreadyStarted {
		o.emitter.event("discovery_started", "", map[string]any{"mode": o.result.Discovery.Mode})
	}
}

func (o *runObserver) discoveryCompleted(records []candidateRecord, dropped int) {
	o.mu.Lock()
	o.records = records
	o.result.Discovery.Candidates = make([]Candidate, 0, len(records))
	for _, record := range records {
		o.result.Discovery.Candidates = append(o.result.Discovery.Candidates, record.candidate)
	}
	if dropped > 0 {
		o.result.Warnings = append(o.result.Warnings, fmt.Sprintf("Locate returned %d candidate(s) without usable secure NDT7 endpoints", dropped))
	}
	o.mu.Unlock()
	o.instrumentation.discoveryCompleted()
	o.emitter.event("discovery_completed", "", map[string]any{
		"candidate_count": len(records),
		"signed_urls":     "redacted",
	})
}

func (o *runObserver) discoveryFailed(err error) {
	o.mu.Lock()
	o.discoveryErr = err
	o.mu.Unlock()
	issue := discoveryIssue("", err)
	o.instrumentation.failed(instrumentationStopReason(err))
	o.emitter.event("error", "discovery", issue)
}

func (o *runObserver) recordSchedule(schedule *LocateSchedule) {
	schedule = copyLocateSchedule(schedule)
	if schedule == nil {
		return
	}
	o.mu.Lock()
	o.result.Discovery.NextRequest = schedule
	warning := "Locate scheduling supplied"
	if schedule.NotBefore != nil {
		warning += "; next request not before " + schedule.NotBefore.Format(time.RFC3339)
	}
	if schedule.Expires != nil {
		warning += "; next request expires " + schedule.Expires.Format(time.RFC3339)
	}
	if schedule.RetryAfter != "" {
		warning += "; Retry-After: " + schedule.RetryAfter
	}
	o.result.Warnings = append(o.result.Warnings, warning)
	o.mu.Unlock()
}

func discoveryIssue(direction string, err error) Issue {
	issue := Issue{Code: "discovery_failed", Direction: direction, Message: Redact(err.Error())}
	var locateErr *LocateError
	if errors.As(err, &locateErr) {
		issue.HTTPStatus = locateErr.Status
		if locateErr.Code != "" {
			issue.Code = locateErr.Code
		}
	}
	return issue
}

func (o *runObserver) discoveryError() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.discoveryErr
}

func (o *runObserver) selectFQDN(fqdn string) {
	if fqdn == "" {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, record := range o.records {
		for _, hostname := range record.hostnames {
			if strings.EqualFold(hostname, fqdn) {
				selected := record.candidate
				o.result.Discovery.Selected = &selected
				return
			}
		}
	}
	o.result.Discovery.Selected = &Candidate{Hostname: cleanMetadata(fqdn)}
}

type cachedLocator struct {
	targets []v2.Target
}

func (l *cachedLocator) Nearest(context.Context, string) ([]v2.Target, error) {
	if len(l.targets) == 0 {
		return nil, ndt7.ErrNoTargets
	}
	return append([]v2.Target(nil), l.targets...), nil
}

type recordingLocator struct {
	base     ndt7.Locator
	observer *runObserver
	download bool
	upload   bool
	version  string
}

func (l *recordingLocator) Nearest(ctx context.Context, service string) ([]v2.Target, error) {
	l.observer.discoveryStarted()
	targets, err := l.base.Nearest(ctx, service)
	if scheduled, ok := l.base.(interface{ LastSchedule() *LocateSchedule }); ok {
		l.observer.recordSchedule(scheduled.LastSchedule())
	}
	if err != nil {
		l.observer.discoveryFailed(err)
		return nil, &sanitizedError{message: Redact(err.Error()), cause: err}
	}
	valid, records := validateTargets(targets, l.download, l.upload, l.version)
	l.observer.discoveryCompleted(records, len(targets)-len(valid))
	if len(valid) == 0 {
		err := fmt.Errorf("Locate returned no usable WSS NDT7 candidates")
		l.observer.discoveryFailed(err)
		return nil, err
	}
	return valid, nil
}

func validateTargets(targets []v2.Target, download, upload bool, version string) ([]v2.Target, []candidateRecord) {
	valid := make([]v2.Target, 0, len(targets))
	records := make([]candidateRecord, 0, len(targets))
	for _, target := range targets {
		hostnames := []string{}
		validTarget := true
		if download {
			hostname, err := validateLocatedURL(target.URLs[downloadURLKey], "/ndt/v7/download", version)
			if err != nil {
				validTarget = false
			} else {
				hostnames = append(hostnames, hostname)
			}
		}
		if upload {
			hostname, err := validateLocatedURL(target.URLs[uploadURLKey], "/ndt/v7/upload", version)
			if err != nil {
				validTarget = false
			} else {
				hostnames = append(hostnames, hostname)
			}
		}
		if !validTarget {
			continue
		}
		candidate := Candidate{Machine: cleanMetadata(target.Machine), Hostname: cleanMetadata(target.Hostname)}
		if target.Location != nil {
			candidate.City = cleanMetadata(target.Location.City)
			candidate.Country = cleanMetadata(target.Location.Country)
		}
		if candidate.Hostname == "" && len(hostnames) > 0 {
			candidate.Hostname = cleanMetadata(hostnames[0])
		}
		valid = append(valid, target)
		records = append(records, candidateRecord{candidate: candidate, hostnames: hostnames})
	}
	return valid, records
}

func validateLocatedURL(rawURL, expectedPath, version string) (string, error) {
	return validateWSSURL(rawURL, expectedPath, true, version)
}

func validateWSSHostPort(hostPort string) (string, error) {
	if hostPort == "" {
		return "", fmt.Errorf("invalid secure NDT7 service URL")
	}
	if strings.HasPrefix(hostPort, "[") {
		if strings.HasSuffix(hostPort, "]") {
			host := hostPort[1 : len(hostPort)-1]
			if host == "" {
				return "", fmt.Errorf("invalid secure NDT7 service URL")
			}
			addr, err := netip.ParseAddr(host)
			if err != nil || addr.Zone() != "" || !addr.Is6() {
				return "", fmt.Errorf("invalid secure NDT7 service URL")
			}
			return host, nil
		}
		host, portText, err := net.SplitHostPort(hostPort)
		if err != nil || host == "" {
			return "", fmt.Errorf("invalid secure NDT7 service URL")
		}
		addr, err := netip.ParseAddr(host)
		if err != nil || addr.Zone() != "" || !addr.Is6() {
			return "", fmt.Errorf("invalid secure NDT7 service URL")
		}
		if err := validatePort(portText); err != nil {
			return "", err
		}
		return host, nil
	}
	if strings.Contains(hostPort, ":") {
		host, portText, err := net.SplitHostPort(hostPort)
		if err != nil || host == "" {
			return "", fmt.Errorf("invalid secure NDT7 service URL")
		}
		if err := validatePort(portText); err != nil {
			return "", err
		}
		return host, nil
	}
	return hostPort, nil
}

func validatePort(portText string) error {
	if portText == "" {
		return fmt.Errorf("invalid secure NDT7 service port")
	}
	for i := 0; i < len(portText); i++ {
		if portText[i] < '0' || portText[i] > '9' {
			return fmt.Errorf("invalid secure NDT7 service port")
		}
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid secure NDT7 service port")
	}
	return nil
}

func validateWSSURL(rawURL, expectedPath string, requireToken bool, version string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "wss" || u.Hostname() == "" || u.Path != expectedPath || u.RawPath != "" || u.User != nil || u.Fragment != "" {
		return "", fmt.Errorf("invalid secure NDT7 service URL")
	}
	host, err := validateWSSHostPort(u.Host)
	if err != nil {
		return "", err
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", fmt.Errorf("invalid NDT7 service query")
	}
	if requireToken && (len(query["access_token"]) != 1 || query.Get("access_token") == "") {
		return "", fmt.Errorf("Locate candidate has no unambiguous access token")
	}
	// Account for metadata that ndt7-client-go adds before its handshake.
	query.Set("client_arch", runtime.GOARCH)
	query.Set("client_library_name", "ndt7-client-go")
	query.Set("client_library_version", ndt7WireLibraryVersion)
	query.Set("client_name", applicationName)
	query.Set("client_os", runtime.GOOS)
	query.Set("client_version", version)
	if len(query.Encode()) > 4096 {
		return "", fmt.Errorf("NDT7 query exceeds 4096 bytes after client metadata")
	}
	return host, nil
}

func cleanMetadata(value string) string {
	value = Redact(value)
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > 256 {
		runes := []rune(value)
		value = string(runes[:256])
	}
	return Redact(value)
}
