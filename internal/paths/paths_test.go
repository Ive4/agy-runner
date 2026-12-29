package paths

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestResolveDataDirAndPaths(t *testing.T) {
	tmp := t.TempDir()
	custom := filepath.Join(tmp, "custom-data")
	got := ResolveDataDirFromEnv(func(k string) string {
		if k == "AGY_RUNNER_DATA_DIR" {
			return "  " + custom + "  "
		}
		return ""
	})
	want, _ := filepath.Abs(custom)
	if got != want {
		t.Fatalf("ResolveDataDirFromEnv = %q, want %q", got, want)
	}

	def := ResolveDataDirFromEnv(func(string) string { return "" })
	if !strings.HasSuffix(def, filepath.Join(".gemini", "antigravity", "plugin_data", "agy-runner")) {
		t.Fatalf("unexpected default dataDir: %q", def)
	}

	if got := ResolveDaemonInfoPath(custom); got != filepath.Join(custom, "daemon.json") {
		t.Fatalf("ResolveDaemonInfoPath = %q", got)
	}
	if got := ResolveUiPrefsPath(custom, "abc123"); got != filepath.Join(custom, "ui-prefs", "abc123.json") {
		t.Fatalf("ResolveUiPrefsPath = %q", got)
	}
	cfg := ResolveProjectConfigPath(tmp)
	wantCfg := filepath.Join(NormalizeWorkspacePath(tmp), ".agents", "agy-runner.json")
	if cfg != wantCfg {
		t.Fatalf("ResolveProjectConfigPath = %q, want %q", cfg, wantCfg)
	}
	if ResolveProjectConfigPath("") != "" {
		t.Fatalf("expected empty config path for empty workspace")
	}
}

