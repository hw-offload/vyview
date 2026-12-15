package exec

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"time"
)

const (
	defaultTimeout = 5 * time.Second
	maxOutputBytes = 2 << 20 // 2 MiB hard output cap
)

// Allowlisted absolute binary paths (no shell, no dynamic binary names).
var (
	JournalctlPath = "/usr/bin/journalctl"
	VtyshPath      = "/usr/bin/vtysh"
	ChronycPath    = "/usr/bin/chronyc"
	SystemctlPath  = "/usr/bin/systemctl"
	NftPath        = "/usr/sbin/nft"
	TCPath         = "/usr/sbin/tc"
	WGPath         = "/usr/bin/wg"
	EthtoolPath    = "/usr/sbin/ethtool"
	UnixChkpwdPath = "/usr/sbin/unix_chkpwd"
	YnlPath        = "/usr/local/bin/ynl"
)

// RunJournalJSON executes the allowlisted read-only `journalctl -o json --no-pager`
// command with strictly typed, bounded parameters (no shell invocation, minimal env).
// Non-empty identifiers restrict output to entries whose SYSLOG_IDENTIFIER is
// one of them.
func RunJournalJSON(ctx context.Context, lines int, since string, identifiers ...string) ([]byte, error) {
	if lines <= 0 {
		lines = 100
	}
	if lines > 500 {
		lines = 500
	}
	args := []string{"-o", "json", "--no-pager", "-n", strconv.Itoa(lines)}
	if since != "" {
		if !validJournalWindow(since) {
			return nil, fmt.Errorf("invalid journal window %q", since)
		}
		args = append(args, "--since", "-"+since)
	}
	if len(identifiers) > MaxJournalIdentifiers {
		return nil, fmt.Errorf("too many journal identifiers (%d > %d)", len(identifiers), MaxJournalIdentifiers)
	}
	for _, id := range identifiers {
		if !IsSafeJournalIdentifier(id) {
			return nil, fmt.Errorf("invalid journal identifier %q", id)
		}
		// Repeated matches on one field are ORed by journalctl.
		args = append(args, "SYSLOG_IDENTIFIER="+id)
	}
	return runAllowlisted(ctx, JournalctlPath, args)
}

// MaxJournalIdentifiers bounds how many SYSLOG_IDENTIFIER matches one query may carry.
const MaxJournalIdentifiers = 16

// JournalBands are the exact syslog priority ranges CountJournal accepts.
// `-p N` alone means N and every more severe level, so each band is a closed range.
var JournalBands = []string{"0..2", "3..3", "4..4", "5..6", "7..7"}

const (
	journalCountTimeout = 20 * time.Second
	maxJournalCountLine = 4 << 10
)

// ErrJournalCountBudget reports that a count stopped at its time budget; the
// lines delivered before it are valid but do not cover the whole window.
var ErrJournalCountBudget = errors.New("journal count exceeded its time budget")

// CountJournal streams one SYSLOG_IDENTIFIER per entry in the window and band
// (`journalctl -o cat --output-fields=SYSLOG_IDENTIFIER`) to each without
// buffering the output. Entries without the field print nothing.
func CountJournal(ctx context.Context, since, band string, each func(identifier []byte)) error {
	if !validJournalWindow(since) {
		return fmt.Errorf("invalid journal window %q", since)
	}
	if !slices.Contains(JournalBands, band) {
		return fmt.Errorf("invalid journal priority band %q", band)
	}
	runCtx, cancel := context.WithTimeout(ctx, journalCountTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, JournalctlPath, "-o", "cat", "--no-pager", "--since", "-"+since,
		"-p", band, "--output-fields=SYSLOG_IDENTIFIER")
	cmd.Env = []string{"LANG=C", "LC_ALL=C", "PATH=/usr/bin:/bin"}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, limit: 4096}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, maxJournalCountLine), maxJournalCountLine)
	for sc.Scan() {
		each(sc.Bytes())
	}
	scanErr := sc.Err()
	if scanErr != nil {
		cancel() // stop journalctl rather than leave it blocked on a full pipe
	}
	waitErr := cmd.Wait()
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		return ErrJournalCountBudget
	}
	if scanErr != nil {
		return fmt.Errorf("journal count: %w", scanErr)
	}
	if waitErr != nil {
		return fmt.Errorf("%s failed: %w (%s)", JournalctlPath, waitErr, bytes.TrimSpace(stderr.Bytes()))
	}
	return nil
}

func validJournalWindow(since string) bool {
	switch since {
	case "1m", "10m", "1h", "6h", "24h", "7d":
		return true
	}
	return false
}

// IsSafeJournalIdentifier accepts SYSLOG_IDENTIFIER values that can be passed
// as a journalctl match without being read as an option or operator.
func IsSafeJournalIdentifier(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		alnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !alnum && (i == 0 || (c != '.' && c != '_' && c != '-' && c != '@' && c != ':')) {
			return false
		}
	}
	return true
}

// RunVtyshJSON executes one of the compile-time allowlisted read-only FRR JSON queries.
func RunVtyshJSON(ctx context.Context, query string) ([]byte, error) {
	var cmd string
	switch query {
	case "ip-route":
		cmd = "show ip route json"
	case "ipv6-route":
		cmd = "show ipv6 route json"
	case "bgp-summary":
		cmd = "show bgp summary json"
	case "bfd-peers":
		cmd = "show bfd peers json"
	default:
		return nil, fmt.Errorf("disallowed vtysh query %q", query)
	}
	return runAllowlisted(ctx, VtyshPath, []string{"-c", cmd})
}

