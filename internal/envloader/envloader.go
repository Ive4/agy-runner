package envloader

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"agy-runner/internal/model"
)

var (
	envKeyRe       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	inlineCommentRe = regexp.MustCompile(`\s+#`)

	loginPathOnce sync.Once
	cachedLoginPath string
)

// Loader implements model.EnvLoader.
type Loader struct{}

var _ model.EnvLoader = (*Loader)(nil)

// NewLoader constructs an EnvLoader instance.
func NewLoader() *Loader {
	return &Loader{}
}

// ParseDotEnv parses a .env file's content using the same rules as src/core/env-loader.mjs.
func (l *Loader) ParseDotEnv(content string) map[string]string {
	return ParseDotEnv(content)
}

// LoadExecutionEnv merges base, dotenv, and item environments while preserving toolchain PATH entries.
func (l *Loader) LoadExecutionEnv(ctx context.Context, opts model.LoadEnvOptions) (map[string]string, error) {
	return LoadExecutionEnv(ctx, opts)
}

// ParseDotEnv parses .env syntax (export prefix, single/double quotes, escapes, inline comments).
func ParseDotEnv(content string) map[string]string {
	result := make(map[string]string)
	if content == "" {
		return result
	}

	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	for _, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		withoutExport := trimmed
		if strings.HasPrefix(trimmed, "export ") {
			withoutExport = strings.TrimSpace(trimmed[len("export "):])
		}

		eqIndex := strings.IndexByte(withoutExport, '=')
		if eqIndex <= 0 {
			continue
		}

		key := strings.TrimSpace(withoutExport[:eqIndex])
		if !envKeyRe.MatchString(key) {
			continue
		}

		value := strings.TrimSpace(withoutExport[eqIndex+1:])
		if value == "" {
			result[key] = ""
			continue
		}

		switch value[0] {
		case '"':
			var b strings.Builder
			i := 1
			for i < len(value) && value[i] != '"' {
				if value[i] == '\\' && i+1 < len(value) {
					next := value[i+1]
					switch next {
					case 'n':
						b.WriteByte('\n')
					case 'r':
						b.WriteByte('\r')
					case 't':
						b.WriteByte('\t')
					default:
						b.WriteByte(next)
					}
					i += 2
				} else {
					b.WriteByte(value[i])
					i++
				}
			}
			result[key] = b.String()
		case '\'':
			closing := strings.IndexByte(value[1:], '\'')
			if closing == -1 {
				result[key] = value[1:]
			} else {
				result[key] = value[1 : 1+closing]
			}
		default:
			if loc := inlineCommentRe.FindStringIndex(value); loc != nil {
				value = strings.TrimSpace(value[:loc[0]])
			}
			result[key] = value
		}
	}

	return result
}

func getRequiredPathDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = ""
	}
	dirs := []string{}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "mise", "shims"))
	}
	if runtime.GOOS != "windows" {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, ".local", "bin"),
		)
	}
	return dirs
}

