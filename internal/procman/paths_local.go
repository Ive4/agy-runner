package procman

import (
	"crypto/sha1"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"agy-runner/internal/model"
)

const isWindows = runtime.GOOS == "windows"

func stripTrailingSeparators(filePath string) string {
	if filePath == "" {
		return ""
	}
	if isWindows {
		if len(filePath) >= 3 && isASCIIAlpha(filePath[0]) && filePath[1] == ':' && isOnlySeps(filePath[2:]) {
			return strings.ToUpper(filePath[:1]) + `:\`
		}
		return strings.TrimRight(filePath, `\/`)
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

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isOnlySeps(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' && s[i] != '/' {
			return false
		}
	}
	return len(s) > 0
}

func canonicalizePath(resolved string) string {
	target := resolved
	if realPath, err := filepath.EvalSymlinks(target); err == nil {
		target = realPath
	}
	if isWindows && len(target) >= 2 && target[0] >= 'a' && target[0] <= 'z' && target[1] == ':' {
		target = strings.ToUpper(target[:1]) + target[1:]
	}
	return stripTrailingSeparators(target)
}

func normalizeWorkspacePath(uriOrPath string) string {
	target := strings.TrimSpace(uriOrPath)
	if target == "" {
		return ""
	}
	if strings.HasPrefix(target, "file://") {
		u, err := url.Parse(target)
		if err != nil {
			return ""
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			target = `\\` + u.Host + u.Path
		} else {
			target = u.Path
		}
	}
	if isWindows && len(target) >= 3 && target[0] == '/' && isASCIIAlpha(target[1]) && target[2] == ':' {
		if len(target) == 3 || target[3] == '/' || target[3] == '\\' {
			target = target[1:]
		}
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		abs = filepath.Clean(target)
	}
	return canonicalizePath(abs)
}

func normalizeWorkspacePaths(rawPaths []string) []string {
	result := make([]string, 0, len(rawPaths))
	for _, entry := range rawPaths {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		norm := normalizeWorkspacePath(entry)
		if norm == "" {
			continue
		}
		dup := false
		for _, existing := range result {
			if isPathEqual(existing, norm) {
				dup = true
				break
			}
		}
		if !dup {
			result = append(result, norm)
		}
	}
	return result
}

func isPathEqual(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	left := stripTrailingSeparators(filepath.Clean(a))
	right := stripTrailingSeparators(filepath.Clean(b))
	if isWindows {
		return strings.EqualFold(left, right)
	}
	return left == right
}

func isPathInsideDir(rootDir, targetDir string) bool {
	if rootDir == "" || targetDir == "" {
		return false
	}
	normRoot := stripTrailingSeparators(filepath.Clean(rootDir))
	normTarget := stripTrailingSeparators(filepath.Clean(targetDir))
	left := normRoot
	right := normTarget
	if isWindows {
		left = strings.ToLower(left)
		right = strings.ToLower(right)
	}
	if left == right {
		return true
	}
	sep := string(filepath.Separator)
	prefix := left
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	return strings.HasPrefix(right, prefix)
}

func computeProjectID(workspacePath string) string {
	norm := normalizeWorkspacePath(workspacePath)
	sum := sha1.Sum([]byte(norm))
	return hex.EncodeToString(sum[:])[:12]
}

func computeMultiRootProjectID(workspacePaths []string) string {
	normList := normalizeWorkspacePaths(workspacePaths)
	keys := make([]string, len(normList))
	for i, p := range normList {
		if isWindows {
			keys[i] = strings.ToLower(p)
		} else {
			keys[i] = p
		}
	}
	sort.Strings(keys)
	sum := sha1.Sum([]byte("multi-root:\n" + strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:])[:12]
}

func resolveAbsCwd(normWs, relOrAbsCwd string) string {
	if strings.TrimSpace(relOrAbsCwd) == "" {
		return normWs
	}
	if filepath.IsAbs(relOrAbsCwd) {
		return filepath.Clean(relOrAbsCwd)
	}
	return filepath.Clean(filepath.Join(normWs, relOrAbsCwd))
}

func pathBaseName(p string) string {
	if p == "" {
		return ""
	}
	b := filepath.Base(p)
	if b == "." || b == string(filepath.Separator) || b == "" {
		return p
	}
	return b
}

func makeItemPrefKey(repoID, itemID string) string {
	if repoID != "" {
		return repoID + ":" + itemID
	}
	return itemID
}

func formatServiceURL(spec model.ServiceSpec, port int) string {
	if port <= 0 {
		return ""
	}
	tpl := spec.URLTemplate
	if tpl == "" {
		tpl = "http://localhost:{port}"
	}
	return strings.ReplaceAll(tpl, "{port}", strconv.Itoa(port))
}

func parseGitHead(gitDir string) *string {
	data, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return nil
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		return nil
	}
	var out string
	if strings.HasPrefix(content, "ref:") {
		ref := strings.TrimSpace(strings.TrimPrefix(content, "ref:"))
		if strings.HasPrefix(ref, "refs/heads/") {
			out = strings.TrimPrefix(ref, "refs/heads/")
		} else {
			out = ref
		}
	} else if len(content) > 7 {
		out = content[:7]
	} else {
		out = content
	}
	return &out
}

func resolveGitInfo(workspacePath string) model.GitInfo {
	normalized := normalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return model.GitInfo{}
	}
	currentDir := normalized
	for {
		dotGitPath := filepath.Join(currentDir, ".git")
		info, err := os.Lstat(dotGitPath)
		if err == nil {
			if info.IsDir() {
				gitDir := canonicalizePath(dotGitPath)
				gitCommonDir := gitDir
				isWorktree := false
				if raw, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
					if trimmed := strings.TrimSpace(string(raw)); trimmed != "" {
						cand := trimmed
						if !filepath.IsAbs(cand) {
							cand = filepath.Join(gitDir, cand)
						}
						gitCommonDir = canonicalizePath(cand)
						isWorktree = !isPathEqual(gitCommonDir, gitDir)
					}
				}
				return model.GitInfo{
					GitCommonDir: strPtr(gitCommonDir),
					Branch:       parseGitHead(gitDir),
					IsWorktree:   isWorktree,
				}
			}
			if info.Mode().IsRegular() {
				raw, err := os.ReadFile(dotGitPath)
				if err != nil {
					return model.GitInfo{}
				}
				var gitDirRaw string
				for _, line := range strings.Split(string(raw), "\n") {
					trimmed := strings.TrimSpace(line)
					if strings.HasPrefix(trimmed, "gitdir:") {
						gitDirRaw = strings.TrimSpace(strings.TrimPrefix(trimmed, "gitdir:"))
						break
					}
				}
				if gitDirRaw == "" {
					return model.GitInfo{}
				}
				if !filepath.IsAbs(gitDirRaw) {
					gitDirRaw = filepath.Join(currentDir, gitDirRaw)
				}
				gitDir := canonicalizePath(gitDirRaw)
				gitCommonDir := gitDir
				if commonRaw, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
					if trimmed := strings.TrimSpace(string(commonRaw)); trimmed != "" {
						cand := trimmed
						if !filepath.IsAbs(cand) {
							cand = filepath.Join(gitDir, cand)
						}
						gitCommonDir = canonicalizePath(cand)
					}
				} else if filepath.Base(filepath.Dir(gitDir)) == "worktrees" {
					gitCommonDir = canonicalizePath(filepath.Dir(filepath.Dir(gitDir)))
				}
				return model.GitInfo{
					GitCommonDir: strPtr(gitCommonDir),
					Branch:       parseGitHead(gitDir),
					IsWorktree:   !isPathEqual(gitCommonDir, gitDir),
				}
			}
		}

		parent := filepath.Dir(currentDir)
		if parent == currentDir {
			break
		}
		currentDir = parent
	}
	return model.GitInfo{}
}

func strPtr(s string) *string {
	v := s
	return &v
}

func intPtr(n int) *int {
	v := n
	return &v
}

func int64Ptr(n int64) *int64 {
	v := n
	return &v
}

func cloneStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneArtifactPtr(p *model.ArtifactInfo) *model.ArtifactInfo {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneStringSlice(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func clonePostActions(in []model.PostActionSpec) []model.PostActionSpec {
	if len(in) == 0 {
		return []model.PostActionSpec{}
	}
	out := make([]model.PostActionSpec, len(in))
	copy(out, in)
	return out
}

func cloneRepoSpecs(in []model.RepoSpec) []model.RepoSpec {
	if len(in) == 0 {
		return []model.RepoSpec{}
	}
	out := make([]model.RepoSpec, len(in))
	for i, r := range in {
		out[i] = r
		if r.DefaultHidden != nil {
			v := *r.DefaultHidden
			out[i].DefaultHidden = &v
		}
		out[i].Branch = cloneStrPtr(r.Branch)
	}
	return out
}

func cloneUiPrefs(in model.UiPrefs) model.UiPrefs {
	out := model.UiPrefs{
		SchemaVersion:        in.SchemaVersion,
		UpdatedAt:            cloneStrPtr(in.UpdatedAt),
		CollapsedRepos:       cloneStringSlice(in.CollapsedRepos),
		HiddenRepos:          cloneStringSlice(in.HiddenRepos),
		HiddenItems:          cloneStringSlice(in.HiddenItems),
		StartupExcludedItems: cloneStringSlice(in.StartupExcludedItems),
		PtFilter:             cloneStrPtr(in.PtFilter),
	}
	out.EnsureNonNil()
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func sliceContains(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
