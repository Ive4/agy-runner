package preview

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"agy-runner/internal/artifact"
	"agy-runner/internal/model"
)

type rawResponse struct {
	statusCode  int
	contentType string
	body        string
}

func rawHTTPGet(t *testing.T, serverURL, rawPath string) rawResponse {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	_, err = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", rawPath, parsed.Host)
	if err != nil {
		t.Fatal(err)
	}

	reader := bufio.NewReader(conn)
	statusLine, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var code int
	if fields := strings.Fields(statusLine); len(fields) >= 2 {
		code, _ = strconv.Atoi(fields[1])
	}

	var contentType string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Type") {
			contentType = strings.TrimSpace(v)
		}
	}
	bodyBytes, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return rawResponse{
		statusCode:  code,
		contentType: contentType,
		body:        string(bodyBytes),
	}
}

func TestStaticPreviewMimeSpaReuseAndTraversal(t *testing.T) {
	tmp := t.TempDir()
	webRoot := filepath.Join(tmp, "site")
	assetsDir := filepath.Join(webRoot, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webRoot, "index.html"), []byte("<html><body>SPA_ROOT</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app.js"), []byte(`console.log("ok");`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "secret.txt"), []byte("TOP_SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := New()
	defer func() { _ = mgr.CloseAll() }()

	srv1, err := mgr.EnsurePreviewServer(webRoot)
	if err != nil {
		t.Fatal(err)
	}
	srv2, err := mgr.EnsurePreviewServer(webRoot + string(filepath.Separator))
	if err != nil {
		t.Fatal(err)
	}
	if srv1.URL != srv2.URL {
		t.Fatalf("expected server reuse: %q vs %q", srv1.URL, srv2.URL)
	}
	if got := len(mgr.ListPreviews()); got != 1 {
		t.Fatalf("expected 1 active preview, got %d", got)
	}

	home := rawHTTPGet(t, srv1.URL, "/")
	if home.statusCode != 200 || !strings.Contains(home.contentType, "text/html") || !strings.Contains(home.body, "SPA_ROOT") {
		t.Fatalf("unexpected home response: %+v", home)
	}

	js := rawHTTPGet(t, srv1.URL, "/assets/app.js")
	if js.statusCode != 200 || !strings.Contains(js.contentType, "javascript") {
		t.Fatalf("unexpected js response: %+v", js)
	}

	spa := rawHTTPGet(t, srv1.URL, "/dashboard/settings")
	if spa.statusCode != 200 || !strings.Contains(spa.body, "SPA_ROOT") {
		t.Fatalf("unexpected spa fallback response: %+v", spa)
	}

	missingAsset := rawHTTPGet(t, srv1.URL, "/assets/missing.css")
	if missingAsset.statusCode != 404 {
		t.Fatalf("expected 404 for missing asset, got %d", missingAsset.statusCode)
	}

	traversal := rawHTTPGet(t, srv1.URL, "/../secret.txt")
	if traversal.statusCode != 403 || strings.Contains(traversal.body, "TOP_SECRET") {
		t.Fatalf("expected 403 blocking traversal, got %+v", traversal)
	}

	encodedTraversal := rawHTTPGet(t, srv1.URL, "/%2e%2e/secret.txt")
	if encodedTraversal.statusCode != 403 || strings.Contains(encodedTraversal.body, "TOP_SECRET") {
		t.Fatalf("expected 403 blocking encoded traversal, got %+v", encodedTraversal)
	}

	nullByte := rawHTTPGet(t, srv1.URL, "/index.html%00.txt")
	if nullByte.statusCode != 403 {
		t.Fatalf("expected 403 blocking null byte, got %d", nullByte.statusCode)
	}

	actionRes := artifact.ExecuteDeliveryAction(context.Background(), model.ExecuteDeliveryActionOptions{
		Kind:          "preview_static",
		ArtifactPath:  filepath.Join(webRoot, "index.html"),
		WorkspacePath: tmp,
	}, mgr)
	if !actionRes.OK || actionRes.PreviewURL != srv1.URL {
		t.Fatalf("unexpected ExecuteDeliveryAction preview_static result: %+v", actionRes)
	}
}