func getLoginShellPath() string {
	loginPathOnce.Do(func() {
		if runtime.GOOS == "windows" {
			return
		}
		if runtime.GOOS != "darwin" {
			if _, err := os.Stat("/bin/zsh"); err != nil {
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/zsh", "-lic", `printf "%s" "$PATH"`)
		out, err := cmd.Output()
		if err != nil || len(out) == 0 {
			return
		}
		cachedLoginPath = strings.TrimSpace(string(out))
	})
	return cachedLoginPath
}

func mergePathEntries(pathStrings ...string) string {
	seen := make(map[string]struct{})
	result := make([]string, 0)
	isWin := runtime.GOOS == "windows"
	sep := string(os.PathListSeparator)
	for _, str := range pathStrings {
		if str == "" {
			continue
		}
		for _, rawEntry := range strings.Split(str, sep) {
			entry := strings.TrimSpace(rawEntry)
			if entry == "" {
				continue
			}
			key := entry
			if isWin {
				key = strings.ToLower(entry)
			}
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			result = append(result, entry)
		}
	}
	return strings.Join(result, sep)
}

func consolidatePathKey(env map[string]string) {
	if runtime.GOOS != "windows" {
		return
	}
	var collected []string
	var toDelete []string
	for k, v := range env {
		if strings.EqualFold(k, "path") {
			collected = append(collected, v)
			if k != "PATH" {
				toDelete = append(toDelete, k)
			}
		}
	}
	for _, k := range toDelete {
		delete(env, k)
	}
	if len(collected) > 0 {
		env["PATH"] = mergePathEntries(collected...)
	}
}

func readDotEnvFile(dir, filename string) map[string]string {
	if dir == "" {
		return nil
	}
	filePath := filepath.Join(dir, filename)
	info, err := os.Stat(filePath)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil
	}
	return ParseDotEnv(string(raw))
}

func processEnvMap() map[string]string {
	out := make(map[string]string)
	for _, kv := range os.Environ() {
		if idx := strings.IndexByte(kv, '='); idx > 0 {
			out[kv[:idx]] = kv[idx+1:]
		}
	}
	return out
}

func resolveAbsWithBase(base, target string) string {
	if target == "" {
		return ""
	}
	if filepath.IsAbs(target) {
		if abs, err := filepath.Abs(target); err == nil {
			return abs
		}
		return filepath.Clean(target)
	}
	if base == "" {
		if abs, err := filepath.Abs(target); err == nil {
			return abs
		}
		return filepath.Clean(target)
	}
	joined := filepath.Join(base, target)
	if abs, err := filepath.Abs(joined); err == nil {
		return abs
	}
	return filepath.Clean(joined)
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// LoadExecutionEnv constructs the merged execution environment with precedence:
// baseEnv -> workspace .env/.env.local -> cwd .env/.env.local -> itemEnv.
// Required toolchain dirs and cached login shell PATH (darwin/zsh) are always included.
func LoadExecutionEnv(ctx context.Context, opts model.LoadEnvOptions) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	base := opts.BaseEnv
	if base == nil {
		base = processEnvMap()
	}

	merged := make(map[string]string, len(base)+16)
	for k, v := range base {
		merged[k] = v
	}
	consolidatePathKey(merged)

	loginPath := ""
	if !opts.SkipLoginShell {
		loginPath = getLoginShellPath()
	}
	requiredDirs := strings.Join(getRequiredPathDirs(), string(os.PathListSeparator))
	combinedPath := mergePathEntries(requiredDirs, loginPath, merged["PATH"])

	for k, v := range readDotEnvFile(opts.WorkspacePath, ".env") {
		merged[k] = v
	}
	for k, v := range readDotEnvFile(opts.WorkspacePath, ".env.local") {
		merged[k] = v
	}
	consolidatePathKey(merged)

	resolvedWs := ""
	if opts.WorkspacePath != "" {
		resolvedWs = resolveAbsWithBase("", opts.WorkspacePath)
	}
	resolvedCwd := ""
	if opts.Cwd != "" {
		resolvedCwd = resolveAbsWithBase(resolvedWs, opts.Cwd)
	}
	if resolvedCwd != "" && !samePath(resolvedCwd, resolvedWs) {
		for k, v := range readDotEnvFile(resolvedCwd, ".env") {
			merged[k] = v
		}
		for k, v := range readDotEnvFile(resolvedCwd, ".env.local") {
			merged[k] = v
		}
		consolidatePathKey(merged)
	}

	hasItemPath := false
	itemPathValue := ""
	isWin := runtime.GOOS == "windows"
	for k, v := range opts.ItemEnv {
		if isWin && strings.EqualFold(k, "path") {
			hasItemPath = true
			itemPathValue = v
		} else {
			if k == "PATH" {
				hasItemPath = true
				itemPathValue = v
			}
			merged[k] = v
		}
	}

	if hasItemPath {
		merged["PATH"] = mergePathEntries(itemPathValue, combinedPath)
	} else {
		merged["PATH"] = mergePathEntries(merged["PATH"], combinedPath)
	}

	return merged, nil
}
