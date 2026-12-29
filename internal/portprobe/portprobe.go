package portprobe

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"agy-runner/internal/model"
)

// DefaultSnapshotTTL is the duration a port listener snapshot stays fresh in cache.
const DefaultSnapshotTTL = 2500 * time.Millisecond

var (
	ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	urlRe  = regexp.MustCompile(`(?i)https?://(?:\[[0-9a-f:]+\]|[^\s"'<>()[\]:/?#]+)(?::\d+)?(?:[/?#][^\s"'<>()[\]]*)?`)
)

var localHosts = map[string]struct{}{
	"127.0.0.1": {},
	"0.0.0.0":   {},
	"::1":       {},
	"[::1]":     {},
}

type snapshotCall struct {
	done  chan struct{}
	fresh bool
	gen   uint64
	snap  *model.PortSnapshot
	err   error
}

// Prober implements model.PortProber with TTL-cached, singleflight listener snapshots.
type Prober struct {
	ttl time.Duration

	mu       sync.Mutex
	cached   *model.PortSnapshot
	cachedAt time.Time
	gen      uint64
	inFlight *snapshotCall
}

var _ model.PortProber = (*Prober)(nil)

// New creates a new Prober with the default 2500ms snapshot cache TTL.
func New() *Prober {
	return &Prober{ttl: DefaultSnapshotTTL}
}

// NewWithTTL creates a new Prober with a custom snapshot cache TTL.
func NewWithTTL(ttl time.Duration) *Prober {
	if ttl < 0 {
		ttl = 0
	}
	return &Prober{ttl: ttl}
}

// ExtractURLsFromText strips ANSI escape codes, extracts HTTP(S) URLs, normalizes
// loopback hosts to "localhost", and deduplicates while preserving discovery order.
func ExtractURLsFromText(text string) []model.ExtractedURL {
	if text == "" {
		return []model.ExtractedURL{}
	}
	cleaned := ansiRe.ReplaceAllString(text, "")
	matches := urlRe.FindAllString(cleaned, -1)
	if len(matches) == 0 {
		return []model.ExtractedURL{}
	}

	seen := make(map[string]struct{}, len(matches))
	results := make([]model.ExtractedURL, 0, len(matches))

	for _, raw := range matches {
		raw = strings.TrimRight(raw, ".,;:!?")
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" {
			continue
		}
		protocol := "http"
		if strings.EqualFold(parsed.Scheme, "https") {
			protocol = "https"
		} else if !strings.EqualFold(parsed.Scheme, "http") {
			continue
		}

		var port int
		portStr := parsed.Port()
		if portStr != "" {
			p, err := strconv.Atoi(portStr)
			if err != nil || p <= 0 || p > 65535 {
				continue
			}
			port = p
		} else if protocol == "https" {
			port = 443
		} else {
			port = 80
		}

		hostname := parsed.Hostname()
		_, isLocal := localHosts[strings.ToLower(hostname)]
		displayHost := hostname
		if isLocal {
			displayHost = "localhost"
		} else if strings.Contains(displayHost, ":") {
			displayHost = "[" + displayHost + "]"
		}

		includePort := portStr != "" ||
			(protocol == "http" && port != 80) ||
			(protocol == "https" && port != 443)
		pathname := parsed.Path
		if pathname == "/" {
			pathname = ""
		}

		var normalizedURL string
		if includePort {
			normalizedURL = fmt.Sprintf("%s://%s:%d%s", protocol, displayHost, port, pathname)
		} else {
			normalizedURL = fmt.Sprintf("%s://%s%s", protocol, displayHost, pathname)
		}

		if _, dup := seen[normalizedURL]; dup {
			continue
		}
		seen[normalizedURL] = struct{}{}
		results = append(results, model.ExtractedURL{
			URL:      normalizedURL,
			Port:     port,
			Protocol: protocol,
		})
	}

	return results
}

// ExtractURLsFromText delegates to the package-level ExtractURLsFromText.
func (p *Prober) ExtractURLsFromText(text string) []model.ExtractedURL {
	return ExtractURLsFromText(text)
}

