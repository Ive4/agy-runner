//go:build !windows

package artifact

import (
	"os/exec"
	"syscall"
)

func prepareHiddenCmd(_ *exec.Cmd) {}

func prepareDetachedCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
