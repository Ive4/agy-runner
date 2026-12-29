package portprobe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"agy-runner/internal/model"
)

func TestExtractURLsFromText(t *testing.T) {
	text := "\x1b[32m➜  Local:\x1b[0m   http://127.0.0.1:5174/\n" +
		"➜  Network: http://0.0.0.0:3000/api\n" +
		"➜  IPv6:    http://[::1]:8080/\n" +
		"➜  Secure:  https://127.0.0.1:8443/health.\n" +
		"➜  Dup:     http://localhost:5174/\n"

	got := ExtractURLsFromText(text)
	want := []model.ExtractedURL{
		{URL: "http://localhost:5174", Port: 5174, Protocol: "http"},
		{URL: "http://localhost:3000/api", Port: 3000, Protocol: "http"},
		{URL: "http://localhost:8080", Port: 8080, Protocol: "http"},
		{URL: "https://localhost:8443/health", Port: 8443, Protocol: "https"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractURLsFromText mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}

	if empty := ExtractURLsFromText(""); len(empty) != 0 {
		t.Fatalf("expected empty slice for empty input, got %+v", empty)
	}
}

func TestProbePortReady(t *testing.T) {
	ctx := context.Background()

	// Invalid ports
	if ProbePortReady(ctx, model.ProbeOptions{Port: 0}) {
		t.Fatal("port 0 must not be ready")
	}
	if ProbePortReady(ctx, model.ProbeOptions{Port: 70000}) {
		t.Fatal("port 70000 must not be ready")
	}

	// HTTP readiness
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound) // Any HTTP response proves ready.
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	if !ProbePortReady(ctx, model.ProbeOptions{Port: port, Protocol: "tcp", TimeoutMs: 500}) {
		t.Fatalf("expected TCP port %d ready", port)
	}
	if !ProbePortReady(ctx, model.ProbeOptions{Port: port, Protocol: "http", HealthPath: "/health", TimeoutMs: 500}) {
		t.Fatalf("expected HTTP port %d ready", port)
	}

	// HTTPS self-signed readiness
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
	tlsLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	tlsSrv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })}
	go func() { _ = tlsSrv.Serve(tlsLn) }()
	defer func() { _ = tlsSrv.Close() }()

	tlsPort := tlsLn.Addr().(*net.TCPAddr).Port
	if !ProbePortReady(ctx, model.ProbeOptions{Port: tlsPort, Protocol: "https", TimeoutMs: 1000}) {
		t.Fatalf("expected HTTPS self-signed port %d ready", tlsPort)
	}

	// Closed port must fail
	srv.Close()
	if ProbePortReady(ctx, model.ProbeOptions{Port: port, Protocol: "tcp", TimeoutMs: 250}) {
		t.Fatalf("expected closed port %d not ready", port)
	}
}

func TestInspectPortOwnerFromSnapshotRelations(t *testing.T) {
	tmp := t.TempDir()
	mainRepo := filepath.Join(tmp, "repo-main")
	subDir := filepath.Join(mainRepo, "apps", "web")
	worktree := filepath.Join(tmp, "repo-wt")
	other := filepath.Join(tmp, "other-proj")

	for _, d := range []string{filepath.Join(mainRepo, ".git", "worktrees", "wt1"), subDir, worktree, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Make repo-wt a valid linked git worktree pointing at mainRepo/.git/worktrees/wt1
	wtGitDir := filepath.Join(mainRepo, ".git", "worktrees", "wt1")
	if err := os.WriteFile(filepath.Join(wtGitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	snap := &model.PortSnapshot{
		Listeners: map[int][]model.ListenerInfo{
			3001: {{Port: 3001, PID: 101, Family: "tcp4"}},
			3002: {{Port: 3002, PID: 102, Family: "tcp4"}},
			3003: {{Port: 3003, PID: 103, Family: "tcp4"}},
		},
		Processes: map[int]model.ProcessInfo{
			101: {PID: 101, Name: "node", Cwd: subDir},
			102: {PID: 102, Name: "node", Cwd: worktree},
			103: {PID: 103, Name: "python", Cwd: other},
		},
	}

	if got := InspectPortOwnerFromSnapshot(snap, 3001, mainRepo); !got.Occupied || got.Relation != "same-project" || got.PID != 101 {
		t.Fatalf("expected same-project for 3001, got %+v", got)
	}
	if got := InspectPortOwnerFromSnapshot(snap, 3002, mainRepo); !got.Occupied || got.Relation != "sibling-worktree" || got.PID != 102 {
		t.Fatalf("expected sibling-worktree for 3002, got %+v", got)
	}
	if got := InspectPortOwnerFromSnapshot(snap, 3003, mainRepo); !got.Occupied || got.Relation != "other-process" || got.PID != 103 {
		t.Fatalf("expected other-process for 3003, got %+v", got)
	}
	if got := InspectPortOwnerFromSnapshot(snap, 9999, mainRepo); got.Occupied {
		t.Fatalf("expected unoccupied for 9999, got %+v", got)
	}
}
