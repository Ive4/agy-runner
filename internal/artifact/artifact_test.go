package artifact

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agy-runner/internal/model"
)

func TestFormatBytes(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{-10, "0 B"},
		{512, "512 B"},
		{1536, "1.5 KB"},
		{1024 * 1024 * 150, "150 MB"},
	}
	for _, tc := range cases {
		if got := FormatBytes(tc.in); got != tc.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestVerifyDeliveryArtifactsStaleAndMacOSAppBundle(t *testing.T) {
	tmp := t.TempDir()
	distDir := filepath.Join(tmp, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}

	startedAt := time.Now()
	startedAtMs := startedAt.UnixMilli()

	stalePath := filepath.Join(distDir, "old.dmg")
	if err := os.WriteFile(stalePath, []byte("stale-payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	staleTime := startedAt.Add(-10 * time.Second)
	if err := os.Chtimes(stalePath, staleTime, staleTime); err != nil {
		t.Fatal(err)
	}

	staleRes := VerifyDeliveryArtifacts(context.Background(), model.VerifyArtifactsOptions{
		WorkspacePath: tmp,
		Patterns:      []string{"dist/*.dmg"},
		StartedAtMs:   startedAtMs,
	})
	if staleRes.OK {
		t.Fatalf("expected stale artifact rejected, got %+v", staleRes)
	}
	if staleRes.ErrorSummary != "未产出新文件" {
		t.Fatalf("expected errorSummary '未产出新文件', got %q", staleRes.ErrorSummary)
	}
	if len(staleRes.Artifacts) != 0 {
		t.Fatalf("expected 0 artifacts, got %d", len(staleRes.Artifacts))
	}

	// Create fresh macOS .app bundle with older root dir mtime but newer Contents/MacOS binary.
	appPath := filepath.Join(distDir, "Demo.app")
	macOSDir := filepath.Join(appPath, "Contents", "MacOS")
	if err := os.MkdirAll(macOSDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(macOSDir, "Demo")
	binContent := bytes.Repeat([]byte{1}, 4096)
	if err := os.WriteFile(binPath, binContent, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := []byte("<plist/>")
	if err := os.WriteFile(filepath.Join(appPath, "Contents", "Info.plist"), plist, 0o644); err != nil {
		t.Fatal(err)
	}

	oldBundleTime := startedAt.Add(-10 * time.Second)
	if err := os.Chtimes(appPath, oldBundleTime, oldBundleTime); err != nil {
		t.Fatal(err)
	}
	freshBinTime := startedAt.Add(100 * time.Millisecond)
	if err := os.Chtimes(binPath, freshBinTime, freshBinTime); err != nil {
		t.Fatal(err)
	}

	bundleRes := VerifyDeliveryArtifacts(context.Background(), model.VerifyArtifactsOptions{
		WorkspacePath: tmp,
		Patterns:      []string{"dist/**"},
		StartedAtMs:   startedAtMs,
	})
	if !bundleRes.OK {
		t.Fatalf("expected bundle verification ok, got %+v", bundleRes)
	}
	if len(bundleRes.Artifacts) != 1 {
		t.Fatalf("expected exactly 1 artifact (must not descend into .app), got %d: %+v", len(bundleRes.Artifacts), bundleRes.Artifacts)
	}
	if bundleRes.Primary == nil {
		t.Fatal("expected non-nil Primary")
	}
	if bundleRes.Primary.Name != "Demo.app" {
		t.Fatalf("expected Demo.app, got %q", bundleRes.Primary.Name)
	}
	if !bundleRes.Primary.IsAppBundle {
		t.Fatal("expected IsAppBundle=true")
	}
	wantSize := int64(len(binContent) + len(plist))
	if bundleRes.Primary.SizeBytes != wantSize {
		t.Fatalf("expected SizeBytes=%d, got %d", wantSize, bundleRes.Primary.SizeBytes)
	}
}

func TestExecuteDeliveryActionCustomAndValidation(t *testing.T) {
	tmp := t.TempDir()
	ctx := context.Background()

	res := ExecuteDeliveryAction(ctx, model.ExecuteDeliveryActionOptions{
		Kind: "unknown_kind",
	}, nil)
	if res.OK {
		t.Fatal("expected error for unknown kind")
	}

	resNoPreview := ExecuteDeliveryAction(ctx, model.ExecuteDeliveryActionOptions{
		Kind:         "preview_static",
		ArtifactPath: tmp,
	}, nil)
	if resNoPreview.OK {
		t.Fatal("expected error when previewer is nil")
	}

	resCmd := ExecuteDeliveryAction(ctx, model.ExecuteDeliveryActionOptions{
		Kind:          "custom_command",
		Command:       "echo ok",
		WorkspacePath: tmp,
	}, nil)
	if !resCmd.OK {
		t.Fatalf("expected custom_command ok, got %+v", resCmd)
	}
}
