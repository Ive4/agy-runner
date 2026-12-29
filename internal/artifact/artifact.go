package artifact

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"agy-runner/internal/model"
)

const defaultToleranceMs int64 = 1000

// Verifier implements model.ArtifactVerifier.
type Verifier struct{}

var _ model.ArtifactVerifier = (*Verifier)(nil)

// New creates a new ArtifactVerifier.
func New() *Verifier {
	return &Verifier{}
}

// FormatBytes formats a byte count into a human-readable string matching JS formatBytes.
func FormatBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := float64(bytes) / 1024.0
	unitIdx := 0
	for value >= 1024.0 && unitIdx < len(units)-1 {
		value /= 1024.0
		unitIdx++
	}
	if value >= 100 {
		return fmt.Sprintf("%.0f %s", math.Round(value), units[unitIdx])
	}
	return fmt.Sprintf("%.1f %s", value, units[unitIdx])
}

func escapeRegexChar(ch byte) string {
	switch ch {
	case '.', '+', '^', '$', '{', '}', '(', ')', '|', '[', ']', '\\':
		return `\` + string(ch)
	default:
		return string(ch)
	}
}

func globToRegExp(globPattern string) (*regexp.Regexp, error) {
	normalized := strings.ReplaceAll(globPattern, `\`, "/")
	var b strings.Builder
	b.WriteByte('^')
	i := 0
	for i < len(normalized) {
		ch := normalized[i]
		switch ch {
		case '*':
			if i+1 < len(normalized) && normalized[i+1] == '*' {
				if i+2 < len(normalized) && normalized[i+2] == '/' {
					b.WriteString("(?:.*/)?")
					i += 3
				} else {
					b.WriteString(".*")
					i += 2
				}
			} else {
				b.WriteString("[^/]*")
				i++
			}
		case '?':
			b.WriteString("[^/]")
			i++
		default:
			b.WriteString(escapeRegexChar(ch))
			i++
		}
	}
	b.WriteByte('$')
	return regexp.Compile(b.String())
}

func hasGlobMagic(pattern string) bool {
	return strings.ContainsAny(pattern, "*?")
}

func walkForGlob(baseDir string, re *regexp.Regexp, includeAppBundles bool) []string {
	var matches []string
	if _, err := os.Stat(baseDir); err != nil {
		return matches
	}

	var visit func(currentDir string)
	visit = func(currentDir string) {
		entries, err := os.ReadDir(currentDir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			fullPath := filepath.Join(currentDir, entry.Name())
			rel, err := filepath.Rel(baseDir, fullPath)
			if err != nil {
				continue
			}
			relSlash := filepath.ToSlash(rel)
			isDir := entry.IsDir()
			if !isDir && entry.Type()&os.ModeSymlink != 0 {
				if info, err := os.Stat(fullPath); err == nil && info.IsDir() {
					isDir = true
				}
			}
			if isDir {
				if includeAppBundles && strings.HasSuffix(entry.Name(), ".app") {
					if re.MatchString(relSlash) {
						matches = append(matches, fullPath)
					}
					// Do not descend inside macOS .app bundles.
					continue
				}
				visit(fullPath)
			} else if entry.Type().IsRegular() || entry.Type()&os.ModeSymlink != 0 {
				if re.MatchString(relSlash) {
					matches = append(matches, fullPath)
				}
			}
		}
	}

	visit(baseDir)
	return matches
}

func matchPattern(baseDir, rawPattern string) []string {
	pattern := strings.TrimSpace(rawPattern)
	if pattern == "" {
		return nil
	}
	var absPattern string
	if filepath.IsAbs(pattern) {
		absPattern = filepath.Clean(pattern)
	} else {
		absPattern = filepath.Join(baseDir, filepath.FromSlash(pattern))
	}

	if !hasGlobMagic(pattern) {
		if _, err := os.Stat(absPattern); err == nil {
			return []string{absPattern}
		}
		return nil
	}

	normAbs := filepath.ToSlash(absPattern)
	firstMagicIdx := strings.IndexAny(normAbs, "*?")
	slashBeforeMagic := strings.LastIndex(normAbs[:firstMagicIdx], "/")

	var searchRoot string
	var relGlob string
	if slashBeforeMagic >= 0 {
		prefix := normAbs[:slashBeforeMagic]
		if prefix == "" {
			searchRoot = "/"
		} else if len(prefix) == 2 && prefix[1] == ':' {
			// Windows drive root like "C:/"
			searchRoot = prefix + "/"
		} else {
			searchRoot = prefix
		}
		relGlob = normAbs[slashBeforeMagic+1:]
	} else {
		searchRoot = baseDir
		relGlob = normAbs
	}

	searchRoot = filepath.FromSlash(searchRoot)
	re, err := globToRegExp(relGlob)
	if err != nil {
		return nil
	}
	return walkForGlob(searchRoot, re, true)
}

func modTimeMs(info os.FileInfo) float64 {
	return float64(info.ModTime().UnixNano()) / 1e6
}

func computeDirStats(dirPath string, visited map[string]bool) (totalSize int64, maxMtime float64) {
	real, err := filepath.EvalSymlinks(dirPath)
	if err != nil {
		real = dirPath
	}
	if visited[real] {
		return 0, 0
	}
	visited[real] = true

	dirStat, err := os.Stat(dirPath)
	if err != nil {
		return 0, 0
	}
	maxMtime = modTimeMs(dirStat)

	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return 0, maxMtime
	}
	for _, entry := range entries {
		full := filepath.Join(dirPath, entry.Name())
		lst, err := os.Lstat(full)
		if err != nil {
			continue
		}
		if lst.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if lst.IsDir() {
			subSize, subMtime := computeDirStats(full, visited)
			totalSize += subSize
			if subMtime > maxMtime {
				maxMtime = subMtime
			}
		} else if lst.Mode().IsRegular() {
			totalSize += lst.Size()
			if mt := modTimeMs(lst); mt > maxMtime {
				maxMtime = mt
			}
		}
	}
	return totalSize, maxMtime
}

func inspectArtifact(filePath, workspacePath string) (model.ArtifactInfo, error) {
	stat, err := os.Stat(filePath)
	if err != nil {
		return model.ArtifactInfo{}, err
	}
	isAppBundle := stat.IsDir() && strings.HasSuffix(filePath, ".app")
	sizeBytes := stat.Size()
	mtimeMs := modTimeMs(stat)

	if isAppBundle {
		bundleSize, _ := computeDirStats(filePath, make(map[string]bool))
		sizeBytes = bundleSize
		macOSDir := filepath.Join(filePath, "Contents", "MacOS")
		if macDirStat, err := os.Stat(macOSDir); err == nil {
			if mt := modTimeMs(macDirStat); mt > mtimeMs {
				mtimeMs = mt
			}
			if entries, err := os.ReadDir(macOSDir); err == nil {
				for _, entry := range entries {
					if es, err := os.Stat(filepath.Join(macOSDir, entry.Name())); err == nil {
						if mt := modTimeMs(es); mt > mtimeMs {
							mtimeMs = mt
						}
					}
				}
			}
		}
	} else if stat.IsDir() {
		dirSize, dirMtime := computeDirStats(filePath, make(map[string]bool))
		sizeBytes = dirSize
		if dirMtime > mtimeMs {
			mtimeMs = dirMtime
		}
	}

	relPath := filePath
	if workspacePath != "" {
		if rel, err := filepath.Rel(workspacePath, filePath); err == nil {
			relPath = filepath.ToSlash(rel)
		}
	}

	return model.ArtifactInfo{
		Name:          filepath.Base(filePath),
		Path:          filePath,
		RelativePath:  relPath,
		SizeBytes:     sizeBytes,
		SizeFormatted: FormatBytes(sizeBytes),
		MtimeMs:       mtimeMs,
		IsAppBundle:   isAppBundle,
	}, nil
}

// VerifyDeliveryArtifacts checks glob patterns for files produced at or after StartedAtMs - ToleranceMs.
func VerifyDeliveryArtifacts(_ context.Context, opts model.VerifyArtifactsOptions) model.VerifyArtifactsResult {
	baseDir := opts.WorkspacePath
	if opts.Cwd != "" {
		if filepath.IsAbs(opts.Cwd) {
			baseDir = filepath.Clean(opts.Cwd)
		} else if opts.WorkspacePath != "" {
			baseDir = filepath.Join(opts.WorkspacePath, filepath.FromSlash(opts.Cwd))
		} else {
			if wd, err := os.Getwd(); err == nil {
				baseDir = filepath.Join(wd, filepath.FromSlash(opts.Cwd))
			} else {
				baseDir = opts.Cwd
			}
		}
	}

	candidateSet := make(map[string]struct{})
	var candidates []string
	for _, pattern := range opts.Patterns {
		for _, matched := range matchPattern(baseDir, pattern) {
			if _, seen := candidateSet[matched]; seen {
				continue
			}
			candidateSet[matched] = struct{}{}
			candidates = append(candidates, matched)
		}
	}

	toleranceMs := opts.ToleranceMs
	if toleranceMs <= 0 {
		toleranceMs = defaultToleranceMs
	}
	cutoff := float64(opts.StartedAtMs - toleranceMs)
	artifacts := make([]model.ArtifactInfo, 0, len(candidates))

	for _, candidate := range candidates {
		info, err := inspectArtifact(candidate, opts.WorkspacePath)
		if err != nil {
			continue
		}
		if info.MtimeMs >= cutoff {
			artifacts = append(artifacts, info)
		}
	}

	sort.Slice(artifacts, func(i, j int) bool {
		return artifacts[i].MtimeMs > artifacts[j].MtimeMs
	})

	if len(artifacts) == 0 {
		return model.VerifyArtifactsResult{
			OK:           false,
			Artifacts:    []model.ArtifactInfo{},
			ErrorSummary: "未产出新文件",
		}
	}

	primary := artifacts[0]
	return model.VerifyArtifactsResult{
		OK:        true,
		Primary:   &primary,
		Artifacts: artifacts,
	}
}

// VerifyDeliveryArtifacts delegates to the package-level function.
func (v *Verifier) VerifyDeliveryArtifacts(ctx context.Context, opts model.VerifyArtifactsOptions) model.VerifyArtifactsResult {
	return VerifyDeliveryArtifacts(ctx, opts)
}

func runCommand(ctx context.Context, bin string, args []string, cwd string, timeout time.Duration) error {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	prepareHiddenCmd(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return err
	}
	return nil
}

func startDetached(bin string, args []string) error {
	cmd := exec.Command(bin, args...)
	prepareDetachedCmd(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}

func resolveArtifactPath(opts model.ExecuteDeliveryActionOptions) string {
	raw := opts.ArtifactPath
	if raw == "" {
		raw = opts.Target
	}
	if raw == "" {
		return ""
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	base := opts.WorkspacePath
	if base == "" {
		if wd, err := os.Getwd(); err == nil {
			base = wd
		}
	}
	return filepath.Join(base, filepath.FromSlash(raw))
}

// ExecuteDeliveryAction runs a post-build delivery action.
func ExecuteDeliveryAction(ctx context.Context, opts model.ExecuteDeliveryActionOptions, previewer model.StaticPreviewer) model.DeliveryActionResult {
	if ctx == nil {
		ctx = context.Background()
	}
	resolvedArtifact := resolveArtifactPath(opts)

	switch opts.Kind {
	case "reveal_in_finder":
		if resolvedArtifact == "" {
			return model.DeliveryActionResult{OK: false, Error: "Missing artifactPath"}
		}
		baseName := filepath.Base(resolvedArtifact)
		switch runtime.GOOS {
		case "windows":
			if err := startDetached("explorer.exe", []string{"/select," + filepath.Clean(resolvedArtifact)}); err != nil {
				return model.DeliveryActionResult{OK: false, Error: err.Error()}
			}
			return model.DeliveryActionResult{OK: true, Message: "已在资源管理器中定位 " + baseName}
		case "linux":
			if err := runCommand(ctx, "xdg-open", []string{filepath.Dir(resolvedArtifact)}, "", 10*time.Second); err != nil {
				return model.DeliveryActionResult{OK: false, Error: err.Error()}
			}
			return model.DeliveryActionResult{OK: true, Message: "已打开所在目录 " + baseName}
		default:
			if err := runCommand(ctx, "open", []string{"-R", resolvedArtifact}, "", 10*time.Second); err != nil {
				return model.DeliveryActionResult{OK: false, Error: err.Error()}
			}
			return model.DeliveryActionResult{OK: true, Message: "已在 Finder 中定位 " + baseName}
		}

	case "open_file":
		if resolvedArtifact == "" {
			return model.DeliveryActionResult{OK: false, Error: "Missing artifactPath"}
		}
		baseName := filepath.Base(resolvedArtifact)
		switch runtime.GOOS {
		case "windows":
			if err := startDetached("explorer.exe", []string{filepath.Clean(resolvedArtifact)}); err != nil {
				return model.DeliveryActionResult{OK: false, Error: err.Error()}
			}
			return model.DeliveryActionResult{OK: true, Message: "已打开 " + baseName}
		case "linux":
			if err := runCommand(ctx, "xdg-open", []string{resolvedArtifact}, "", 10*time.Second); err != nil {
				return model.DeliveryActionResult{OK: false, Error: err.Error()}
			}
			return model.DeliveryActionResult{OK: true, Message: "已打开 " + baseName}
		default:
			if err := runCommand(ctx, "open", []string{resolvedArtifact}, "", 10*time.Second); err != nil {
				return model.DeliveryActionResult{OK: false, Error: err.Error()}
			}
			return model.DeliveryActionResult{OK: true, Message: "已打开 " + baseName}
		}

	case "install_macos_app":
		if resolvedArtifact == "" || !strings.HasSuffix(resolvedArtifact, ".app") {
			return model.DeliveryActionResult{OK: false, Error: "安装目标不是有效的 .app 应用包"}
		}
		if _, err := os.Stat(resolvedArtifact); err != nil {
			return model.DeliveryActionResult{OK: false, Error: "找不到应用包：" + resolvedArtifact}
		}
		installDir := "/Applications"
		if opts.Target != "" && filepath.IsAbs(opts.Target) {
			installDir = opts.Target
		}
		installedPath := filepath.Join(installDir, filepath.Base(resolvedArtifact))
		if _, err := os.Stat(installedPath); err == nil {
			if err := os.RemoveAll(installedPath); err != nil {
				return model.DeliveryActionResult{OK: false, Error: err.Error()}
			}
		}
		if err := runCommand(ctx, "ditto", []string{resolvedArtifact, installedPath}, "", 60*time.Second); err != nil {
			return model.DeliveryActionResult{OK: false, Error: err.Error()}
		}
		if err := runCommand(ctx, "open", []string{installedPath}, "", 15*time.Second); err != nil {
			return model.DeliveryActionResult{OK: false, Error: err.Error()}
		}
		return model.DeliveryActionResult{
			OK:            true,
			InstalledPath: installedPath,
			Message:       "已安装并打开 " + filepath.Base(installedPath),
		}

	case "preview_static":
		if previewer == nil {
			return model.DeliveryActionResult{OK: false, Error: "Static preview manager is unavailable"}
		}
		if resolvedArtifact == "" {
			return model.DeliveryActionResult{OK: false, Error: "找不到预览目录或文件"}
		}
		stat, err := os.Stat(resolvedArtifact)
		if err != nil {
			return model.DeliveryActionResult{OK: false, Error: "找不到预览目录或文件"}
		}
		previewDir := resolvedArtifact
		if !stat.IsDir() {
			previewDir = filepath.Dir(resolvedArtifact)
		}
		preview, err := previewer.EnsurePreviewServer(previewDir)
		if err != nil {
			return model.DeliveryActionResult{OK: false, Error: err.Error()}
		}
		return model.DeliveryActionResult{
			OK:         true,
			PreviewURL: preview.URL,
			Message:    "预览服务已就绪：" + preview.URL,
		}

	case "custom_command":
		if opts.Command == "" {
			return model.DeliveryActionResult{OK: false, Error: "Missing custom command"}
		}
		cwd := opts.WorkspacePath
		if cwd == "" {
			if wd, err := os.Getwd(); err == nil {
				cwd = wd
			}
		}
		var err error
		if runtime.GOOS == "windows" {
			comspec := os.Getenv("ComSpec")
			if comspec == "" {
				comspec = "cmd.exe"
			}
			err = runCommand(ctx, comspec, []string{"/d", "/s", "/c", opts.Command}, cwd, 60*time.Second)
		} else {
			err = runCommand(ctx, "/bin/sh", []string{"-c", opts.Command}, cwd, 60*time.Second)
		}
		if err != nil {
			return model.DeliveryActionResult{OK: false, Error: err.Error()}
		}
		return model.DeliveryActionResult{OK: true, Message: "动作执行完成"}

	default:
		return model.DeliveryActionResult{OK: false, Error: "Unsupported action kind: " + opts.Kind}
	}
}

// ExecuteDeliveryAction delegates to the package-level function.
func (v *Verifier) ExecuteDeliveryAction(ctx context.Context, opts model.ExecuteDeliveryActionOptions, previewer model.StaticPreviewer) model.DeliveryActionResult {
	return ExecuteDeliveryAction(ctx, opts, previewer)
}
