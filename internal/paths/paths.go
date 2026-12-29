package paths

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"agy-runner/internal/model"
)

// ProjectConfigRelPath is the relative path to the portable in-repo config file.
var ProjectConfigRelPath = filepath.Join(".agents", "agy-runner.json")

var (
	winDriveRootRe      = regexp.MustCompile(`^[A-Za-z]:[\\/]+$`)
	winLowerDriveRe     = regexp.MustCompile(`^[a-z]:`)
	winLeadingSlashRe   = regexp.MustCompile(`^/[A-Za-z]:(?:[\\/]|$)`)
	winBareDriveFileRe  = regexp.MustCompile(`^[A-Za-z]:(?:[\\/]|$)`)
	winTrailingSepsRe   = regexp.MustCompile(`[\\/]+$`)
	winUNCRootRe        = regexp.MustCompile(`^[\\/]{2}[^\\/]+[\\/][^\\/]+[\\/]*$`)
	gitdirLineRe        = regexp.MustCompile(`(?m)^gitdir:\s*(.+)$`)
	winURIDrivePathRe   = regexp.MustCompile(`^/[A-Za-z]:(?:/|$)`)
	winLocalhostPrefix  = regexp.MustCompile(`(?i)^localhost/`)
	fileSchemePrefixRe  = regexp.MustCompile(`(?i)^file://`)
	encodedSlashRe      = regexp.MustCompile(`(?i)%2f`)
	encodedBackslashRe  = regexp.MustCompile(`(?i)%5c`)
	gitCacheMu          sync.RWMutex
	gitCache            = make(map[string]gitCacheEntry)
)

type fileStatSig struct {
	exists  bool
	isDir   bool
	modTime time.Time
	size    int64
}

type gitCacheEntry struct {
	info           model.GitInfo
	dotGitPath     string
	dotGitSig      fileStatSig
	headPath       string
	headSig        fileStatSig
	commonDirPath  string
	commonDirSig   fileStatSig
	missingCloser  []string // closer ancestor .git paths that did not exist when cached
}

// ResolveDataDir resolves the local plugin data directory using os.Getenv.
func ResolveDataDir() string {
	return ResolveDataDirFromEnv(os.Getenv)
}

// ResolveDataDirFromEnv resolves the local plugin data directory using the provided env lookup.
func ResolveDataDirFromEnv(getenv func(string) string) string {
	if getenv != nil {
		if configured := strings.TrimSpace(getenv("AGY_RUNNER_DATA_DIR")); configured != "" {
			if abs, err := filepath.Abs(configured); err == nil {
				return abs
			}
			return filepath.Clean(configured)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".gemini", "antigravity", "plugin_data", "agy-runner")
	}
	return filepath.Join(home, ".gemini", "antigravity", "plugin_data", "agy-runner")
}

// ResolveDaemonInfoPath returns `<dataDir>/daemon.json`.
func ResolveDaemonInfoPath(dataDir string) string {
	return filepath.Join(dataDir, "daemon.json")
}

// ResolveUiPrefsPath returns `<dataDir>/ui-prefs/<projectID>.json`.
func ResolveUiPrefsPath(dataDir, projectID string) string {
	return filepath.Join(dataDir, "ui-prefs", projectID+".json")
}

// ResolveProjectConfigPath returns `<normalizedWorkspace>/.agents/agy-runner.json`.
func ResolveProjectConfigPath(workspacePath string) string {
	normalized := NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return ""
	}
	return filepath.Join(normalized, ProjectConfigRelPath)
}

// StripTrailingSeparators trims trailing path separators using the current OS rules.
func StripTrailingSeparators(filePath string) string {
	return StripTrailingSeparatorsForPlatform(filePath, currentPlatform())
}

