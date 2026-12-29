//go:build darwin

package procman

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

func notifyMacOS(title, message string) {
	if strings.TrimSpace(title) == "" {
		title = "AGY Runner"
	}
	safeTitle := strings.ReplaceAll(title, `"`, `\"`)
	safeMsg := strings.ReplaceAll(message, `"`, `\"`)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	go func() {
		defer cancel()
		_ = exec.CommandContext(ctx, "osascript", "-e", `display notification "`+safeMsg+`" with title "`+safeTitle+`"`).Run()
	}()
}