func TestStripTrailingSeparatorsAndComparisons(t *testing.T) {
	winCases := []struct{ in, want string }{
		{`d:\`, `D:\`},
		{`D:\\\`, `D:\`},
		{`D:/`, `D:\`},
		{`D:\Projects\foo\\\`, `D:\Projects\foo`},
		{`\\server\share\`, `\\server\share`},
		{`\\server\share\sub\\\`, `\\server\share\sub`},
		{"", ""},
	}
	for _, tc := range winCases {
		if got := StripTrailingSeparatorsForPlatform(tc.in, "win32"); got != tc.want {
			t.Errorf("win32 strip(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	posixCases := []struct{ in, want string }{
		{"/", "/"},
		{"///", "/"},
		{"/tmp/foo///", "/tmp/foo"},
		{"/tmp/foo", "/tmp/foo"},
		{"", ""},
	}
	for _, tc := range posixCases {
		if got := StripTrailingSeparatorsForPlatform(tc.in, "darwin"); got != tc.want {
			t.Errorf("posix strip(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if !IsPathEqualForPlatform(`D:\Projects\App\`, `d:/projects/app`, "win32") {
		t.Errorf("expected win32 paths to be equal")
	}
	if IsPathEqualForPlatform(`/tmp/App`, `/tmp/app`, "linux") {
		t.Errorf("expected linux paths to be case-sensitive")
	}
	if !IsPathInsideDirForPlatform(`D:\Projects\App`, `d:/projects/app/sub/dir`, "win32") {
		t.Errorf("expected nested win32 path inside dir")
	}
	if IsPathInsideDirForPlatform(`D:\Projects\App`, `d:\projects\app-other`, "win32") {
		t.Errorf("prefix collision must not match IsPathInsideDir")
	}
	if !IsPathInsideDirForPlatform(`/tmp/app`, `/tmp/app`, "linux") {
		t.Errorf("same path should be inside dir")
	}
	if IsPathInsideDirForPlatform(`/tmp/app`, `/tmp/app2/x`, "linux") {
		t.Errorf("posix prefix collision must not match")
	}
}

func TestNormalizeWorkspacePathAndProjectIDs(t *testing.T) {
	tmp := t.TempDir()
	norm := NormalizeWorkspacePath(tmp + string(filepath.Separator))
	if norm == "" {
		t.Fatalf("NormalizeWorkspacePath returned empty for %q", tmp)
	}
	if runtime.GOOS == "windows" {
		if len(norm) < 3 || norm[0] < 'A' || norm[0] > 'Z' || norm[1] != ':' || norm[2] != '\\' {
			t.Fatalf("expected uppercase Windows drive path, got %q", norm)
		}
		lowerDrive := strings.ToLower(norm[:1]) + norm[1:]
		slashPath := "/" + strings.ReplaceAll(lowerDrive, `\`, "/")
		encodedURI := "file:///" + lowerDrive[:1] + "%3A" + strings.ReplaceAll(lowerDrive[2:], `\`, "/")
		rawURI := "file://" + tmp + "/"
		localhostURI := "file://localhost/" + strings.ReplaceAll(lowerDrive, `\`, "/")

		for _, candidate := range []string{lowerDrive, slashPath, encodedURI, rawURI, localhostURI} {
			if got := NormalizeWorkspacePath(candidate); got != norm {
				t.Errorf("NormalizeWorkspacePath(%q) = %q, want %q", candidate, got, norm)
			}
			if gotID := ComputeProjectID(candidate); gotID != ComputeProjectID(norm) {
				t.Errorf("ComputeProjectID(%q) = %q, want %q", candidate, gotID, ComputeProjectID(norm))
			}
		}

		// Verify parity with existing plugin_data/agy-runner/projects/*.json hashes.
		known := []struct{ ws, id string }{
			{`D:\Projects\ToTalk`, "063807a561ff"},
			{`D:\Projects\yudao-cloud`, "15b801a39466"},
			{`D:\Projects\h5-group`, "2b88a85403a8"},
		}
		for _, tc := range known {
			sum := sha1.Sum([]byte(tc.ws))
			want := hex.EncodeToString(sum[:])[:12]
			if want != tc.id {
				t.Fatalf("SHA-1 formula mismatch for %q: got %q, want %q", tc.ws, want, tc.id)
			}
			if _, err := os.Stat(tc.ws); err == nil {
				if got := ComputeProjectID(tc.ws); got != tc.id {
					t.Errorf("ComputeProjectID(%q) = %q, want %q", tc.ws, got, tc.id)
				}
			}
		}
	} else {
		fromURI := NormalizeWorkspacePath("file://" + tmp + "/")
		if fromURI != norm {
			t.Fatalf("NormalizeWorkspacePath(file://) = %q, want %q", fromURI, norm)
		}
		if strings.HasSuffix(norm, "/") {
			t.Fatalf("expected no trailing slash: %q", norm)
		}
	}

	// Spaces & percent-encoding
	spaceDir := filepath.Join(tmp, "my app dir")
	if err := os.MkdirAll(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	spaceNorm := NormalizeWorkspacePath(spaceDir)
	var spaceURI string
	if runtime.GOOS == "windows" {
		spaceURI = "file:///" + strings.ReplaceAll(strings.ReplaceAll(spaceNorm, `\`, "/"), " ", "%20")
	} else {
		spaceURI = "file://" + strings.ReplaceAll(spaceNorm, " ", "%20")
	}
	if got := NormalizeWorkspacePath(spaceURI); got != spaceNorm {
		t.Errorf("percent-decoded space URI = %q, want %q", got, spaceNorm)
	}

	// Reject encoded slashes
	if got := NormalizeWorkspacePath("file:///tmp/a%2Fb"); got != "" {
		t.Errorf("expected encoded slash URI to be rejected, got %q", got)
	}

	// Deduplication & multi-root ID parity
	dirA := filepath.Join(tmp, "alpha")
	dirB := filepath.Join(tmp, "beta")
	_ = os.MkdirAll(dirA, 0o755)
	_ = os.MkdirAll(dirB, 0o755)

	deduped := NormalizeWorkspacePaths([]string{dirA, dirB, dirA + string(filepath.Separator)}, dirA)
	if len(deduped) != 2 {
		t.Fatalf("expected 2 unique paths, got %v", deduped)
	}
	mr1 := ComputeMultiRootProjectID([]string{dirB, dirA})
	mr2 := ComputeMultiRootProjectID([]string{dirA, dirB, dirA})
	if len(mr1) != 12 || mr1 != mr2 {
		t.Fatalf("multi-root ID unstable: %q vs %q", mr1, mr2)
	}
	keys := []string{NormalizeWorkspacePath(dirA), NormalizeWorkspacePath(dirB)}
	if runtime.GOOS == "windows" {
		keys[0] = strings.ToLower(keys[0])
		keys[1] = strings.ToLower(keys[1])
	}
	if keys[0] > keys[1] {
		keys[0], keys[1] = keys[1], keys[0]
	}
	sum := sha1.Sum([]byte("multi-root:\n" + strings.Join(keys, "\n")))
	wantMR := hex.EncodeToString(sum[:])[:12]
	if mr1 != wantMR {
		t.Fatalf("multi-root ID = %q, want %q", mr1, wantMR)
	}
}

func TestResolveGitInfoAndCacheInvalidation(t *testing.T) {
	ClearGitCache()
	tmp := t.TempDir()
	mainRepo := filepath.Join(tmp, "main-repo")
	worktreeDir := filepath.Join(tmp, "wt-feature")
	mainGitDir := filepath.Join(mainRepo, ".git")
	wtMetaDir := filepath.Join(mainGitDir, "worktrees", "wt-feature")

	if err := os.MkdirAll(wtMetaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mainGitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(worktreeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktreeDir, ".git"), []byte("gitdir: "+wtMetaDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtMetaDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wtHeadPath := filepath.Join(wtMetaDir, "HEAD")
	if err := os.WriteFile(wtHeadPath, []byte("ref: refs/heads/feat/runner-ui\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	wantCommon := NormalizeWorkspacePath(mainGitDir)

	mainInfo := ResolveGitInfo(mainRepo)
	if mainInfo.IsWorktree {
		t.Fatalf("main repo should not be marked as worktree")
	}
	if mainInfo.Branch == nil || *mainInfo.Branch != "main" {
		t.Fatalf("main branch = %v, want main", mainInfo.Branch)
	}
	if mainInfo.GitCommonDir == nil || *mainInfo.GitCommonDir != wantCommon {
		t.Fatalf("main gitCommonDir = %v, want %q", mainInfo.GitCommonDir, wantCommon)
	}

	wtInfo := ResolveGitInfo(worktreeDir)
	if !wtInfo.IsWorktree {
		t.Fatalf("worktree should be marked IsWorktree=true")
	}
	if wtInfo.Branch == nil || *wtInfo.Branch != "feat/runner-ui" {
		t.Fatalf("worktree branch = %v, want feat/runner-ui", wtInfo.Branch)
	}
	if wtInfo.GitCommonDir == nil || *wtInfo.GitCommonDir != wantCommon {
		t.Fatalf("worktree gitCommonDir = %v, want %q", wtInfo.GitCommonDir, wantCommon)
	}
	if got := ResolveGitCommonDir(worktreeDir); got == nil || *got != wantCommon {
		t.Fatalf("ResolveGitCommonDir = %v, want %q", got, wantCommon)
	}

	// Verify cache invalidates when HEAD changes (including detached SHA).
	nextContent := []byte("0123456789abcdef0123456789abcdef01234567\n")
	if err := os.WriteFile(wtHeadPath, nextContent, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(wtHeadPath, future, future)

	wtUpdated := ResolveGitInfo(worktreeDir)
	if wtUpdated.Branch == nil || *wtUpdated.Branch != "0123456" {
		t.Fatalf("detached HEAD branch = %v, want 0123456", wtUpdated.Branch)
	}

	// Verify subdirectory inherits parent .git
	subDir := filepath.Join(mainRepo, "packages", "web")
	_ = os.MkdirAll(subDir, 0o755)
	subInfo := ResolveGitInfo(subDir)
	if subInfo.GitCommonDir == nil || *subInfo.GitCommonDir != wantCommon {
		t.Fatalf("subDir gitCommonDir = %v, want %q", subInfo.GitCommonDir, wantCommon)
	}

	// Verify DiscoverChildGitRepos skips dotfiles and node_modules
	parent := filepath.Join(tmp, "parent")
	for _, d := range []string{"repo-b", "repo-a", ".hidden", "node_modules"} {
		gitDir := filepath.Join(parent, d, ".git")
		_ = os.MkdirAll(gitDir, 0o755)
		_ = os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/"+d+"\n"), 0o644)
	}
	children := DiscoverChildGitRepos(parent)
	if len(children) != 2 || children[0].ID != "repo-a" || children[1].ID != "repo-b" {
		t.Fatalf("unexpected children: %+v", children)
	}
}

func TestWriteJSONAtomicNoHTMLAndNoTmpLeftover(t *testing.T) {
	tmp := t.TempDir()
	target := filepath.Join(tmp, "sub", "data.json")
	payload := map[string]any{"cmd": "echo a && echo b > out.txt"}
	if err := WriteJSONAtomic(target, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "echo a && echo b > out.txt") {
		t.Fatalf("HTML chars were unexpectedly escaped: %q", string(raw))
	}
	entries, _ := os.ReadDir(filepath.Dir(target))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("stray temp file left behind: %s", e.Name())
		}
	}

	var decoded map[string]string
	if !ReadJSONFile(target, &decoded) || decoded["cmd"] != "echo a && echo b > out.txt" {
		t.Fatalf("ReadJSONFile failed or mismatched: %+v", decoded)
	}
}
