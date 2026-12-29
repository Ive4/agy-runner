package sidecar

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

const (
	// DefaultStandalonePort is the default loopback port for standalone HTTP mode.
	DefaultStandalonePort = 17920
	// MaxAPIBodyBytes limits POST JSON request bodies to 1 MiB.
	MaxAPIBodyBytes = 1024 * 1024
	// DefaultPollTimeoutMs is the default long-poll duration for /api/events.
	DefaultPollTimeoutMs = 20000
	// MaxPollTimeoutMs caps /api/events long-poll duration.
	MaxPollTimeoutMs = 20000
	// MinPollTimeoutMs floors /api/events long-poll duration.
	MinPollTimeoutMs = 500
)

// CLIOptions represents parsed command-line options for running the sidecar/standalone server.
type CLIOptions struct {
	Demo       bool
	Port       string
	Scenario   string
	Positional []string
}

// ParseCLIOptions parses `--demo`, `--port`, `--scenario`, and positional workspace arguments.
func ParseCLIOptions(args []string) CLIOptions {
	var opts CLIOptions
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--demo":
			opts.Demo = true
		case arg == "--port" && i+1 < len(args):
			i++
			opts.Port = args[i]
		case strings.HasPrefix(arg, "--port="):
			opts.Port = strings.TrimPrefix(arg, "--port=")
		case arg == "--scenario" && i+1 < len(args):
			i++
			opts.Scenario = args[i]
		case strings.HasPrefix(arg, "--scenario="):
			opts.Scenario = strings.TrimPrefix(arg, "--scenario=")
		case strings.TrimSpace(arg) != "" && !strings.HasPrefix(arg, "-"):
			opts.Positional = append(opts.Positional, arg)
		}
	}
	return opts
}

// ResolveStandalonePort parses rawPort into a valid TCP port or DefaultStandalonePort.
func ResolveStandalonePort(rawPort string) int {
	rawPort = strings.TrimSpace(rawPort)
	if rawPort == "" {
		return DefaultStandalonePort
	}
	p, err := strconv.Atoi(rawPort)
	if err != nil || p < 0 || p > 65535 {
		return DefaultStandalonePort
	}
	return p
}

// ValidateExternalURL ensures rawURL is a valid http:// or https:// URL.
func ValidateExternalURL(rawURL string) (string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", errors.New("无效 URL")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", errors.New("URL 格式错误")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("仅支持 http/https 链接")
	}
	return parsed.String(), nil
}

// OpenExternalURL opens a validated http/https URL using the OS default handler.
func OpenExternalURL(rawURL string) error {
	href, err := ValidateExternalURL(rawURL)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", href)
	case "darwin":
		cmd = exec.Command("open", href)
	default:
		cmd = exec.Command("xdg-open", href)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// MakeItemPrefKey mirrors ui-prefs-store's `makeItemPrefKey(repo, id)`.
func MakeItemPrefKey(repo, itemID string) string {
	r := strings.TrimSpace(repo)
	id := strings.TrimSpace(itemID)
	if r != "" {
		return r + ":" + id
	}
	return id
}

// defaultNormalizePath provides a stdlib fallback when NormalizePathFn is not injected.
func defaultNormalizePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "file://") {
		if u, err := url.Parse(trimmed); err == nil {
			p := u.Path
			if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
				p = p[1:]
			}
			trimmed = p
		}
	}
	cleaned := filepath.Clean(trimmed)
	if runtime.GOOS == "windows" && len(cleaned) >= 2 && cleaned[1] == ':' {
		cleaned = strings.ToUpper(cleaned[:1]) + cleaned[1:]
	}
	return cleaned
}

func defaultNormalizePaths(paths []string, single string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(paths)+1)
	add := func(raw string) {
		n := defaultNormalizePath(raw)
		if n == "" {
			return
		}
		key := n
		if runtime.GOOS == "windows" {
			key = strings.ToLower(n)
		}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, n)
	}
	for _, p := range paths {
		add(p)
	}
	if len(out) == 0 && single != "" {
		add(single)
	}
	return out
}

func defaultComputeMultiRootID(paths []string) string {
	norm := defaultNormalizePaths(paths, "")
	keys := make([]string, len(norm))
	for i, p := range norm {
		if runtime.GOOS == "windows" {
			keys[i] = strings.ToLower(p)
		} else {
			keys[i] = p
		}
	}
	sort.Strings(keys)
	sum := sha1.Sum([]byte("multi-root:\n" + strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:])[:12]
}
