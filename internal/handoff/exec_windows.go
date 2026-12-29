//go:build windows

package handoff

import (
	"os/exec"
	"syscall"
)

func prepareHiddenCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
