//go:build windows

package portprobe

import (
	"context"
	"net"
	"os"
	"strings"
	"sync"
	"testing"

	"agy-runner/internal/model"
)

func TestWindowsLivePEBSelfTest(t *testing.T) {
	pid := os.Getpid()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd failed: %v", err)
	}
	expectedCwd := stripTrailingSeps(wd)

	info := inspectProcessWindows(pid)
	t.Logf("PEB self-test pid=%d name=%q cwd=%q cmd=%q", info.PID, info.Name, info.Cwd, info.CommandLine)

	if info.PID != pid {
		t.Fatalf("expected PID %d, got %d", pid, info.PID)
	}
	if info.Name == "" {
		t.Fatal("expected non-empty executable basename from QueryFullProcessImageNameW")
	}
	if !strings.EqualFold(stripTrailingSeps(info.Cwd), expectedCwd) {
		t.Fatalf("PEB CurrentDirectory mismatch: got %q, want %q", info.Cwd, expectedCwd)
	}
	if info.CommandLine == "" {
		t.Fatal("expected non-empty PEB CommandLine")
	}
	if !strings.Contains(strings.ToLower(info.CommandLine), strings.ToLower(os.Args[0])) {
		t.Fatalf("PEB CommandLine %q does not contain os.Args[0] %q", info.CommandLine, os.Args[0])
	}
}

func TestWindowsLiveTCPListenerSnapshotAndCache(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen failed: %v", err)
	}
	defer func() { _ = ln.Close() }()

	port := ln.Addr().(*net.TCPAddr).Port
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd failed: %v", err)
	}
	pid := os.Getpid()
	ctx := context.Background()
	prober := New()

	// Concurrent Snapshot calls should succeed via singleflight without error.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := prober.Snapshot(ctx, false)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Snapshot error: %v", err)
		}
	}

	snap, err := prober.Snapshot(ctx, true)
	if err != nil {
		t.Fatalf("Snapshot(forceFresh=true) failed: %v", err)
	}

	listeners := snap.Listeners[port]
	if len(listeners) == 0 {
		t.Fatalf("expected Snapshot to contain live listener on port %d", port)
	}
	foundSelf := false
	for _, l := range listeners {
		if l.PID == pid {
			foundSelf = true
			break
		}
	}
	if !foundSelf {
		t.Fatalf("expected listener on port %d owned by PID %d, got %+v", port, pid, listeners)
	}

	owner := InspectPortOwnerFromSnapshot(snap, port, wd)
	if !owner.Occupied || owner.PID != pid || owner.Relation != "same-project" {
		t.Fatalf("expected occupied same-project owner pid=%d for port %d, got %+v", pid, port, owner)
	}

	cachedOwner, err := prober.InspectPortOwner(ctx, port, wd, false)
	if err != nil {
		t.Fatalf("InspectPortOwner cached failed: %v", err)
	}
	if !cachedOwner.Occupied || cachedOwner.PID != pid || cachedOwner.Relation != "same-project" {
		t.Fatalf("unexpected cached owner: %+v", cachedOwner)
	}

	if !prober.ProbePortReady(ctx, model.ProbeOptions{Port: port, Protocol: "tcp", TimeoutMs: 500}) {
		t.Fatalf("expected ProbePortReady true for live port %d", port)
	}

	prober.InvalidatePort(port)
	_ = ln.Close()
	ownerAfter, err := prober.InspectPortOwner(ctx, port, wd, false)
	if err != nil {
		t.Fatalf("InspectPortOwner after invalidate failed: %v", err)
	}
	if ownerAfter.Occupied {
		t.Fatalf("expected port %d unoccupied after close + invalidate, got %+v", port, ownerAfter)
	}
}

func TestWindowsCommandLineFallbackClassification(t *testing.T) {
	ws := `C:\Projects\demo-app`
	// Launched from unrelated parent dir, but commandLine references workspace path.
	rel, matched := classifyRelation(ws, `C:\Windows\System32`, `node.exe "C:\Projects\demo-app\server.mjs" --port 3000`)
	if rel != "same-project" {
		t.Fatalf("expected same-project from commandLine fallback, got %q (matched=%q)", rel, matched)
	}
	// Completely unrelated cwd and commandLine.
	rel2, _ := classifyRelation(ws, `C:\Projects\other-app`, `node.exe "C:\Projects\other-app\server.mjs"`)
	if rel2 != "other-process" {
		t.Fatalf("expected other-process, got %q", rel2)
	}
}