// RunChronyTracking executes read-only `chronyc -c tracking`.
func RunChronyTracking(ctx context.Context) ([]byte, error) {
	return runAllowlisted(ctx, ChronycPath, []string{"-c", "tracking"})
}

// RunChronySources executes read-only `chronyc -n -c sources` (numeric addresses, no DNS lookups).
func RunChronySources(ctx context.Context) ([]byte, error) {
	return runAllowlisted(ctx, ChronycPath, []string{"-n", "-c", "sources"})
}

// RunSystemctlServices lists systemd service states read-only.
func RunSystemctlServices(ctx context.Context) ([]byte, error) {
	return runAllowlisted(ctx, SystemctlPath, []string{"list-units", "--type=service", "--all", "--no-pager", "--no-legend", "--plain"})
}

// RunNftRulesetJSON executes read-only `nft -j list ruleset` (intended for vyview-probe).
func RunNftRulesetJSON(ctx context.Context) ([]byte, error) {
	return runAllowlisted(ctx, NftPath, []string{"-j", "list", "ruleset"})
}

// RunTCQdiscJSON executes read-only `tc -s -j qdisc show` (intended for vyview-probe).
func RunTCQdiscJSON(ctx context.Context) ([]byte, error) {
	return runAllowlisted(ctx, TCPath, []string{"-s", "-j", "qdisc", "show"})
}

// RunWGShowDump executes read-only `wg show all dump` (intended for vyview-probe;
// callers MUST discard private key and PSK columns before returning data).
func RunWGShowDump(ctx context.Context) ([]byte, error) {
	return runAllowlisted(ctx, WGPath, []string{"show", "all", "dump"})
}

// RunEthtoolModule executes read-only `ethtool -m <iface>` after strict interface name validation.
func RunEthtoolModule(ctx context.Context, iface string) ([]byte, error) {
	if !isSafeIfaceName(iface) {
		return nil, fmt.Errorf("invalid interface name %q", iface)
	}
	return runAllowlisted(ctx, EthtoolPath, []string{"-m", iface})
}

// RunEthtoolStats executes read-only `ethtool -S <iface>` after strict interface name validation.
func RunEthtoolStats(ctx context.Context, iface string) ([]byte, error) {
	if !isSafeIfaceName(iface) {
		return nil, fmt.Errorf("invalid interface name %q", iface)
	}
	return runAllowlisted(ctx, EthtoolPath, []string{"-S", iface})
}

// RunYnlAsk executes strictly allowlisted read-only ASK2 Generic Netlink queries
// (`get-info`, `get-muram`, `dump-flows`). Mutating operations are never permitted.
func RunYnlAsk(ctx context.Context, op string) ([]byte, error) {
	switch op {
	case "get-info", "get-muram":
		return runAllowlisted(ctx, YnlPath, []string{"--family", "ask", "--do", op, "--output-json"})
	case "dump-flows":
		return runAllowlisted(ctx, YnlPath, []string{"--family", "ask", "--dump", op, "--output-json"})
	default:
		return nil, fmt.Errorf("disallowed ynl ask operation %q", op)
	}
}

// VerifyUnixPassword validates a local Linux/VyOS account password via
// /usr/sbin/unix_chkpwd without CGO or shell invocation. The password is sent
// solely over stdin (null-terminated) and never appears in argv or logs.
func VerifyUnixPassword(ctx context.Context, username, password string) error {
	if !isSafeUsername(username) {
		return errors.New("invalid username")
	}
	if len(password) == 0 || len(password) > 512 || bytes.IndexByte([]byte(password), 0) >= 0 {
		return errors.New("invalid password")
	}
	runCtx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, UnixChkpwdPath, username, "nonull")
	cmd.Env = []string{"LANG=C", "LC_ALL=C", "PATH=/usr/sbin:/sbin:/usr/bin:/bin"}
	cmd.Stdin = bytes.NewReader(append([]byte(password), 0))
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return errors.New("authentication failed")
	}
	return nil
}

func isSafeUsername(name string) bool {
	if len(name) == 0 || len(name) > 32 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if i == 0 {
			if !((c >= 'a' && c <= 'z') || c == '_') {
				return false
			}
		} else {
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
				return false
			}
		}
	}
	return true
}

func isSafeIfaceName(name string) bool {
	if len(name) == 0 || len(name) > 15 || name[0] == '-' {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func runAllowlisted(ctx context.Context, bin string, args []string) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Env = []string{"LANG=C", "LC_ALL=C", "PATH=/usr/bin:/bin"}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, limit: 4096}

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	out, readErr := io.ReadAll(io.LimitReader(stdout, maxOutputBytes))
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("%s timed out", bin)
		}
		return out, fmt.Errorf("%s failed: %w (%s)", bin, waitErr, bytes.TrimSpace(stderr.Bytes()))
	}
	return out, nil
}

type limitedWriter struct {
	w     io.Writer
	limit int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.limit <= 0 {
		return len(p), nil
	}
	if len(p) > l.limit {
		p = p[:l.limit]
	}
	n, err := l.w.Write(p)
	l.limit -= n
	return len(p), err
}