// ProbePortReady performs a TCP dial or HTTP(S) GET readiness check with timeout.
func ProbePortReady(ctx context.Context, opts model.ProbeOptions) bool {
	if opts.Port <= 0 || opts.Port > 65535 {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	host := opts.Host
	if host == "" {
		host = "127.0.0.1"
	}
	protocol := opts.Protocol
	if protocol == "" {
		protocol = "tcp"
	}
	healthPath := opts.HealthPath
	if healthPath == "" {
		healthPath = "/"
	} else if !strings.HasPrefix(healthPath, "/") {
		healthPath = "/" + healthPath
	}
	timeoutMs := opts.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = 800
	}

	timeout := time.Duration(timeoutMs) * time.Millisecond
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	addr := net.JoinHostPort(host, strconv.Itoa(opts.Port))

	if protocol == "http" || protocol == "https" {
		tr := &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // local dev server self-signed certs
			DisableKeepAlives: true,
		}
		defer tr.CloseIdleConnections()
		client := &http.Client{
			Transport: tr,
			Timeout:   timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		targetURL := fmt.Sprintf("%s://%s%s", protocol, addr, healthPath)
		req, err := http.NewRequestWithContext(pctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return false
		}
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return true
	}

	var dialer net.Dialer
	conn, err := dialer.DialContext(pctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// ProbePortReady delegates to the package-level ProbePortReady.
func (p *Prober) ProbePortReady(ctx context.Context, opts model.ProbeOptions) bool {
	return ProbePortReady(ctx, opts)
}

// Snapshot returns a cached or freshly captured TCP listener snapshot using
// singleflight deduplication across concurrent callers.
func (p *Prober) Snapshot(ctx context.Context, forceFresh bool) (*model.PortSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	p.mu.Lock()
	if !forceFresh && p.cached != nil && time.Since(p.cachedAt) < p.ttl {
		snap := p.cached
		p.mu.Unlock()
		return snap, nil
	}
	if call := p.inFlight; call != nil && (!forceFresh || call.fresh) {
		p.mu.Unlock()
		select {
		case <-call.done:
			return call.snap, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	call := &snapshotCall{
		done:  make(chan struct{}),
		fresh: forceFresh,
		gen:   p.gen,
	}
	p.inFlight = call
	p.mu.Unlock()

	snap, err := captureSnapshot(ctx)

	p.mu.Lock()
	call.snap = snap
	call.err = err
	if p.inFlight == call {
		p.inFlight = nil
	}
	if err == nil && snap != nil && p.gen == call.gen {
		p.cached = snap
		p.cachedAt = time.Now()
	}
	close(call.done)
	p.mu.Unlock()

	return snap, err
}

// InvalidateCache invalidates the cached listener snapshot so the next read refreshes.
func (p *Prober) InvalidateCache() {
	p.InvalidatePort(0)
}

// InvalidatePort invalidates the cached listener snapshot so the next read refreshes.
func (p *Prober) InvalidatePort(_ int) {
	p.mu.Lock()
	p.cached = nil
	p.cachedAt = time.Time{}
	p.gen++
	p.mu.Unlock()
}

// InspectPortOwnerFromSnapshot resolves ownership and workspace relation for a port
// using an already-captured PortSnapshot without performing any OS syscalls.
func (p *Prober) InspectPortOwnerFromSnapshot(snap *model.PortSnapshot, port int, workspacePath string) model.PortOwnerInfo {
	return InspectPortOwnerFromSnapshot(snap, port, workspacePath)
}

// InspectPortOwnerFromSnapshot resolves ownership and workspace relation for a port
// using an already-captured PortSnapshot without performing any OS syscalls.
func InspectPortOwnerFromSnapshot(snap *model.PortSnapshot, port int, workspacePath string) model.PortOwnerInfo {
	if snap == nil || port <= 0 || port > 65535 {
		return model.PortOwnerInfo{Occupied: false}
	}
	listeners := snap.Listeners[port]
	if len(listeners) == 0 {
		return model.PortOwnerInfo{Occupied: false}
	}
	owner := listeners[0]
	proc := snap.Processes[owner.PID]
	relation, matchedDir := classifyRelation(workspacePath, proc.Cwd, proc.CommandLine)
	cwd := proc.Cwd
	if cwd == "" {
		cwd = matchedDir
	} else {
		cwd = normalizePath(cwd)
	}
	return model.PortOwnerInfo{
		Occupied: true,
		Relation: relation,
		PID:      owner.PID,
		Command:  proc.Name,
		Cwd:      cwd,
	}
}

// InspectPortOwner inspects who is listening on port using the snapshot cache.
func (p *Prober) InspectPortOwner(ctx context.Context, port int, workspacePath string, forceFresh bool) (model.PortOwnerInfo, error) {
	if port <= 0 || port > 65535 {
		return model.PortOwnerInfo{Occupied: false}, nil
	}
	snap, err := p.Snapshot(ctx, forceFresh)
	if err != nil {
		return model.PortOwnerInfo{Occupied: false}, err
	}
	return InspectPortOwnerFromSnapshot(snap, port, workspacePath), nil
}

// TerminatePID terminates a process (and its tree/group) with a grace wait.
func (p *Prober) TerminatePID(ctx context.Context, pid int, graceMs int) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	return terminatePID(ctx, pid, graceMs)
}

// TerminatePortOwner forces a fresh snapshot lookup for port, terminates its owner PID,
// and invalidates the snapshot cache.
func (p *Prober) TerminatePortOwner(ctx context.Context, port int, graceMs int) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	info, err := p.InspectPortOwner(ctx, port, "", true)
	if err != nil || !info.Occupied || info.PID <= 0 {
		return true
	}
	ok := p.TerminatePID(ctx, info.PID, graceMs)
	p.InvalidatePort(port)
	return ok
}