// StripTrailingSeparatorsForPlatform trims trailing path separators for the given platform ("win32" or posix).
func StripTrailingSeparatorsForPlatform(filePath, platform string) string {
	if filePath == "" {
		return ""
	}
	if platform == "win32" {
		if winDriveRootRe.MatchString(filePath) {
			return strings.ToUpper(filePath[:1]) + `:\`
		}
		if winUNCRootRe.MatchString(filePath) {
			return winTrailingSepsRe.ReplaceAllString(filePath, "")
		}
		return winTrailingSepsRe.ReplaceAllString(filePath, "")
	}
	if len(filePath) > 1 {
		stripped := strings.TrimRight(filePath, "/")
		if stripped == "" {
			return "/"
		}
		return stripped
	}
	return filePath
}

func currentPlatform() string {
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

func cacheKey(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

// CanonicalizePath resolves symlinks when the path exists, uppercases Windows drive letters,
// and strips trailing separators.
func CanonicalizePath(resolved string) string {
	return canonicalizePathForPlatform(resolved, currentPlatform())
}

func canonicalizePathForPlatform(resolved, platform string) string {
	target := resolved
	if target != "" {
		if _, err := os.Stat(target); err == nil {
			if real, err := filepath.EvalSymlinks(target); err == nil && real != "" {
				target = real
			}
		}
	}
	if platform == "win32" && winLowerDriveRe.MatchString(target) {
		target = strings.ToUpper(target[:1]) + target[1:]
	}
	return StripTrailingSeparatorsForPlatform(target, platform)
}

func normalizeForPlatform(p, platform string) string {
	if platform == "win32" {
		slash := strings.ReplaceAll(p, "/", `\`)
		return cleanWin32Path(slash)
	}
	return path.Clean(p)
}

// cleanWin32Path normalizes Windows path separators and dot segments even on non-Windows hosts.
func cleanWin32Path(p string) string {
	if p == "" {
		return "."
	}
	isUNC := strings.HasPrefix(p, `\\`)
	prefix := ""
	rest := p
	if isUNC {
		parts := strings.Split(strings.TrimLeft(p, `\`), `\`)
		if len(parts) >= 2 {
			prefix = `\\` + parts[0] + `\` + parts[1]
			rest = strings.Join(parts[2:], `\`)
		}
	} else if len(p) >= 2 && isASCIIAlpha(p[0]) && p[1] == ':' {
		prefix = p[:2]
		rest = p[2:]
	}
	hasLeadingSep := strings.HasPrefix(rest, `\`)
	rawParts := strings.Split(rest, `\`)
	stack := make([]string, 0, len(rawParts))
	for _, seg := range rawParts {
		switch seg {
		case "", ".":
			continue
		case "..":
			if len(stack) > 0 && stack[len(stack)-1] != ".." {
				stack = stack[:len(stack)-1]
			} else if !hasLeadingSep && prefix == "" {
				stack = append(stack, seg)
			}
		default:
			stack = append(stack, seg)
		}
	}
	joined := strings.Join(stack, `\`)
	if prefix != "" {
		if hasLeadingSep || isUNC {
			if joined == "" {
				if isUNC {
					return prefix
				}
				return prefix + `\`
			}
			return prefix + `\` + joined
		}
		return prefix + joined
	}
	if hasLeadingSep {
		return `\` + joined
	}
	if joined == "" {
		return "."
	}
	return joined
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// IsPathEqual compares two paths for equality using the current OS rules.
func IsPathEqual(a, b string) bool {
	return IsPathEqualForPlatform(a, b, currentPlatform())
}

// IsPathEqualForPlatform compares two paths for equality for the given platform.
func IsPathEqualForPlatform(a, b, platform string) bool {
	if a == "" || b == "" {
		return false
	}
	left := StripTrailingSeparatorsForPlatform(normalizeForPlatform(a, platform), platform)
	right := StripTrailingSeparatorsForPlatform(normalizeForPlatform(b, platform), platform)
	if platform == "win32" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

// IsPathInsideDir reports whether targetDir is equal to or nested inside rootDir.
func IsPathInsideDir(rootDir, targetDir string) bool {
	return IsPathInsideDirForPlatform(rootDir, targetDir, currentPlatform())
}

// IsPathInsideDirForPlatform reports whether targetDir is equal to or nested inside rootDir for the given platform.
func IsPathInsideDirForPlatform(rootDir, targetDir, platform string) bool {
	if rootDir == "" || targetDir == "" {
		return false
	}
	left := StripTrailingSeparatorsForPlatform(normalizeForPlatform(rootDir, platform), platform)
	right := StripTrailingSeparatorsForPlatform(normalizeForPlatform(targetDir, platform), platform)
	if platform == "win32" {
		left = strings.ToLower(left)
		right = strings.ToLower(right)
	}
	if left == right {
		return true
	}
	sep := "/"
	if platform == "win32" {
		sep = `\`
	}
	prefix := left
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	return strings.HasPrefix(right, prefix)
}

func fileURIToPath(rawURI, platform string) (string, bool) {
	if !fileSchemePrefixRe.MatchString(rawURI) {
		return "", false
	}
	rest := rawURI[len("file://"):]
	if platform == "win32" {
		// Mirror Node fileURLToPath tolerance for Windows backslashes like `file://C:\foo\bar`.
		rest = strings.ReplaceAll(rest, `\`, `/`)
		if winLocalhostPrefix.MatchString(rest) {
			rest = "/" + rest[len("localhost/"):]
		} else if winBareDriveFileRe.MatchString(rest) {
			rest = "/" + rest
		}
	}
	u, err := url.Parse("file://" + rest)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	rawCheck := u.RawPath
	if rawCheck == "" {
		rawCheck = u.EscapedPath()
	}
	if encodedSlashRe.MatchString(rawCheck) {
		return "", false
	}
	if platform == "win32" {
		if encodedBackslashRe.MatchString(rawCheck) {
			return "", false
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return `\\` + u.Host + strings.ReplaceAll(u.Path, "/", `\`), true
		}
		if winURIDrivePathRe.MatchString(u.Path) {
			return strings.ReplaceAll(u.Path[1:], "/", `\`), true
		}
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	if u.Path == "" {
		return "", false
	}
	return u.Path, true
}

// NormalizeWorkspacePath normalizes a file URI or filesystem path into a canonical absolute path.
func NormalizeWorkspacePath(uriOrPath string) string {
	target := strings.TrimSpace(uriOrPath)
	if target == "" {
		return ""
	}
	plat := currentPlatform()
	if strings.HasPrefix(strings.ToLower(target), "file://") {
		decoded, ok := fileURIToPath(target, plat)
		if !ok {
			return ""
		}
		target = decoded
	}
	if plat == "win32" && winLeadingSlashRe.MatchString(target) {
		target = target[1:]
	}
	if plat == "win32" {
		target = strings.ReplaceAll(target, "/", `\`)
	}
	resolved, err := filepath.Abs(target)
	if err != nil {
		resolved = filepath.Clean(target)
	}
	return CanonicalizePath(resolved)
}

// NormalizeWorkspacePaths normalizes and deduplicates workspace paths, preserving order.
// Returns a non-nil empty slice when no valid paths remain.
func NormalizeWorkspacePaths(rawPaths []string, fallbackPath string) []string {
	result := []string{}
	addUnique := func(candidate string) {
		norm := NormalizeWorkspacePath(candidate)
		if norm == "" {
			return
		}
		for _, existing := range result {
			if IsPathEqual(existing, norm) {
				return
			}
		}
		result = append(result, norm)
	}
	if strings.TrimSpace(fallbackPath) != "" {
		addUnique(fallbackPath)
	}
	for _, entry := range rawPaths {
		if strings.TrimSpace(entry) != "" {
			addUnique(entry)
		}
	}
	return result
}

// ComputeProjectID returns the first 12 hex chars of SHA-1(NormalizeWorkspacePath(workspacePath)).
func ComputeProjectID(workspacePath string) string {
	normalized := NormalizeWorkspacePath(workspacePath)
	sum := sha1.Sum([]byte(normalized))
	return hex.EncodeToString(sum[:])[:12]
}

// ComputeMultiRootProjectID returns the first 12 hex chars of SHA-1("multi-root:\n" + sortedKeys).
func ComputeMultiRootProjectID(workspacePaths []string) string {
	normalizedList := NormalizeWorkspacePaths(workspacePaths, "")
	keys := make([]string, len(normalizedList))
	isWin := currentPlatform() == "win32"
	for i, p := range normalizedList {
		if isWin {
			keys[i] = strings.ToLower(p)
		} else {
			keys[i] = p
		}
	}
	sort.Strings(keys)
	sum := sha1.Sum([]byte("multi-root:\n" + strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:])[:12]
}

func statSig(filePath string, lstat bool) fileStatSig {
	if filePath == "" {
		return fileStatSig{}
	}
	var (
		info os.FileInfo
		err  error
	)
	if lstat {
		info, err = os.Lstat(filePath)
	} else {
		info, err = os.Stat(filePath)
	}
	if err != nil {
		return fileStatSig{exists: false}
	}
	return fileStatSig{
		exists:  true,
		isDir:   info.IsDir(),
		modTime: info.ModTime(),
		size:    info.Size(),
	}
}

func (a fileStatSig) matches(b fileStatSig) bool {
	if a.exists != b.exists {
		return false
	}
	if !a.exists {
		return true
	}
	if a.isDir != b.isDir {
		return false
	}
	if a.isDir {
		return true
	}
	return a.size == b.size && a.modTime.Equal(b.modTime)
}

func cloneGitInfo(info model.GitInfo) model.GitInfo {
	out := model.GitInfo{IsWorktree: info.IsWorktree}
	if info.GitCommonDir != nil {
		v := *info.GitCommonDir
		out.GitCommonDir = &v
	}
	if info.Branch != nil {
		v := *info.Branch
		out.Branch = &v
	}
	return out
}

func strPtr(s string) *string {
	v := s
	return &v
}

func parseGitHead(gitDir string) *string {
	headPath := filepath.Join(gitDir, "HEAD")
	data, err := os.ReadFile(headPath)
	if err != nil {
		return nil
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		return nil
	}
	if strings.HasPrefix(content, "ref:") {
		ref := strings.TrimSpace(content[4:])
		if strings.HasPrefix(ref, "refs/heads/") {
			return strPtr(ref[len("refs/heads/"):])
		}
		return strPtr(ref)
	}
	if len(content) > 7 {
		return strPtr(content[:7])
	}
	return strPtr(content)
}

func normalizeExistingPath(filePath string) string {
	resolved, err := filepath.Abs(filePath)
	if err != nil {
		resolved = filepath.Clean(filePath)
	}
	return CanonicalizePath(resolved)
}

func resolveFromBase(baseDir, rawTarget string) string {
	target := strings.TrimSpace(rawTarget)
	if currentPlatform() == "win32" {
		target = strings.ReplaceAll(target, "/", `\`)
	}
	if filepath.IsAbs(target) {
		return normalizeExistingPath(target)
	}
	return normalizeExistingPath(filepath.Join(baseDir, target))
}

func isGitCacheEntryValid(entry gitCacheEntry) bool {
	for _, p := range entry.missingCloser {
		if _, err := os.Lstat(p); err == nil {
			return false
		}
	}
	if entry.dotGitPath == "" {
		return true
	}
	if !statSig(entry.dotGitPath, true).matches(entry.dotGitSig) {
		return false
	}
	if entry.headPath != "" && !statSig(entry.headPath, false).matches(entry.headSig) {
		return false
	}
	if entry.commonDirPath != "" && !statSig(entry.commonDirPath, false).matches(entry.commonDirSig) {
		return false
	}
	return true
}

// ResolveGitInfo resolves git common dir, branch, and worktree state with mtime-validated caching.
func ResolveGitInfo(workspacePath string) model.GitInfo {
	normalized := NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return model.GitInfo{}
	}

	key := cacheKey(normalized)
	gitCacheMu.RLock()
	cached, ok := gitCache[key]
	gitCacheMu.RUnlock()
	if ok && isGitCacheEntryValid(cached) {
		return cloneGitInfo(cached.info)
	}

	entry := computeGitCacheEntry(normalized)
	gitCacheMu.Lock()
	gitCache[key] = entry
	gitCacheMu.Unlock()
	return cloneGitInfo(entry.info)
}

func computeGitCacheEntry(normalized string) gitCacheEntry {
	currentDir := normalized
	var missing []string

	for {
		dotGitPath := filepath.Join(currentDir, ".git")
		stat, err := os.Lstat(dotGitPath)
		if err == nil {
			dotSig := fileStatSig{
				exists:  true,
				isDir:   stat.IsDir(),
				modTime: stat.ModTime(),
				size:    stat.Size(),
			}
			if stat.IsDir() {
				gitDir := normalizeExistingPath(dotGitPath)
				gitCommonDir := gitDir
				isWorktree := false
				commonDirFile := filepath.Join(gitDir, "commondir")
				commonSig := statSig(commonDirFile, false)
				if commonSig.exists {
					if rawBytes, readErr := os.ReadFile(commonDirFile); readErr == nil {
						rawCommon := strings.TrimSpace(string(rawBytes))
						if rawCommon != "" {
							gitCommonDir = resolveFromBase(gitDir, rawCommon)
							isWorktree = !IsPathEqual(gitCommonDir, gitDir)
						}
					}
				}
				headPath := filepath.Join(gitDir, "HEAD")
				headSig := statSig(headPath, false)
				return gitCacheEntry{
					info: model.GitInfo{
						GitCommonDir: strPtr(gitCommonDir),
						Branch:       parseGitHead(gitDir),
						IsWorktree:   isWorktree,
					},
					dotGitPath:    dotGitPath,
					dotGitSig:     dotSig,
					headPath:      headPath,
					headSig:       headSig,
					commonDirPath: commonDirFile,
					commonDirSig:  commonSig,
					missingCloser: missing,
				}
			}

			if stat.Mode().IsRegular() {
				rawContent, readErr := os.ReadFile(dotGitPath)
				if readErr != nil {
					return gitCacheEntry{
						dotGitPath:    dotGitPath,
						dotGitSig:     dotSig,
						missingCloser: missing,
					}
				}
				match := gitdirLineRe.FindStringSubmatch(string(rawContent))
				if len(match) < 2 {
					return gitCacheEntry{
						dotGitPath:    dotGitPath,
						dotGitSig:     dotSig,
						missingCloser: missing,
					}
				}
				gitDir := resolveFromBase(currentDir, match[1])
				gitCommonDir := gitDir
				commonDirFile := filepath.Join(gitDir, "commondir")
				commonSig := statSig(commonDirFile, false)
				if commonSig.exists {
					if rawCommonBytes, cErr := os.ReadFile(commonDirFile); cErr == nil {
						rawCommon := strings.TrimSpace(string(rawCommonBytes))
						if rawCommon != "" {
							gitCommonDir = resolveFromBase(gitDir, rawCommon)
						}
					}
				} else if filepath.Base(filepath.Dir(gitDir)) == "worktrees" {
					gitCommonDir = normalizeExistingPath(filepath.Dir(filepath.Dir(gitDir)))
				}
				headPath := filepath.Join(gitDir, "HEAD")
				headSig := statSig(headPath, false)
				return gitCacheEntry{
					info: model.GitInfo{
						GitCommonDir: strPtr(gitCommonDir),
						Branch:       parseGitHead(gitDir),
						IsWorktree:   !IsPathEqual(gitCommonDir, gitDir),
					},
					dotGitPath:    dotGitPath,
					dotGitSig:     dotSig,
					headPath:      headPath,
					headSig:       headSig,
					commonDirPath: commonDirFile,
					commonDirSig:  commonSig,
					missingCloser: missing,
				}
			}
		}

		missing = append(missing, dotGitPath)
		parent := filepath.Dir(currentDir)
		if parent == currentDir {
			break
		}
		currentDir = parent
	}

	return gitCacheEntry{
		missingCloser: missing,
	}
}

// ResolveGitCommonDir returns the resolved git common dir for workspacePath, or nil.
func ResolveGitCommonDir(workspacePath string) *string {
	return ResolveGitInfo(workspacePath).GitCommonDir
}

// InvalidateGitCache removes a single workspace path from the git metadata cache.
func InvalidateGitCache(workspacePath string) {
	normalized := NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return
	}
	gitCacheMu.Lock()
	delete(gitCache, cacheKey(normalized))
	gitCacheMu.Unlock()
}

// ClearGitCache clears all cached git metadata entries.
func ClearGitCache() {
	gitCacheMu.Lock()
	gitCache = make(map[string]gitCacheEntry)
	gitCacheMu.Unlock()
}

// DiscoverChildGitRepos scans immediate child directories for `.git` entries.
func DiscoverChildGitRepos(workspacePath string) []model.ChildGitRepo {
	normalized := NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return []model.ChildGitRepo{}
	}
	entries, err := os.ReadDir(normalized)
	if err != nil {
		return []model.ChildGitRepo{}
	}
	repos := []model.ChildGitRepo{}
	for _, entry := range entries {
		name := entry.Name()
		if name == "" || strings.HasPrefix(name, ".") || name == "node_modules" || name == ".git" {
			continue
		}
		isDir := entry.IsDir()
		isSymlink := entry.Type()&os.ModeSymlink != 0
		if !isDir && !isSymlink {
			continue
		}
		childRoot := filepath.Join(normalized, name)
		stat, err := os.Stat(childRoot)
		if err != nil || !stat.IsDir() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(childRoot, ".git")); err != nil {
			continue
		}
		gitInfo := ResolveGitInfo(childRoot)
		repos = append(repos, model.ChildGitRepo{
			ID:            name,
			Name:          name,
			Path:          name,
			WorkspacePath: NormalizeWorkspacePath(childRoot),
			Branch:        gitInfo.Branch,
			IsWorktree:    gitInfo.IsWorktree,
		})
	}
	sort.Slice(repos, func(i, j int) bool {
		return repos[i].ID < repos[j].ID
	})
	return repos
}

// ReadJSONFile reads and decodes a JSON file into out. Returns false on any error.
func ReadJSONFile(filePath string, out any) bool {
	if filePath == "" {
		return false
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return false
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return false
	}
	return true
}

// WriteJSONAtomic writes data as pretty-printed JSON (without HTML escaping) atomically.
func WriteJSONAtomic(filePath string, data any, mode os.FileMode) error {
	if mode == 0 {
		mode = 0o644
	}
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	randBytes := make([]byte, 4)
	_, _ = rand.Read(randBytes)
	suffix := fmt.Sprintf("%d.%d.%s", os.Getpid(), time.Now().UnixNano(), hex.EncodeToString(randBytes))
	tmpPath := fmt.Sprintf("%s.%s.tmp", filePath, suffix)

	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(data); err != nil {
		return err
	}
	payload := []byte(buf.String())

	if err := os.WriteFile(tmpPath, payload, mode); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, mode)

	var lastErr error
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 6
	}
	for i := 0; i < attempts; i++ {
		if err := os.Rename(tmpPath, filePath); err != nil {
			lastErr = err
			if i+1 < attempts {
				time.Sleep(time.Duration(5*(i+1)) * time.Millisecond)
				continue
			}
			_ = os.Remove(tmpPath)
			return lastErr
		}
		return nil
	}
	_ = os.Remove(tmpPath)
	return lastErr
}
