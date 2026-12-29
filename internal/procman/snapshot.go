package procman

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"agy-runner/internal/model"
)

type snapshotInspector interface {
	InspectPortOwnerFromSnapshot(snap *model.PortSnapshot, port int, workspacePath string) model.PortOwnerInfo
}

var (
	winQuotedPathRe   = regexp.MustCompile(`"([A-Za-z]:[\\/][^"]+)"`)
	winUnquotedPathRe = regexp.MustCompile(`(?:^|[\s=])([A-Za-z]:[\\/][^\s"']+)`)
)

func (m *Manager) inspectPortFromSnapshot(snap *model.PortSnapshot, port int, workspacePath string) model.PortOwnerInfo {
	if m.portProbe != nil {
		if si, ok := m.portProbe.(snapshotInspector); ok {
			return si.InspectPortOwnerFromSnapshot(snap, port, workspacePath)
		}
	}
	return defaultInspectPortOwnerFromSnapshot(snap, port, workspacePath)
}

func defaultInspectPortOwnerFromSnapshot(snap *model.PortSnapshot, port int, workspacePath string) model.PortOwnerInfo {
	if snap == nil || port <= 0 || port > 65535 {
		return model.PortOwnerInfo{Occupied: false}
	}
	listeners := snap.Listeners[port]
	if len(listeners) == 0 {
		return model.PortOwnerInfo{Occupied: false}
	}

	owner := listeners[0]
	proc := snap.Processes[owner.PID]
	cmdName := strings.TrimSpace(proc.Name)
	cmdLine := proc.CommandLine
	cwd := strings.TrimSpace(proc.Cwd)

	relation := "other-process"
	matchedDir := cwd
	normWs := ""
	if workspacePath != "" {
		normWs = normalizeWorkspacePath(workspacePath)
	}

	if normWs != "" {
		if cwd != "" {
			normCwd := normalizeWorkspacePath(cwd)
			if normCwd != "" {
				matchedDir = normCwd
				if isPathEqual(normWs, normCwd) || isPathInsideDir(normWs, normCwd) {
					relation = "same-project"
				} else {
					wsGit := resolveGitInfo(normWs).GitCommonDir
					cwdGit := resolveGitInfo(normCwd).GitCommonDir
					if wsGit != nil && cwdGit != nil && isPathEqual(*wsGit, *cwdGit) {
						relation = "sibling-worktree"
					}
				}
			}
		}

		if relation == "other-process" && isWindows && cmdLine != "" {
			wsLower := strings.ToLower(strings.ReplaceAll(normWs, `\`, `/`))
			cmdLower := strings.ToLower(strings.ReplaceAll(cmdLine, `\`, `/`))
			if idx := strings.Index(cmdLower, wsLower); idx != -1 {
				end := idx + len(wsLower)
				if end >= len(cmdLower) || cmdLower[end] == '/' || cmdLower[end] == '"' || cmdLower[end] == '\'' || unicode.IsSpace(rune(cmdLower[end])) {
					relation = "same-project"
					matchedDir = normWs
				}
			}
			if relation == "other-process" {
				wsGit := resolveGitInfo(normWs).GitCommonDir
				for _, rawCand := range extractWindowsPaths(cmdLine) {
					normCand := normalizeWorkspacePath(rawCand)
					if normCand == "" {
						continue
					}
					if isPathInsideDir(normWs, normCand) {
						relation = "same-project"
						matchedDir = normWs
						break
					}
					if wsGit != nil {
						checkDir := normCand
						if info, err := os.Stat(checkDir); err == nil && !info.IsDir() {
							checkDir = filepath.Dir(checkDir)
						}
						candGit := resolveGitInfo(checkDir).GitCommonDir
						if candGit != nil && isPathEqual(*wsGit, *candGit) {
							relation = "sibling-worktree"
							matchedDir = checkDir
							break
						}
					}
				}
			}
		}
	}

	return model.PortOwnerInfo{
		Occupied: true,
		Relation: relation,
		PID:      owner.PID,
		Command:  cmdName,
		Cwd:      matchedDir,
	}
}

func extractWindowsPaths(commandLine string) []string {
	var out []string
	for _, m := range winQuotedPathRe.FindAllStringSubmatch(commandLine, -1) {
		if len(m) > 1 {
			out = append(out, m[1])
		}
	}
	for _, m := range winUnquotedPathRe.FindAllStringSubmatch(commandLine, -1) {
		if len(m) > 1 {
			out = append(out, m[1])
		}
	}
	return out
}
