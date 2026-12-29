//go:build !windows

package portprobe

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agy-runner/internal/model"
)

var trailingPortRe = regexp.MustCompile(`:(\d+)$`)

type lsofRecord struct {
	pid     int
	command string
	name    string
}

func parseLsofFields(output string) []lsofRecord {
	var records []lsofRecord
	var current *lsofRecord
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) == 0 {
			continue
		}
		tag := line[0]
		value := line[1:]
		switch tag {
		case 'p':
			pid, err := strconv.Atoi(value)
			if err == nil && pid > 0 {
				records = append(records, lsofRecord{pid: pid})
				current = &records[len(records)-1]
			}
		case 'c':
			if current != nil {
				current.command = value
			}
		case 'n':
			if current != nil {
				current.name = value
			}
		}
	}
	return records
}

func extractLocalAddrAndPort(raw string) (addr string, port int, family string) {
	m := trailingPortRe.FindStringSubmatchIndex(raw)
	if len(m) < 4 {
		return "", 0, ""
	}
	p, err := strconv.Atoi(raw[m[2]:m[3]])
	if err != nil || p <= 0 || p > 65535 {
		return "", 0, ""
	}
	addr = raw[:m[0]]
	family = "tcp4"
	if strings.HasPrefix(addr, "[") || strings.Contains(addr, ":") {
		family = "tcp6"
		addr = strings.Trim(addr, "[]")
	}
	return addr, p, family
}

func captureSnapshot(ctx context.Context) (*model.PortSnapshot, error) {
	snap := &model.PortSnapshot{
		CapturedAtMs: time.Now().UnixMilli(),
		Listeners:    make(map[int][]model.ListenerInfo),
		Processes:    make(map[int]model.ProcessInfo),
	}

	lsofCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	out, err := exec.CommandContext(lsofCtx, "lsof", "-Pan", "-iTCP", "-sTCP:LISTEN", "-F", "pcn").Output()
	if err != nil && len(out) == 0 {
		// lsof exits 1 when no listeners match; return empty snapshot cleanly.
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return snap, nil
		}
		return snap, err
	}

	records := parseLsofFields(string(out))
	pidSet := make(map[int]struct{})
	var pidList []string

	for _, rec := range records {
		addr, port, family := extractLocalAddrAndPort(rec.name)
		if port == 0 || rec.pid <= 0 {
			continue
		}
		snap.Listeners[port] = append(snap.Listeners[port], model.ListenerInfo{
			Port:    port,
			PID:     rec.pid,
			Address: addr,
			Family:  family,
		})
		if _, seen := pidSet[rec.pid]; !seen {
			pidSet[rec.pid] = struct{}{}
			pidList = append(pidList, strconv.Itoa(rec.pid))
			snap.Processes[rec.pid] = model.ProcessInfo{
				PID:  rec.pid,
				Name: rec.command,
			}
		}
	}

	// Single batched cwd lookup for all unique listening PIDs.
	if len(pidList) > 0 {
		cwdCtx, cwdCancel := context.WithTimeout(ctx, 2*time.Second)
		defer cwdCancel()
		cwdOut, _ := exec.CommandContext(
			cwdCtx,
			"lsof",
			"-a",
			"-p", strings.Join(pidList, ","),
			"-d", "cwd",
			"-F", "pn",
		).Output()
		for _, rec := range parseLsofFields(string(cwdOut)) {
			if rec.pid <= 0 || rec.name == "" {
				continue
			}
			info := snap.Processes[rec.pid]
			info.PID = rec.pid
			info.Cwd = stripTrailingSeps(strings.TrimSpace(rec.name))
			snap.Processes[rec.pid] = info
		}
	}

	return snap, nil
}

func isPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func sendSignalToPIDOrGroup(pid int, sig syscall.Signal) {
	if pid != os.Getpid() {
		if err := syscall.Kill(-pid, sig); err == nil {
			return
		}
	}
	_ = syscall.Kill(pid, sig)
}

func terminatePID(ctx context.Context, pid int, graceMs int) bool {
	if pid <= 0 {
		return false
	}
	if !isPIDAlive(pid) {
		return true
	}

	sendSignalToPIDOrGroup(pid, syscall.SIGTERM)

	if graceMs < 50 {
		graceMs = 50
	}
	deadline := time.Now().Add(time.Duration(graceMs) * time.Millisecond)
	for time.Now().Before(deadline) {
		if !isPIDAlive(pid) {
			return true
		}
		select {
		case <-ctx.Done():
			return !isPIDAlive(pid)
		case <-time.After(50 * time.Millisecond):
		}
	}

	if isPIDAlive(pid) {
		sendSignalToPIDOrGroup(pid, syscall.SIGKILL)
		killDeadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(killDeadline) {
			if !isPIDAlive(pid) {
				return true
			}
			select {
			case <-ctx.Done():
				return !isPIDAlive(pid)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}

	return !isPIDAlive(pid)
}
