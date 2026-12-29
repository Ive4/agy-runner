package portprobe

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var (
	winDriveRootRe  = regexp.MustCompile(`^[A-Za-z]:[\\/]+$`)
	winUNCShareRe   = regexp.MustCompile(`^[\\/]{2}[^\\/]+[\\/][^\\/]+[\\/]*$`)
	winSlashDriveRe = regexp.MustCompile(`^/[A-Za-z]:(?:[\\/]|$)`)
	quotedWinPathRe = regexp.MustCompile(`"([A-Za-z]:[\\/][^"]+)"`)
	unquotedWinRe   = regexp.MustCompile(`(?:^|[\s=])([A-Za-z]:[\\/][^\s"']+)`)
	gitDirLineRe    = regexp.MustCompile(`(?m)^gitdir:\s*(.+)$`)
)

func stripTrailingSeps(p string) string {
	if p == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		if winDriveRootRe.MatchString(p) {
			return strings.ToUpper(p[:1]) + `:\`
		}
		if winUNCShareRe.MatchString(p) {
			return strings.TrimRight(p, `\/`)
		}
		return strings.TrimRight(p, `\/`)
	}
	if len(p) > 1 {
		trimmed := strings.TrimRight(p, "/")
		if trimmed == "" {
			return "/"
		}
		return trimmed
	}
	return p
}

func normalizePath(raw string) string {
	target := strings.TrimSpace(raw)
	if target == "" {
		return ""
	}
	if strings.HasPrefix(target, "file://") {
		u, err := url.Parse(target)
		if err != nil {
			return ""
		}
		target = u.Path
	}
	if runtime.GOOS == "windows" && winSlashDriveRe.MatchString(target) {
		target = target[1:]
	}
	abs, err := filepath.Abs(target)
	if err == nil {
		target = abs
	} else {
		target = filepath.Clean(target)
	}
	if real, err := filepath.EvalSymlinks(target); err == nil {
		target = real
	}
	if runtime.GOOS == "windows" && len(target) >= 2 && target[1] == ':' {
		c := target[0]
		if c >= 'a' && c <= 'z' {
			target = string(c-'a'+'A') + target[1:]
		}
	}
	return stripTrailingSeps(target)
}

func isPathEqual(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	left := stripTrailingSeps(filepath.Clean(a))
	right := stripTrailingSeps(filepath.Clean(b))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

func isPathInsideDir(rootDir, targetDir string) bool {
	if rootDir == "" || targetDir == "" {
		return false
	}
	normRoot := stripTrailingSeps(filepath.Clean(rootDir))
	normTarget := stripTrailingSeps(filepath.Clean(targetDir))
	left, right := normRoot, normTarget
	if runtime.GOOS == "windows" {
		left = strings.ToLower(normRoot)
		right = strings.ToLower(normTarget)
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

func resolveGitCommonDir(workspacePath string) string {
	current := normalizePath(workspacePath)
	if current == "" {
		return ""
	}
	for {
		dotGit := filepath.Join(current, ".git")
		info, err := os.Lstat(dotGit)
		if err == nil {
			if info.IsDir() {
				gitDir := normalizePath(dotGit)
				commonDir := gitDir
				if data, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
					if rawCommon := strings.TrimSpace(string(data)); rawCommon != "" {
						if filepath.IsAbs(rawCommon) {
							commonDir = normalizePath(rawCommon)
						} else {
							commonDir = normalizePath(filepath.Join(gitDir, rawCommon))
						}
					}
				}
				return commonDir
			}
			if info.Mode().IsRegular() {
				data, err := os.ReadFile(dotGit)
				if err != nil {
					return ""
				}
				m := gitDirLineRe.FindSubmatch(data)
				if len(m) < 2 {
					return ""
				}
				rawGitDir := strings.TrimSpace(string(m[1]))
				var gitDir string
				if filepath.IsAbs(rawGitDir) {
					gitDir = normalizePath(rawGitDir)
				} else {
					gitDir = normalizePath(filepath.Join(current, rawGitDir))
				}
				commonDir := gitDir
				if cd, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
					if rawCommon := strings.TrimSpace(string(cd)); rawCommon != "" {
						if filepath.IsAbs(rawCommon) {
							commonDir = normalizePath(rawCommon)
						} else {
							commonDir = normalizePath(filepath.Join(gitDir, rawCommon))
						}
					}
				} else if filepath.Base(filepath.Dir(gitDir)) == "worktrees" {
					commonDir = normalizePath(filepath.Dir(filepath.Dir(gitDir)))
				}
				return commonDir
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return ""
}

func extractWindowsPathsFromCommandLine(commandLine string) []string {
	if commandLine == "" {
		return nil
	}
	var out []string
	for _, m := range quotedWinPathRe.FindAllStringSubmatch(commandLine, -1) {
		if len(m) >= 2 {
			out = append(out, m[1])
		}
	}
	for _, m := range unquotedWinRe.FindAllStringSubmatch(commandLine, -1) {
		if len(m) >= 2 {
			out = append(out, m[1])
		}
	}
	return out
}

func classifyRelation(workspacePath, cwd, commandLine string) (relation string, matchedDir string) {
	normWs := normalizePath(workspacePath)
	if normWs == "" {
		return "other-process", ""
	}

	var wsGitCommon string
	wsGitLoaded := false
	getWsGitCommon := func() string {
		if !wsGitLoaded {
			wsGitCommon = resolveGitCommonDir(normWs)
			wsGitLoaded = true
		}
		return wsGitCommon
	}

	// 1. Real process CWD check (primary on both Windows PEB and Unix lsof).
	if cwd != "" {
		normCwd := normalizePath(cwd)
		if normCwd != "" {
			if isPathInsideDir(normWs, normCwd) {
				return "same-project", normCwd
			}
			if wsCommon := getWsGitCommon(); wsCommon != "" {
				if cwdCommon := resolveGitCommonDir(normCwd); cwdCommon != "" && isPathEqual(wsCommon, cwdCommon) {
					return "sibling-worktree", normCwd
				}
			}
		}
	}

	// 2. Fallback to command-line path inspection (e.g., processes launched from IDE/parent dir).
	if runtime.GOOS == "windows" && commandLine != "" {
		wsForwardLower := strings.ToLower(strings.ReplaceAll(normWs, `\`, "/"))
		cmdForwardLower := strings.ToLower(strings.ReplaceAll(commandLine, `\`, "/"))
		if idx := strings.Index(cmdForwardLower, wsForwardLower); idx != -1 {
			afterIdx := idx + len(wsForwardLower)
			if afterIdx >= len(cmdForwardLower) {
				return "same-project", normWs
			}
			next := cmdForwardLower[afterIdx]
			if next == '/' || next == '"' || next == '\'' || next == ' ' || next == '\t' || next == '\r' || next == '\n' {
				return "same-project", normWs
			}
		}

		for _, rawCand := range extractWindowsPathsFromCommandLine(commandLine) {
			normCand := normalizePath(rawCand)
			if normCand == "" {
				continue
			}
			if isPathInsideDir(normWs, normCand) {
				return "same-project", normWs
			}
			if wsCommon := getWsGitCommon(); wsCommon != "" {
				checkDir := normCand
				if info, err := os.Stat(checkDir); err == nil && !info.IsDir() {
					checkDir = filepath.Dir(checkDir)
				}
				if candCommon := resolveGitCommonDir(checkDir); candCommon != "" && isPathEqual(wsCommon, candCommon) {
					return "sibling-worktree", checkDir
				}
			}
		}
	}

	return "other-process", ""
}
