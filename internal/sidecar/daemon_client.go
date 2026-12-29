package sidecar

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agy-runner/internal/model"
)

const (
	// DefaultDaemonTimeout is the default timeout for loopback daemon calls.
	DefaultDaemonTimeout = 4 * time.Second
)

// DaemonCallResult represents the outcome of calling the local loopback daemon.
type DaemonCallResult struct {
	Available bool
	Status    int
	Reason    string
	Data      map[string]any
}

// DaemonInfoPath returns `<dataDir>/daemon.json`.
func DaemonInfoPath(dataDir string) string {
	return filepath.Join(dataDir, "daemon.json")
}

// ReadDaemonInfo reads and validates `<dataDir>/daemon.json`.
func ReadDaemonInfo(dataDir string) (model.DaemonInfo, bool) {
	var info model.DaemonInfo
	raw, err := os.ReadFile(DaemonInfoPath(dataDir))
	if err != nil {
		return info, false
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return info, false
	}
	if info.Port <= 0 || info.Port > 65535 || strings.TrimSpace(info.Token) == "" {
		return info, false
	}
	return info, true
}

// CallDaemon sends an authenticated POST request to `/internal/<op>` on the running daemon.
func CallDaemon(ctx context.Context, client *http.Client, dataDir, op string, payload any, timeout time.Duration) DaemonCallResult {
	info, ok := ReadDaemonInfo(dataDir)
	if !ok {
		return DaemonCallResult{Available: false, Reason: "missing_daemon_info"}
	}
	if timeout <= 0 {
		timeout = DefaultDaemonTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var bodyBytes []byte
	var err error
	if payload == nil {
		bodyBytes = []byte("{}")
	} else {
		bodyBytes, err = json.Marshal(payload)
		if err != nil {
			return DaemonCallResult{Available: false, Reason: "marshal_error"}
		}
	}

	url := fmt.Sprintf("http://127.0.0.1:%d/internal/%s", info.Port, op)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return DaemonCallResult{Available: false, Reason: "request_error"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+info.Token)

	if client == nil {
		client = &http.Client{}
	}
	resp, err := client.Do(req)
	if err != nil {
		if reqCtx.Err() == context.DeadlineExceeded {
			return DaemonCallResult{Available: false, Reason: "timeout"}
		}
		return DaemonCallResult{Available: false, Reason: "unreachable"}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return DaemonCallResult{Available: false, Status: resp.StatusCode, Reason: "unauthorized"}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return DaemonCallResult{Available: false, Status: resp.StatusCode, Reason: "read_error"}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return DaemonCallResult{Available: false, Status: resp.StatusCode, Reason: "invalid_json"}
	}

	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		return DaemonCallResult{Available: false, Status: resp.StatusCode, Reason: "invalid_json"}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if okVal, exists := data["ok"]; exists {
			if b, isBool := okVal.(bool); isBool && !b {
				return DaemonCallResult{Available: true, Status: resp.StatusCode, Data: data}
			}
		}
		return DaemonCallResult{Available: false, Status: resp.StatusCode, Reason: fmt.Sprintf("http_%d", resp.StatusCode)}
	}

	return DaemonCallResult{Available: true, Status: resp.StatusCode, Data: data}
}

// WriteJSONAtomic writes JSON atomically to targetPath using a temporary file and rename.
func WriteJSONAtomic(targetPath string, value any, perm os.FileMode) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".agy-runner-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		// On Windows, Rename may fail if target exists; remove then retry once.
		_ = os.Remove(targetPath)
		if err2 := os.Rename(tmpPath, targetPath); err2 != nil {
			return err2
		}
	}
	cleanup = false
	return nil
}

// RemoveDaemonInfoIfOwned deletes daemonPath only when its recorded pid equals expectedPID.
func RemoveDaemonInfoIfOwned(daemonPath string, expectedPID int) bool {
	raw, err := os.ReadFile(daemonPath)
	if err != nil {
		return false
	}
	var parsed struct {
		PID int `json:"pid"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return false
	}
	if parsed.PID != expectedPID {
		return false
	}
	if err := os.Remove(daemonPath); err != nil {
		return false
	}
	return true
}
