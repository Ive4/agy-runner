//go:build windows

package procman

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

func resolveComSpec() string {
	if comspec := strings.TrimSpace(os.Getenv("ComSpec")); comspec != "" {
		return comspec
	}
	return "cmd.exe"
}

func buildShellCmd(command, cwd string, env []string) *exec.Cmd {
	comspec := resolveComSpec()
	quotedComSpec := comspec
	if strings.ContainsAny(comspec, " \t") && !(strings.HasPrefix(comspec, `"`) && strings.HasSuffix(comspec, `"`)) {
		quotedComSpec = `"` + comspec + `"`
	}
	cmd := exec.Command(comspec)
	cmd.Dir = cwd
	if env != nil {
		cmd.Env = env
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow: true,
		CmdLine:    quotedComSpec + ` /d /s /c "` + command + `"`,
	}
	return cmd
}

func runShellCommandWithTimeout(ctx context.Context, command, cwd string) {
	cmd := buildShellCmd(command, cwd, nil)
	if err := cmd.Start(); err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		<-done
	}
}
