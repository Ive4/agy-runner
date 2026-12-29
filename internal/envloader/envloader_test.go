package envloader

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"agy-runner/internal/model"
)

func TestParseDotEnv(t *testing.T) {
	input := strings.Join([]string{
		"# comment",
		"SIMPLE=hello",
		"export EXPORTED=world",
		`DOUBLE="line1\nline2\t\"quoted\""`,
		"SINGLE='literal # not comment'",
		"INLINE=value # trailing comment",
		"EMPTY=",
		"1INVALID=skip",
		"NO_EQUALS",
	}, "\r\n")

	got := ParseDotEnv(input)
	want := map[string]string{
		"SIMPLE":   "hello",
		"EXPORTED": "world",
		"DOUBLE":   "line1\nline2\t\"quoted\"",
		"SINGLE":   "literal # not comment",
		"INLINE":   "value",
		"EMPTY":    "",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseDotEnv:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestLoadExecutionEnvPrecedenceAndToolchainPath(t *testing.T) {
	tmp := t.TempDir()
	subDir := filepath.Join(tmp, "apps", "web")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(tmp, ".env"), []byte("FOO=ws-env\nBAR=ws-env\nBAZ=ws-env\nQUX=ws-env\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, ".env.local"), []byte("BAR=ws-local\nBAZ=ws-local\nQUX=ws-local\n"), 0o644)
	_ = os.WriteFile(filepath.Join(subDir, ".env"), []byte("BAZ=cwd-env\nQUX=cwd-env\n"), 0o644)
	_ = os.WriteFile(filepath.Join(subDir, ".env.local"), []byte("BAZ=cwd-local\nQUX=cwd-local\n"), 0o644)

	loader := NewLoader()
	env, err := loader.LoadExecutionEnv(context.Background(), model.LoadEnvOptions{
		WorkspacePath:  tmp,
		Cwd:            "apps/web",
		ItemEnv:        map[string]string{"QUX": "from-item"},
		BaseEnv:        map[string]string{"PATH": "/usr/bin", "EXISTING": "1"},
		SkipLoginShell: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	checks := map[string]string{
		"EXISTING": "1",
		"FOO":      "ws-env",
		"BAR":      "ws-local",
		"BAZ":      "cwd-local",
		"QUX":      "from-item",
	}
	for k, want := range checks {
		if env[k] != want {
			t.Errorf("env[%q] = %q, want %q", k, env[k], want)
		}
	}

	if runtime.GOOS != "windows" {
		if !strings.Contains(env["PATH"], "/opt/homebrew/bin") || !strings.Contains(env["PATH"], "/usr/local/bin") {
			t.Errorf("missing unix toolchain dirs in PATH: %q", env["PATH"])
		}
	}
	for _, suffix := range []string{
		filepath.Join(".local", "share", "mise", "shims"),
		filepath.Join(".cargo", "bin"),
		filepath.Join(".local", "bin"),
	} {
		if !strings.Contains(env["PATH"], suffix) {
			t.Errorf("missing %q in PATH: %q", suffix, env["PATH"])
		}
	}
}

func TestWindowsMixedCasePathConsolidation(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only mixed-case Path consolidation test")
	}
	tmp := t.TempDir()
	customDir := `C:\CustomTools\bin`
	itemDir := `C:\ItemTools\bin`

	env, err := LoadExecutionEnv(context.Background(), model.LoadEnvOptions{
		WorkspacePath: tmp,
		BaseEnv:       map[string]string{"Path": customDir, "EXISTING": "yes"},
		ItemEnv:       map[string]string{"pAtH": itemDir},
		SkipLoginShell: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if env["EXISTING"] != "yes" {
		t.Fatalf("EXISTING = %q, want yes", env["EXISTING"])
	}
	if _, hasMixed := env["Path"]; hasMixed {
		t.Fatalf("mixed-case Path key must be removed")
	}
	if _, hasMixedItem := env["pAtH"]; hasMixedItem {
		t.Fatalf("mixed-case pAtH key must be removed")
	}
	if !strings.Contains(env["PATH"], customDir) || !strings.Contains(env["PATH"], itemDir) {
		t.Fatalf("PATH missing expected entries: %q", env["PATH"])
	}
	if !strings.HasPrefix(env["PATH"], itemDir) {
		t.Fatalf("itemEnv PATH should be prepended, got: %q", env["PATH"])
	}
	if !strings.Contains(env["PATH"], filepath.Join(".local", "share", "mise", "shims")) {
		t.Fatalf("missing mise shims in PATH: %q", env["PATH"])
	}
}
