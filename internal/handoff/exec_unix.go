//go:build !windows

package handoff

import "os/exec"

func prepareHiddenCmd(_ *exec.Cmd) {}
