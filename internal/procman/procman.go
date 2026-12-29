package procman

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"agy-runner/internal/model"
)

const (
	defaultReadinessTimeout = 25 * time.Second
	defaultPollInterval     = 150 * time.Millisecond
	defaultStopCmdTimeout   = 5 * time.Second
	defaultProbeTimeoutMs   = 600
	defaultTerminateGraceMs = 1200
	disposeTerminateGraceMs = 600
	noPortReadyDelay        = 500 * time.Millisecond
	defaultTailLines        = 30
)

// Options configures a ProcessManager instance.
type Options struct {
	Registry         model.RegistryStore
	UiPrefs          model.UiPrefsStore
	PortProbe        model.PortProber
	EnvLoader        model.EnvLoader
	ArtifactVerifier model.ArtifactVerifier
	StaticPreview    model.StaticPreviewer
	OnChange         func(workspacePath string)
	ReadinessTimeout time.Duration
	PollInterval     time.Duration
	SkipLoginShell   bool
}

type serviceState struct {
	workspacePath   string
	projectID       string
	serviceID       string
	status          string
	activePort      *int
	activeURL       *string
	driftedFromPort *int
	external        bool
	externalPID     *int
	conflictKind    *string
	conflictOwner   *string
	errorSummary    *string
	exitCode        *int
	cmd             *exec.Cmd
	pid             int
	runToken        uint64
	intentionalStop bool
	startedAt       time.Time
}

type deliveryState struct {
	workspacePath string
	projectID     string
	deliveryID    string
	status        string
	durationMs    *int64
	durationText  *string
	finishedAt    *string
	artifact      *model.ArtifactInfo
	artifacts     []model.ArtifactInfo
	errorSummary  *string
	exitCode      *int
}

type cacheInvalidator interface {
	InvalidateCache()
}

// Manager implements model.ProcessManager.
type Manager struct {
	registry         model.RegistryStore
	uiPrefs          model.UiPrefsStore
	portProbe        model.PortProber
	envLoader        model.EnvLoader
	artifactVerifier model.ArtifactVerifier
	staticPreview    model.StaticPreviewer
	onChange         func(workspacePath string)
	readinessTimeout time.Duration
	pollInterval     time.Duration
	skipLoginShell   bool

	mu             sync.Mutex
	serviceStates  map[string]*serviceState
	deliveryStates map[string]*deliveryState
	outputBuffers  map[string]*ringBuffer
}

var _ model.ProcessManager = (*Manager)(nil)

// New constructs a new ProcessManager.
func New(opts Options) *Manager {
	readiness := opts.ReadinessTimeout
	if readiness <= 0 {
		readiness = defaultReadinessTimeout
	}
	poll := opts.PollInterval
	if poll <= 0 {
		poll = defaultPollInterval
	}
	return &Manager{
		registry:         opts.Registry,
		uiPrefs:          opts.UiPrefs,
		portProbe:        opts.PortProbe,
		envLoader:        opts.EnvLoader,
		artifactVerifier: opts.ArtifactVerifier,
		staticPreview:    opts.StaticPreview,
		onChange:         opts.OnChange,
		readinessTimeout: readiness,
		pollInterval:     poll,
		skipLoginShell:   opts.SkipLoginShell,
		serviceStates:    make(map[string]*serviceState),
		deliveryStates:   make(map[string]*deliveryState),
		outputBuffers:    make(map[string]*ringBuffer),
	}
}

func keyFor(workspacePath, itemID string) string {
	return computeProjectID(workspacePath) + ":" + itemID
}

func (m *Manager) getBuffer(workspacePath, itemID string) *ringBuffer {
	key := keyFor(workspacePath, itemID)
	m.mu.Lock()
	defer m.mu.Unlock()
	buf, ok := m.outputBuffers[key]
	if !ok {
		buf = newRingBuffer(ringMaxLines, ringMaxBytes)
		m.outputBuffers[key] = buf
	}
	return buf
}

func (m *Manager) getOrCreateServiceStateLocked(workspacePath, serviceID string) *serviceState {
	key := keyFor(workspacePath, serviceID)
	st, ok := m.serviceStates[key]
	if !ok {
		st = &serviceState{
			workspacePath: normalizeWorkspacePath(workspacePath),
			projectID:     computeProjectID(workspacePath),
			serviceID:     serviceID,
			status:        "stopped",
		}
		m.serviceStates[key] = st
	}
	return st
}

func (m *Manager) getOrCreateDeliveryStateLocked(workspacePath, deliveryID string) *deliveryState {
	key := keyFor(workspacePath, deliveryID)
	st, ok := m.deliveryStates[key]
	if !ok {
		st = &deliveryState{
			workspacePath: normalizeWorkspacePath(workspacePath),
			projectID:     computeProjectID(workspacePath),
			deliveryID:    deliveryID,
			status:        "idle",
			artifacts:     []model.ArtifactInfo{},
		}
		m.deliveryStates[key] = st
	}
	return st
}

func (m *Manager) emitChange(workspacePath string) {
	if m.onChange == nil {
		return
	}
	norm := normalizeWorkspacePath(workspacePath)
	defer func() {
		_ = recover()
	}()
	m.onChange(norm)
}

func (m *Manager) invalidatePortCache() {
	if m.portProbe == nil {
		return
	}
	if ci, ok := m.portProbe.(cacheInvalidator); ok {
		ci.InvalidateCache()
	}
}

func (m *Manager) getProject(workspacePath string) *model.Project {
	if m.registry == nil {
		return nil
	}
	return m.registry.GetProject(workspacePath)
}

func (m *Manager) getPrefs(workspacePath string, project *model.Project) model.UiPrefs {
	if m.uiPrefs == nil {
		return model.NewEmptyUiPrefs()
	}
	prefs := m.uiPrefs.GetPrefs(workspacePath, project)
	prefs.EnsureNonNil()
	return prefs
}

func (m *Manager) getPrefsByProjectID(projectID string, project *model.Project) model.UiPrefs {
	if m.uiPrefs == nil {
		return model.NewEmptyUiPrefs()
	}
	prefs := m.uiPrefs.GetPrefsByProjectID(projectID, project)
	prefs.EnsureNonNil()
	return prefs
}

func (m *Manager) fetchSnapshot(ctx context.Context, forceFresh bool) *model.PortSnapshot {
	if m.portProbe == nil {
		return nil
	}
	snap, err := m.portProbe.Snapshot(ctx, forceFresh)
	if err != nil {
		return nil
	}
	return snap
}

func (m *Manager) inspectPortForReconcile(ctx context.Context, snap *model.PortSnapshot, port int, normWs string) model.PortOwnerInfo {
	if m.portProbe == nil || port <= 0 {
		return model.PortOwnerInfo{Occupied: false}
	}
	if snap != nil {
		return m.inspectPortFromSnapshot(snap, port, normWs)
	}
	info, err := m.portProbe.InspectPortOwner(ctx, port, normWs, false)
	if err != nil {
		return model.PortOwnerInfo{Occupied: false}
	}
	return info
}

func buildServiceViewLocked(spec model.ServiceSpec, st *serviceState) model.ServiceView {
	var cwd *string
	if spec.Cwd != "" {
		cwd = strPtr(spec.Cwd)
	}
	var protocol *string
	if spec.Protocol != "" {
		protocol = strPtr(spec.Protocol)
	}
	var stopCmd *string
	if spec.StopCommand != "" {
		stopCmd = strPtr(spec.StopCommand)
	}
	var repo *string
	if spec.Repo != "" {
		repo = strPtr(spec.Repo)
	}
	autoStart := true
	if spec.AutoStart != nil {
		autoStart = *spec.AutoStart
	}
	return model.ServiceView{
		ID:              spec.ID,
		Name:            spec.Name,
		Command:         spec.Command,
		Cwd:             cwd,
		ExpectedPort:    cloneIntPtr(spec.ExpectedPort),
		Protocol:        protocol,
		StopCommand:     stopCmd,
		Repo:            repo,
		AutoStart:       autoStart,
		Status:          st.status,
		ActivePort:      cloneIntPtr(st.activePort),
		ActiveURL:       cloneStrPtr(st.activeURL),
		DriftedFromPort: cloneIntPtr(st.driftedFromPort),
		External:        st.external,
		ExternalPID:     cloneIntPtr(st.externalPID),
		ConflictKind:    cloneStrPtr(st.conflictKind),
		ConflictOwner:   cloneStrPtr(st.conflictOwner),
		ErrorSummary:    cloneStrPtr(st.errorSummary),
	}
}

func buildDeliveryViewLocked(spec model.DeliverySpec, st *deliveryState) model.DeliveryView {
	var cwd *string
	if spec.Cwd != "" {
		cwd = strPtr(spec.Cwd)
	}
	var repo *string
	if spec.Repo != "" {
		repo = strPtr(spec.Repo)
	}
	v := model.DeliveryView{
		ID:               spec.ID,
		Name:             spec.Name,
		Command:          spec.Command,
		Cwd:              cwd,
		ArtifactPatterns: cloneStringSlice(spec.ArtifactPatterns),
		Repo:             repo,
		Status:           st.status,
		DurationMs:       cloneInt64Ptr(st.durationMs),
		DurationText:     cloneStrPtr(st.durationText),
		FinishedAt:       cloneStrPtr(st.finishedAt),
		Artifact:         cloneArtifactPtr(st.artifact),
		PostActions:      clonePostActions(spec.PostActions),
		ErrorSummary:     cloneStrPtr(st.errorSummary),
	}
	v.EnsureNonNil()
	return v
}

func applyConflictStateLocked(st *serviceState, info model.PortOwnerInfo) {
	st.status = "conflict"
	st.external = false
	if info.PID > 0 {
		st.externalPID = intPtr(info.PID)
	} else {
		st.externalPID = nil
	}
	st.activePort = nil
	st.activeURL = nil
	st.driftedFromPort = nil
	if info.Relation == "sibling-worktree" {
		st.conflictKind = strPtr("worktree")
		switch {
		case info.Cwd != "":
			st.conflictOwner = strPtr(info.Cwd)
		case info.Command != "":
			st.conflictOwner = strPtr(info.Command)
		case info.PID > 0:
			st.conflictOwner = strPtr(fmt.Sprintf("PID %d", info.PID))
		default:
			st.conflictOwner = strPtr("unknown")
		}
		st.errorSummary = strPtr("兄弟 Worktree 占用端口")
	} else {
		st.conflictKind = strPtr("process")
		switch {
		case info.Command != "":
			st.conflictOwner = strPtr(info.Command)
		case info.PID > 0:
			st.conflictOwner = strPtr(fmt.Sprintf("PID %d", info.PID))
		default:
			st.conflictOwner = strPtr("unknown")
		}
		st.errorSummary = strPtr("端口被其他进程占用")
	}
}

func applyAdoptedStateLocked(st *serviceState, spec model.ServiceSpec, info model.PortOwnerInfo) {
	st.status = "running"
	st.external = true
	if info.PID > 0 {
		st.externalPID = intPtr(info.PID)
	} else {
		st.externalPID = nil
	}
	st.activePort = cloneIntPtr(spec.ExpectedPort)
	if spec.ExpectedPort != nil {
		st.activeURL = strPtr(formatServiceURL(spec, *spec.ExpectedPort))
	} else {
		st.activeURL = nil
	}
	st.driftedFromPort = nil
	st.conflictKind = nil
	st.conflictOwner = nil
	st.errorSummary = nil
}

func (m *Manager) reconcileServiceWithSnapshot(ctx context.Context, normWs string, spec model.ServiceSpec, snap *model.PortSnapshot) model.ServiceView {
	m.mu.Lock()
	st := m.getOrCreateServiceStateLocked(normWs, spec.ID)
	skip := spec.ExpectedPort == nil || *spec.ExpectedPort <= 0 ||
		st.status == "starting" ||
		(st.status == "running" && st.cmd != nil && !st.external)
	if skip {
		view := buildServiceViewLocked(spec, st)
		m.mu.Unlock()
		return view
	}
	port := *spec.ExpectedPort
	m.mu.Unlock()

	info := m.inspectPortForReconcile(ctx, snap, port, normWs)

	m.mu.Lock()
	defer m.mu.Unlock()
	st = m.getOrCreateServiceStateLocked(normWs, spec.ID)
	if st.status == "starting" || (st.status == "running" && st.cmd != nil && !st.external) {
		return buildServiceViewLocked(spec, st)
	}
	if info.Occupied {
		if info.Relation == "same-project" {
			applyAdoptedStateLocked(st, spec, info)
		} else if st.status != "running" {
			applyConflictStateLocked(st, info)
		}
	} else if st.external && st.status == "running" {
		st.status = "stopped"
		st.external = false
		st.externalPID = nil
		st.activePort = nil
		st.activeURL = nil
		st.driftedFromPort = nil
		st.conflictKind = nil
		st.conflictOwner = nil
		st.errorSummary = nil
	} else if st.status == "conflict" {
		st.status = "stopped"
		st.externalPID = nil
		st.conflictKind = nil
		st.conflictOwner = nil
		st.errorSummary = nil
	}
	return buildServiceViewLocked(spec, st)
}

func (m *Manager) GetGlobalRunning(excludeWorkspacePaths []string) []model.RunningService {
	excludes := normalizeWorkspacePaths(excludeWorkspacePaths)

	type rawEntry struct {
		workspacePath string
		serviceID     string
		activePort    *int
		activeURL     *string
	}

	m.mu.Lock()
	entries := make([]rawEntry, 0)
	for _, st := range m.serviceStates {
		if st.status != "running" {
			continue
		}
		excluded := false
		for _, ex := range excludes {
			if isPathEqual(st.workspacePath, ex) {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		entries = append(entries, rawEntry{
			workspacePath: st.workspacePath,
			serviceID:     st.serviceID,
			activePort:    cloneIntPtr(st.activePort),
			activeURL:     cloneStrPtr(st.activeURL),
		})
	}
	m.mu.Unlock()

	if len(entries) == 0 {
		return []model.RunningService{}
	}

	projCache := make(map[string]*model.Project, len(entries))
	running := make([]model.RunningService, 0, len(entries))
	for _, e := range entries {
		proj, ok := projCache[e.workspacePath]
		if !ok {
			proj = m.getProject(e.workspacePath)
			projCache[e.workspacePath] = proj
		}
		projectName := pathBaseName(e.workspacePath)
		serviceName := e.serviceID
		if proj != nil {
			if proj.DisplayName != "" {
				projectName = proj.DisplayName
			}
			for _, s := range proj.Services {
				if s.ID == e.serviceID {
					serviceName = s.Name
					break
				}
			}
		}
		running = append(running, model.RunningService{
			WorkspacePath: e.workspacePath,
			ProjectName:   projectName,
			ServiceID:     e.serviceID,
			ServiceName:   serviceName,
			ActivePort:    e.activePort,
			ActiveURL:     e.activeURL,
		})
	}
	return running
}

func (m *Manager) GetProjectView(ctx context.Context, workspacePath string) (model.ProjectView, error) {
	normWs := normalizeWorkspacePath(workspacePath)
	project := m.getProject(normWs)
	otherRunning := m.GetGlobalRunning([]string{normWs})

	if project == nil {
		gitInfo := resolveGitInfo(normWs)
		displayName := pathBaseName(normWs)
		if displayName == "" {
			displayName = normWs
		}
		view := model.ProjectView{
			Registered:    false,
			WorkspacePath: normWs,
			DisplayName:   displayName,
			GitBranch:     gitInfo.Branch,
			IsWorktree:    gitInfo.IsWorktree,
			Repos:         []model.RepoSpec{},
			UiPrefs:       m.getPrefs(normWs, nil),
			Services:      []model.ServiceView{},
			Deliveries:    []model.DeliveryView{},
			OtherRunning:  otherRunning,
		}
		view.EnsureNonNil()
		return view, nil
	}

	// Single snapshot across all services in this project view.
	snap := m.fetchSnapshot(ctx, false)

	services := make([]model.ServiceView, 0, len(project.Services))
	for _, spec := range project.Services {
		services = append(services, m.reconcileServiceWithSnapshot(ctx, normWs, spec, snap))
	}

	m.mu.Lock()
	deliveries := make([]model.DeliveryView, 0, len(project.Deliveries))
	for _, spec := range project.Deliveries {
		st := m.getOrCreateDeliveryStateLocked(normWs, spec.ID)
		deliveries = append(deliveries, buildDeliveryViewLocked(spec, st))
	}
	m.mu.Unlock()

	view := model.ProjectView{
		Registered:    true,
		WorkspacePath: normWs,
		DisplayName:   project.DisplayName,
		GitBranch:     cloneStrPtr(project.GitBranch),
		IsWorktree:    project.IsWorktree,
		InheritedFrom: cloneStrPtr(project.InheritedFrom),
		InheritedName: cloneStrPtr(project.InheritedName),
		Repos:         cloneRepoSpecs(project.Repos),
		UiPrefs:       m.getPrefs(normWs, project),
		Services:      services,
		Deliveries:    deliveries,
		OtherRunning:  otherRunning,
	}
	view.EnsureNonNil()
	return view, nil
}

func (m *Manager) loadEnvSlice(ctx context.Context, normWs, cwd string, itemEnv map[string]string) []string {
	var envMap map[string]string
	if m.envLoader != nil {
		loaded, err := m.envLoader.LoadExecutionEnv(ctx, model.LoadEnvOptions{
			WorkspacePath:  normWs,
			Cwd:            cwd,
			ItemEnv:        cloneStringMap(itemEnv),
			SkipLoginShell: m.skipLoginShell,
		})
		if err == nil && loaded != nil {
			envMap = loaded
		}
	}
	if envMap == nil {
		envMap = make(map[string]string)
		for _, kv := range os.Environ() {
			if idx := strings.IndexByte(kv, '='); idx > 0 {
				envMap[kv[:idx]] = kv[idx+1:]
			}
		}
		for k, v := range itemEnv {
			envMap[k] = v
		}
	}
	keys := make([]string, 0, len(envMap))
	for k := range envMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k + "=" + envMap[k]
	}
	return out
}

func (m *Manager) startServiceInternal(ctx context.Context, normWs, serviceID string, forceReleasePort bool, visited map[string]bool) (model.ServiceView, error) {
	if visited[serviceID] {
		return model.ServiceView{}, fmt.Errorf("Circular service dependency detected: %s", serviceID)
	}
	visited[serviceID] = true

	project := m.getProject(normWs)
	if project == nil {
		return model.ServiceView{}, fmt.Errorf("Project is not registered: %s", normWs)
	}
	var spec *model.ServiceSpec
	for i := range project.Services {
		if project.Services[i].ID == serviceID {
			s := project.Services[i]
			spec = &s
			break
		}
	}
	if spec == nil {
		return model.ServiceView{}, fmt.Errorf("Service not found: %s", serviceID)
	}

	for _, depID := range spec.DependsOn {
		m.mu.Lock()
		depStatus := m.getOrCreateServiceStateLocked(normWs, depID).status
		m.mu.Unlock()
		if depStatus != "running" {
			if _, err := m.startServiceInternal(ctx, normWs, depID, forceReleasePort, visited); err != nil {
				return model.ServiceView{}, err
			}
		}
	}

	m.mu.Lock()
	st := m.getOrCreateServiceStateLocked(normWs, serviceID)
	if st.status == "running" && (st.cmd != nil || st.external) {
		view := buildServiceViewLocked(*spec, st)
		m.mu.Unlock()
		return view, nil
	}
	m.mu.Unlock()

	if spec.ExpectedPort != nil && *spec.ExpectedPort > 0 && m.portProbe != nil {
		port := *spec.ExpectedPort
		owner, _ := m.portProbe.InspectPortOwner(ctx, port, normWs, true)
		if owner.Occupied {
			if owner.Relation == "same-project" && !forceReleasePort {
				m.mu.Lock()
				st = m.getOrCreateServiceStateLocked(normWs, serviceID)
				applyAdoptedStateLocked(st, *spec, owner)
				st.exitCode = nil
				view := buildServiceViewLocked(*spec, st)
				m.mu.Unlock()
				m.emitChange(normWs)
				return view, nil
			}
			if forceReleasePort {
				m.portProbe.TerminatePortOwner(ctx, port, defaultTerminateGraceMs)
				m.invalidatePortCache()
				if err := sleepCtx(ctx, 100*time.Millisecond); err != nil {
					return model.ServiceView{}, err
				}
			} else {
				m.mu.Lock()
				st = m.getOrCreateServiceStateLocked(normWs, serviceID)
				applyConflictStateLocked(st, owner)
				view := buildServiceViewLocked(*spec, st)
				m.mu.Unlock()
				m.emitChange(normWs)
				return view, nil
			}
		}
	}

	cwd := resolveAbsCwd(normWs, spec.Cwd)
	env := m.loadEnvSlice(ctx, normWs, cwd, spec.Env)

	buf := m.getBuffer(normWs, serviceID)
	buf.Clear()

	var sniffMu sync.Mutex
	var sniffed []model.ExtractedURL
	writer := &outputWriter{
		onChunk: func(chunk string) {
			buf.Append(chunk)
			if m.portProbe != nil {
				found := m.portProbe.ExtractURLsFromText(chunk)
				if len(found) > 0 {
					sniffMu.Lock()
					sniffed = append(sniffed, found...)
					sniffMu.Unlock()
				}
			}
		},
	}

	cmd := buildShellCmd(spec.Command, cwd, env)
	cmd.Stdout = writer
	cmd.Stderr = writer

	m.mu.Lock()
	st = m.getOrCreateServiceStateLocked(normWs, serviceID)
	st.runToken++
	myToken := st.runToken
	st.status = "starting"
	st.activePort = nil
	st.activeURL = nil
	st.driftedFromPort = nil
	st.external = false
	st.externalPID = nil
	st.conflictKind = nil
	st.conflictOwner = nil
	st.errorSummary = nil
	st.exitCode = nil
	st.intentionalStop = false
	st.startedAt = time.Now()
	st.cmd = nil
	st.pid = 0
	m.mu.Unlock()
	m.emitChange(normWs)

	if err := cmd.Start(); err != nil {
		buf.Append("\n" + err.Error() + "\n")
		m.mu.Lock()
		st = m.getOrCreateServiceStateLocked(normWs, serviceID)
		if st.runToken == myToken && !st.intentionalStop {
			st.cmd = nil
			st.pid = 0
			st.status = "error"
			st.errorSummary = strPtr("启动失败 (ERR)")
		}
		view := buildServiceViewLocked(*spec, st)
		m.mu.Unlock()
		m.emitChange(normWs)
		return view, nil
	}

	childPID := 0
	if cmd.Process != nil {
		childPID = cmd.Process.Pid
	}

	m.mu.Lock()
	st = m.getOrCreateServiceStateLocked(normWs, serviceID)
	if st.runToken != myToken {
		m.mu.Unlock()
		if m.portProbe != nil && childPID > 0 {
			m.portProbe.TerminatePID(context.Background(), childPID, defaultTerminateGraceMs)
		} else if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		m.mu.Lock()
		view := buildServiceViewLocked(*spec, st)
		m.mu.Unlock()
		return view, nil
	}
	st.cmd = cmd
	st.pid = childPID
	startedAt := st.startedAt
	m.mu.Unlock()

	exitedCh := make(chan struct{})
	go func() {
		defer close(exitedCh)
		waitErr := cmd.Wait()
		code := 0
		hasCode := true
		sigLabel := ""
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
			if code < 0 && waitErr != nil {
				hasCode = false
				sigLabel = waitErr.Error()
			}
		} else if waitErr != nil {
			hasCode = false
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				code = exitErr.ExitCode()
				hasCode = true
			} else {
				sigLabel = waitErr.Error()
			}
		}

		m.invalidatePortCache()

		m.mu.Lock()
		s := m.getOrCreateServiceStateLocked(normWs, serviceID)
		if s.runToken != myToken {
			m.mu.Unlock()
			return
		}
		s.cmd = nil
		s.pid = 0
		if hasCode {
			s.exitCode = intPtr(code)
		} else {
			s.exitCode = nil
		}
		if s.intentionalStop {
			s.status = "stopped"
			s.activePort = nil
			s.activeURL = nil
			s.driftedFromPort = nil
			s.errorSummary = nil
		} else {
			s.status = "error"
			s.activePort = nil
			s.activeURL = nil
			if hasCode {
				s.errorSummary = strPtr(fmt.Sprintf("启动失败 (%d)", code))
			} else if sigLabel != "" {
				s.errorSummary = strPtr(fmt.Sprintf("启动失败 (%s)", sigLabel))
			} else {
				s.errorSummary = strPtr("启动失败 (ERR)")
			}
		}
		m.mu.Unlock()
		m.emitChange(normWs)
	}()

	deadline := time.Now().Add(m.readinessTimeout)
	probeProtocol := spec.Protocol
	if probeProtocol == "" {
		if spec.ExpectedPort != nil && *spec.ExpectedPort > 0 {
			probeProtocol = "http"
		} else {
			probeProtocol = "tcp"
		}
	}
	healthPath := spec.HealthPath
	if healthPath == "" {
		healthPath = "/"
	}

	type probeCandidate struct {
		port     int
		protocol string
		url      string
	}

	for time.Now().Before(deadline) {
		select {
		case <-exitedCh:
			m.mu.Lock()
			view := buildServiceViewLocked(*spec, m.getOrCreateServiceStateLocked(normWs, serviceID))
			m.mu.Unlock()
			return view, nil
		case <-ctx.Done():
			break
		default:
		}

		if ctx.Err() != nil {
			break
		}

		m.mu.Lock()
		s := m.getOrCreateServiceStateLocked(normWs, serviceID)
		if s.runToken != myToken || s.intentionalStop {
			view := buildServiceViewLocked(*spec, s)
			m.mu.Unlock()
			return view, nil
		}
		m.mu.Unlock()

		sniffMu.Lock()
		candidates := make([]probeCandidate, 0, len(sniffed)+1)
		seenPorts := make(map[int]bool, len(sniffed)+1)
		for i := len(sniffed) - 1; i >= 0; i-- {
			entry := sniffed[i]
			if entry.Port > 0 && !seenPorts[entry.Port] {
				seenPorts[entry.Port] = true
				proto := entry.Protocol
				if proto == "" {
					proto = probeProtocol
				}
				candidates = append(candidates, probeCandidate{
					port:     entry.Port,
					protocol: proto,
					url:      entry.URL,
				})
			}
		}
		sniffMu.Unlock()

		if spec.ExpectedPort != nil && *spec.ExpectedPort > 0 && !seenPorts[*spec.ExpectedPort] {
			candidates = append(candidates, probeCandidate{
				port:     *spec.ExpectedPort,
				protocol: probeProtocol,
				url:      formatServiceURL(*spec, *spec.ExpectedPort),
			})
		}

		if len(candidates) == 0 {
			waitThreshold := noPortReadyDelay
			if m.readinessTimeout < waitThreshold {
				waitThreshold = m.readinessTimeout
			}
			if time.Since(startedAt) >= waitThreshold {
				m.mu.Lock()
				s := m.getOrCreateServiceStateLocked(normWs, serviceID)
				if s.runToken == myToken && !s.intentionalStop && s.cmd != nil {
					s.status = "running"
					s.errorSummary = nil
				}
				view := buildServiceViewLocked(*spec, s)
				m.mu.Unlock()
				m.emitChange(normWs)
				return view, nil
			}
			select {
			case <-exitedCh:
				m.mu.Lock()
				view := buildServiceViewLocked(*spec, m.getOrCreateServiceStateLocked(normWs, serviceID))
				m.mu.Unlock()
				return view, nil
			case <-ctx.Done():
			case <-time.After(m.pollInterval):
			}
			continue
		}

		if m.portProbe != nil {
			for _, cand := range candidates {
				ready := m.portProbe.ProbePortReady(ctx, model.ProbeOptions{
					Port:       cand.port,
					Protocol:   cand.protocol,
					HealthPath: healthPath,
					TimeoutMs:  defaultProbeTimeoutMs,
				})
				if ready {
					select {
					case <-exitedCh:
						m.mu.Lock()
						view := buildServiceViewLocked(*spec, m.getOrCreateServiceStateLocked(normWs, serviceID))
						m.mu.Unlock()
						return view, nil
					default:
					}
					m.mu.Lock()
					s := m.getOrCreateServiceStateLocked(normWs, serviceID)
					if s.runToken == myToken && !s.intentionalStop {
						s.status = "running"
						s.activePort = intPtr(cand.port)
						if cand.url != "" {
							s.activeURL = strPtr(cand.url)
						} else {
							s.activeURL = strPtr(formatServiceURL(*spec, cand.port))
						}
						if spec.ExpectedPort != nil && *spec.ExpectedPort > 0 && cand.port != *spec.ExpectedPort {
							s.driftedFromPort = intPtr(*spec.ExpectedPort)
						} else {
							s.driftedFromPort = nil
						}
						s.external = false
						s.errorSummary = nil
						view := buildServiceViewLocked(*spec, s)
						m.mu.Unlock()
						m.invalidatePortCache()
						m.emitChange(normWs)
						return view, nil
					}
					view := buildServiceViewLocked(*spec, s)
					m.mu.Unlock()
					return view, nil
				}
			}
		}

		select {
		case <-exitedCh:
			m.mu.Lock()
			view := buildServiceViewLocked(*spec, m.getOrCreateServiceStateLocked(normWs, serviceID))
			m.mu.Unlock()
			return view, nil
		case <-ctx.Done():
		case <-time.After(m.pollInterval):
		}
	}

	// Readiness timeout or context canceled.
	needKill := false
	killPID := 0
	m.mu.Lock()
	s := m.getOrCreateServiceStateLocked(normWs, serviceID)
	if s.runToken == myToken && !s.intentionalStop && s.cmd != nil {
		s.intentionalStop = true
		killPID = s.pid
		s.cmd = nil
		s.pid = 0
		s.status = "error"
		s.activePort = nil
		s.activeURL = nil
		s.errorSummary = strPtr("探针超时")
		needKill = true
	}
	view := buildServiceViewLocked(*spec, s)
	m.mu.Unlock()

	if needKill {
		if m.portProbe != nil && killPID > 0 {
			m.portProbe.TerminatePID(context.Background(), killPID, defaultTerminateGraceMs)
		} else if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		m.invalidatePortCache()
		m.emitChange(normWs)
	}
	return view, nil
}

func (m *Manager) StartService(ctx context.Context, workspacePath, serviceID string, opts model.StartServiceOptions) (model.ServiceView, error) {
	normWs := normalizeWorkspacePath(workspacePath)
	return m.startServiceInternal(ctx, normWs, serviceID, opts.ForceReleasePort, make(map[string]bool))
}

func (m *Manager) StopService(ctx context.Context, workspacePath, serviceID string) (model.ServiceView, error) {
	normWs := normalizeWorkspacePath(workspacePath)
	project := m.getProject(normWs)
	var spec *model.ServiceSpec
	if project != nil {
		for i := range project.Services {
			if project.Services[i].ID == serviceID {
				s := project.Services[i]
				spec = &s
				break
			}
		}
	}

	m.mu.Lock()
	st := m.getOrCreateServiceStateLocked(normWs, serviceID)
	st.intentionalStop = true
	st.runToken++
	targetPID := 0
	if st.cmd != nil && st.cmd.Process != nil {
		targetPID = st.cmd.Process.Pid
	} else if st.pid > 0 {
		targetPID = st.pid
	} else if st.externalPID != nil && *st.externalPID > 0 {
		targetPID = *st.externalPID
	}
	procRef := st.cmd
	m.mu.Unlock()

	if spec != nil && strings.TrimSpace(spec.StopCommand) != "" {
		cwd := resolveAbsCwd(normWs, spec.Cwd)
		stopCtx, cancel := context.WithTimeout(ctx, defaultStopCmdTimeout)
		runShellCommandWithTimeout(stopCtx, spec.StopCommand, cwd)
		cancel()
	}

	if targetPID > 0 {
		if m.portProbe != nil {
			m.portProbe.TerminatePID(ctx, targetPID, defaultTerminateGraceMs)
		} else if procRef != nil && procRef.Process != nil {
			_ = procRef.Process.Kill()
		}
	}

	m.mu.Lock()
	st = m.getOrCreateServiceStateLocked(normWs, serviceID)
	st.cmd = nil
	st.pid = 0
	st.external = false
	st.externalPID = nil
	st.status = "stopped"
	st.activePort = nil
	st.activeURL = nil
	st.driftedFromPort = nil
	st.conflictKind = nil
	st.conflictOwner = nil
	st.errorSummary = nil
	var view model.ServiceView
	if spec != nil {
		view = buildServiceViewLocked(*spec, st)
	} else {
		view = model.ServiceView{ID: serviceID, Status: "stopped"}
	}
	m.mu.Unlock()

	m.invalidatePortCache()
	m.emitChange(normWs)
	return view, nil
}

func (m *Manager) RestartService(ctx context.Context, workspacePath, serviceID string) (model.ServiceView, error) {
	if _, err := m.StopService(ctx, workspacePath, serviceID); err != nil {
		return model.ServiceView{}, err
	}
	return m.StartService(ctx, workspacePath, serviceID, model.StartServiceOptions{})
}

func (m *Manager) StartAllServices(ctx context.Context, workspacePath string) ([]model.ServiceView, error) {
	normWs := normalizeWorkspacePath(workspacePath)
	project := m.getProject(normWs)
	if project == nil {
		return []model.ServiceView{}, nil
	}
	results := make([]model.ServiceView, 0, len(project.Services))
	for _, spec := range project.Services {
		v, err := m.StartService(ctx, normWs, spec.ID, model.StartServiceOptions{})
		if err != nil {
			return results, err
		}
		results = append(results, v)
	}
	return results, nil
}

func (m *Manager) StopAllServices(ctx context.Context, workspacePath string) ([]model.ServiceView, error) {
	normWs := normalizeWorkspacePath(workspacePath)
	project := m.getProject(normWs)
	idSet := make(map[string]bool)
	ids := make([]string, 0)
	if project != nil {
		for _, spec := range project.Services {
			if !idSet[spec.ID] {
				idSet[spec.ID] = true
				ids = append(ids, spec.ID)
			}
		}
	}
	m.mu.Lock()
	for _, st := range m.serviceStates {
		if isPathEqual(st.workspacePath, normWs) && (st.status == "running" || st.status == "starting") {
			if !idSet[st.serviceID] {
				idSet[st.serviceID] = true
				ids = append(ids, st.serviceID)
			}
		}
	}
	m.mu.Unlock()

	results := make([]model.ServiceView, 0, len(ids))
	for _, id := range ids {
		v, err := m.StopService(ctx, normWs, id)
		if err != nil {
			return results, err
		}
		results = append(results, v)
	}
	return results, nil
}

func formatDuration(ms int64) string {
	if ms < 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	totalSec := float64(ms) / 1000.0
	if totalSec < 60 {
		return fmt.Sprintf("%.1fs", totalSec)
	}
	mins := int(math.Floor(totalSec / 60.0))
	secs := int(math.Round(math.Mod(totalSec, 60.0)))
	return fmt.Sprintf("%dm %ds", mins, secs)
}

func (m *Manager) RunDelivery(ctx context.Context, workspacePath, deliveryID string) (model.DeliveryView, error) {
	normWs := normalizeWorkspacePath(workspacePath)
	project := m.getProject(normWs)
	if project == nil {
		return model.DeliveryView{}, fmt.Errorf("Project is not registered: %s", normWs)
	}
	var spec *model.DeliverySpec
	for i := range project.Deliveries {
		if project.Deliveries[i].ID == deliveryID {
			d := project.Deliveries[i]
			spec = &d
			break
		}
	}
	if spec == nil {
		return model.DeliveryView{}, fmt.Errorf("Delivery not found: %s", deliveryID)
	}

	buf := m.getBuffer(normWs, deliveryID)
	buf.Clear()

	startedAt := time.Now()
	startedAtMs := startedAt.UnixMilli()

	m.mu.Lock()
	st := m.getOrCreateDeliveryStateLocked(normWs, deliveryID)
	st.status = "building"
	st.durationMs = nil
	st.durationText = nil
	st.finishedAt = nil
	st.artifact = nil
	st.artifacts = []model.ArtifactInfo{}
	st.errorSummary = nil
	st.exitCode = nil
	m.mu.Unlock()
	m.emitChange(normWs)

	cwd := resolveAbsCwd(normWs, spec.Cwd)
	env := m.loadEnvSlice(ctx, normWs, cwd, spec.Env)

	writer := &outputWriter{
		onChunk: func(chunk string) {
			buf.Append(chunk)
		},
	}

	cmd := buildShellCmd(spec.Command, cwd, env)
	cmd.Stdout = writer
	cmd.Stderr = writer

	exitCode := 0
	if err := cmd.Start(); err != nil {
		buf.Append("\n" + err.Error() + "\n")
		exitCode = -1
	} else {
		waitDone := make(chan error, 1)
		go func() {
			waitDone <- cmd.Wait()
		}()
		select {
		case waitErr := <-waitDone:
			if cmd.ProcessState != nil {
				exitCode = cmd.ProcessState.ExitCode()
			} else if waitErr != nil {
				var exitErr *exec.ExitError
				if errors.As(waitErr, &exitErr) {
					exitCode = exitErr.ExitCode()
				} else {
					exitCode = -1
				}
			}
		case <-ctx.Done():
			if cmd.Process != nil {
				if m.portProbe != nil {
					m.portProbe.TerminatePID(context.Background(), cmd.Process.Pid, defaultTerminateGraceMs)
				} else {
					_ = cmd.Process.Kill()
				}
			}
			<-waitDone
			exitCode = -1
		}
	}

	durationMs := time.Since(startedAt).Milliseconds()
	durationText := formatDuration(durationMs)
	finishedAt := time.Now().UTC().Format(time.RFC3339Nano)

	m.mu.Lock()
	st = m.getOrCreateDeliveryStateLocked(normWs, deliveryID)
	st.durationMs = int64Ptr(durationMs)
	if durationText != "" {
		st.durationText = strPtr(durationText)
	}
	st.finishedAt = strPtr(finishedAt)
	st.exitCode = intPtr(exitCode)
	if exitCode != 0 {
		st.status = "error"
		st.errorSummary = strPtr("打包失败")
		view := buildDeliveryViewLocked(*spec, st)
		m.mu.Unlock()
		m.emitChange(normWs)
		return view, nil
	}
	m.mu.Unlock()

	if m.artifactVerifier == nil {
		m.mu.Lock()
		st = m.getOrCreateDeliveryStateLocked(normWs, deliveryID)
		st.status = "error"
		st.errorSummary = strPtr("未产出新文件")
		view := buildDeliveryViewLocked(*spec, st)
		m.mu.Unlock()
		m.emitChange(normWs)
		return view, nil
	}

	verification := m.artifactVerifier.VerifyDeliveryArtifacts(ctx, model.VerifyArtifactsOptions{
		WorkspacePath: normWs,
		Cwd:           cwd,
		Patterns:      cloneStringSlice(spec.ArtifactPatterns),
		StartedAtMs:   startedAtMs,
	})
	verification.EnsureNonNil()

	if !verification.OK {
		errSummary := verification.ErrorSummary
		if errSummary == "" {
			errSummary = "未产出新文件"
		}
		m.mu.Lock()
		st = m.getOrCreateDeliveryStateLocked(normWs, deliveryID)
		st.status = "error"
		st.errorSummary = strPtr(errSummary)
		view := buildDeliveryViewLocked(*spec, st)
		m.mu.Unlock()
		m.emitChange(normWs)
		return view, nil
	}

	m.mu.Lock()
	st = m.getOrCreateDeliveryStateLocked(normWs, deliveryID)
	st.status = "delivered"
	st.artifact = cloneArtifactPtr(verification.Primary)
	artifactsCopy := make([]model.ArtifactInfo, len(verification.Artifacts))
	copy(artifactsCopy, verification.Artifacts)
	st.artifacts = artifactsCopy
	st.errorSummary = nil
	view := buildDeliveryViewLocked(*spec, st)
	m.mu.Unlock()
	m.emitChange(normWs)

	if spec.NotifyOnFinish != nil && *spec.NotifyOnFinish && verification.Primary != nil {
		notifyMacOS(
			project.DisplayName+" · 交付完成",
			fmt.Sprintf("%s: %s (%s)", spec.Name, verification.Primary.Name, verification.Primary.SizeFormatted),
		)
	}

	return view, nil
}

func (m *Manager) RunDeliveryAction(ctx context.Context, workspacePath, deliveryID string, opts model.DeliveryActionOptions) (model.DeliveryActionResult, error) {
	normWs := normalizeWorkspacePath(workspacePath)
	project := m.getProject(normWs)
	var spec *model.DeliverySpec
	if project != nil {
		for i := range project.Deliveries {
			if project.Deliveries[i].ID == deliveryID {
				d := project.Deliveries[i]
				spec = &d
				break
			}
		}
	}

	m.mu.Lock()
	st := m.getOrCreateDeliveryStateLocked(normWs, deliveryID)
	artifactPath := ""
	if st.artifact != nil {
		artifactPath = st.artifact.Path
	}
	m.mu.Unlock()

	resolvedKind := opts.Kind
	target := ""
	command := ""
	if opts.PostActionID != "" && spec != nil && len(spec.PostActions) > 0 {
		found := false
		for _, act := range spec.PostActions {
			if act.ID == opts.PostActionID {
				resolvedKind = act.Kind
				target = act.Target
				command = act.Command
				found = true
				break
			}
		}
		if !found {
			return model.DeliveryActionResult{
				OK:    false,
				Error: "Post action not found: " + opts.PostActionID,
			}, nil
		}
	}
	if artifactPath == "" {
		artifactPath = target
	}
	if m.artifactVerifier == nil {
		return model.DeliveryActionResult{OK: false, Error: "Artifact verifier not configured"}, nil
	}
	res := m.artifactVerifier.ExecuteDeliveryAction(ctx, model.ExecuteDeliveryActionOptions{
		Kind:          resolvedKind,
		ArtifactPath:  artifactPath,
		Target:        target,
		Command:       command,
		WorkspacePath: normWs,
	}, m.staticPreview)
	return res, nil
}

func (m *Manager) GetTailOutput(workspacePath, itemID string) string {
	return m.getBuffer(workspacePath, itemID).Read()
}

func (m *Manager) GetTailLines(workspacePath, itemID string, maxLines int) string {
	if maxLines <= 0 {
		maxLines = defaultTailLines
	}
	return tailLines(m.getBuffer(workspacePath, itemID).Read(), maxLines)
}

func matchesItemPrefList(prefList []string, spec model.ServiceSpec) bool {
	if len(prefList) == 0 {
		return false
	}
	scopedKey := makeItemPrefKey(spec.Repo, spec.ID)
	return sliceContains(prefList, scopedKey) || sliceContains(prefList, spec.ID)
}

func (m *Manager) attachTailIfNeeded(normWs string, view model.ServiceView) model.ServiceView {
	if view.Status == "error" || view.Status == "conflict" {
		view.TailOutput = m.GetTailLines(normWs, view.ID, defaultTailLines)
	}
	return view
}

func (m *Manager) ControlScope(ctx context.Context, workspacePath string, opts model.ControlScopeOptions) (model.ScopeResult, error) {
	action := opts.Action
	respectAutoStart := true
	if opts.RespectAutoStart != nil {
		respectAutoStart = *opts.RespectAutoStart
	}

	if action == "stop_all_global" {
		type activeEntry struct {
			workspacePath string
			serviceID     string
		}
		m.mu.Lock()
		active := make([]activeEntry, 0)
		for _, st := range m.serviceStates {
			if st.status == "running" || st.status == "starting" {
				active = append(active, activeEntry{workspacePath: st.workspacePath, serviceID: st.serviceID})
			}
		}
		m.mu.Unlock()

		affected := make([]model.ServiceView, 0, len(active))
		for _, entry := range active {
			v, err := m.StopService(ctx, entry.workspacePath, entry.serviceID)
			if err != nil {
				return model.ScopeResult{}, err
			}
			affected = append(affected, m.attachTailIfNeeded(entry.workspacePath, v))
		}
		res := model.ScopeResult{
			OK:           true,
			Action:       action,
			Affected:     affected,
			StoppedCount: len(affected),
		}
		res.EnsureNonNil()
		return res, nil
	}

	normWs := normalizeWorkspacePath(workspacePath)
	project := m.getProject(normWs)
	if project == nil {
		return model.ScopeResult{}, fmt.Errorf("Project is not registered: %s", normWs)
	}

	uiPrefs := m.getPrefs(normWs, project)
	hiddenRepoSet := make(map[string]bool, len(uiPrefs.HiddenRepos))
	for _, r := range uiPrefs.HiddenRepos {
		hiddenRepoSet[r] = true
	}
	targetRepoSet := make(map[string]bool, len(opts.RepoIDs))
	for _, r := range opts.RepoIDs {
		targetRepoSet[r] = true
	}

	affected := []model.ServiceView{}
	skippedCount := 0
	stoppedCount := 0

	switch action {
	case "start_visible":
		for _, spec := range project.Services {
			if spec.Repo != "" && hiddenRepoSet[spec.Repo] {
				continue
			}
			if matchesItemPrefList(uiPrefs.HiddenItems, spec) {
				continue
			}
			if respectAutoStart && matchesItemPrefList(uiPrefs.StartupExcludedItems, spec) {
				skippedCount++
				continue
			}
			v, err := m.StartService(ctx, normWs, spec.ID, model.StartServiceOptions{ForceReleasePort: opts.ForceReleasePort})
			if err != nil {
				return model.ScopeResult{}, err
			}
			affected = append(affected, m.attachTailIfNeeded(normWs, v))
		}
	case "stop_visible":
		for _, spec := range project.Services {
			if spec.Repo != "" && hiddenRepoSet[spec.Repo] {
				continue
			}
			m.mu.Lock()
			status := m.getOrCreateServiceStateLocked(normWs, spec.ID).status
			m.mu.Unlock()
			if status == "running" || status == "starting" {
				v, err := m.StopService(ctx, normWs, spec.ID)
				if err != nil {
					return model.ScopeResult{}, err
				}
				affected = append(affected, v)
				stoppedCount++
			}
		}
	case "stop_hidden":
		for _, spec := range project.Services {
			isHidden := (spec.Repo != "" && hiddenRepoSet[spec.Repo]) || matchesItemPrefList(uiPrefs.HiddenItems, spec)
			if !isHidden {
				continue
			}
			m.mu.Lock()
			status := m.getOrCreateServiceStateLocked(normWs, spec.ID).status
			m.mu.Unlock()
			if status == "running" || status == "starting" {
				v, err := m.StopService(ctx, normWs, spec.ID)
				if err != nil {
					return model.ScopeResult{}, err
				}
				affected = append(affected, v)
				stoppedCount++
			}
		}
	case "start_repos":
		for _, spec := range project.Services {
			if spec.Repo == "" || !targetRepoSet[spec.Repo] {
				continue
			}
			if respectAutoStart && matchesItemPrefList(uiPrefs.StartupExcludedItems, spec) {
				skippedCount++
				continue
			}
			v, err := m.StartService(ctx, normWs, spec.ID, model.StartServiceOptions{ForceReleasePort: opts.ForceReleasePort})
			if err != nil {
				return model.ScopeResult{}, err
			}
			affected = append(affected, m.attachTailIfNeeded(normWs, v))
		}
	case "stop_repos":
		for _, spec := range project.Services {
			if spec.Repo == "" || !targetRepoSet[spec.Repo] {
				continue
			}
			m.mu.Lock()
			status := m.getOrCreateServiceStateLocked(normWs, spec.ID).status
			m.mu.Unlock()
			if status == "running" || status == "starting" {
				v, err := m.StopService(ctx, normWs, spec.ID)
				if err != nil {
					return model.ScopeResult{}, err
				}
				affected = append(affected, v)
				stoppedCount++
			}
		}
	case "restart_repos":
		for _, spec := range project.Services {
			if spec.Repo == "" || !targetRepoSet[spec.Repo] {
				continue
			}
			if respectAutoStart && matchesItemPrefList(uiPrefs.StartupExcludedItems, spec) {
				skippedCount++
				continue
			}
			m.mu.Lock()
			status := m.getOrCreateServiceStateLocked(normWs, spec.ID).status
			m.mu.Unlock()
			if status == "running" || status == "starting" {
				if _, err := m.StopService(ctx, normWs, spec.ID); err != nil {
					return model.ScopeResult{}, err
				}
				stoppedCount++
			}
			v, err := m.StartService(ctx, normWs, spec.ID, model.StartServiceOptions{ForceReleasePort: opts.ForceReleasePort})
			if err != nil {
				return model.ScopeResult{}, err
			}
			affected = append(affected, m.attachTailIfNeeded(normWs, v))
		}
	default:
		return model.ScopeResult{}, fmt.Errorf("Unsupported controlScope action: %s", action)
	}

	res := model.ScopeResult{
		OK:           true,
		Action:       action,
		Affected:     affected,
		SkippedCount: skippedCount,
		StoppedCount: stoppedCount,
	}
	res.EnsureNonNil()
	return res, nil
}

func (m *Manager) GetRuntimeSnapshot(workspacePath, itemID string) *model.RuntimeSnapshot {
	key := keyFor(workspacePath, itemID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if svc, ok := m.serviceStates[key]; ok {
		return &model.RuntimeSnapshot{
			Kind:            "service",
			Status:          svc.status,
			ActivePort:      cloneIntPtr(svc.activePort),
			ActiveURL:       cloneStrPtr(svc.activeURL),
			DriftedFromPort: cloneIntPtr(svc.driftedFromPort),
			External:        svc.external,
			ExternalPID:     cloneIntPtr(svc.externalPID),
			ConflictKind:    cloneStrPtr(svc.conflictKind),
			ConflictOwner:   cloneStrPtr(svc.conflictOwner),
			ErrorSummary:    cloneStrPtr(svc.errorSummary),
			ExitCode:        cloneIntPtr(svc.exitCode),
		}
	}
	if del, ok := m.deliveryStates[key]; ok {
		return &model.RuntimeSnapshot{
			Kind:         "delivery",
			Status:       del.status,
			DurationMs:   cloneInt64Ptr(del.durationMs),
			DurationText: cloneStrPtr(del.durationText),
			FinishedAt:   cloneStrPtr(del.finishedAt),
			Artifact:     cloneArtifactPtr(del.artifact),
			ErrorSummary: cloneStrPtr(del.errorSummary),
			ExitCode:     cloneIntPtr(del.exitCode),
		}
	}
	return nil
}

func (m *Manager) BuildMultiRootEntries(workspacePaths []string) ([]string, []model.MultiRootEntry, map[string]int) {
	wsList := normalizeWorkspacePaths(workspacePaths)
	basenameCounts := make(map[string]int, len(wsList))
	for _, rootPath := range wsList {
		base := pathBaseName(rootPath)
		key := base
		if isWindows {
			key = strings.ToLower(base)
		}
		basenameCounts[key]++
	}

	usedIDs := make(map[string]bool, len(wsList))
	entries := make([]model.MultiRootEntry, 0, len(wsList))
	for _, rootPath := range wsList {
		base := pathBaseName(rootPath)
		baseKey := base
		if isWindows {
			baseKey = strings.ToLower(base)
		}
		repoID := base
		if basenameCounts[baseKey] > 1 {
			repoID = base + "-" + computeProjectID(rootPath)[:4]
		}
		for usedIDs[repoID] {
			repoID = base + "-" + computeProjectID(fmt.Sprintf("%s:%d", rootPath, len(usedIDs)))[:4]
		}
		usedIDs[repoID] = true

		proj := m.getProject(rootPath)
		var gitInfo model.GitInfo
		name := base
		if proj != nil {
			gitInfo = model.GitInfo{
				Branch:     cloneStrPtr(proj.GitBranch),
				IsWorktree: proj.IsWorktree,
			}
			if proj.DisplayName != "" {
				name = proj.DisplayName
			}
		} else {
			gitInfo = resolveGitInfo(rootPath)
		}

		entries = append(entries, model.MultiRootEntry{
			RepoID:        repoID,
			Name:          name,
			RootPath:      rootPath,
			WorkspacePath: rootPath,
			GitInfo:       gitInfo,
			Project:       proj,
			Registered:    proj != nil,
		})
	}

	idCounts := make(map[string]int)
	for _, entry := range entries {
		if entry.Project == nil {
			continue
		}
		for _, svc := range entry.Project.Services {
			if svc.ID != "" {
				idCounts[svc.ID]++
			}
		}
		for _, del := range entry.Project.Deliveries {
			if del.ID != "" {
				idCounts[del.ID]++
			}
		}
	}

	return wsList, entries, idCounts
}

func (m *Manager) ResolveMultiRootTarget(workspacePaths []string, itemID, repoIDHint string) *model.MultiRootTarget {
	if itemID == "" {
		return nil
	}
	_, entries, idCounts := m.BuildMultiRootEntries(workspacePaths)
	var searchList []model.MultiRootEntry
	if repoIDHint != "" {
		for _, e := range entries {
			if e.RepoID == repoIDHint {
				searchList = append(searchList, e)
			}
		}
	}
	if len(searchList) == 0 {
		searchList = entries
	}

	// Exact match on scopedId or prefixed repoId:rawId.
	for _, entry := range searchList {
		if entry.Project == nil {
			continue
		}
		for i := range entry.Project.Services {
			item := entry.Project.Services[i]
			if item.ID == "" {
				continue
			}
			scopedID := item.ID
			if idCounts[item.ID] > 1 {
				scopedID = entry.RepoID + ":" + item.ID
			}
			prefixedID := entry.RepoID + ":" + item.ID
			if itemID == scopedID || itemID == prefixedID {
				return &model.MultiRootTarget{
					RootPath:  entry.RootPath,
					RepoID:    entry.RepoID,
					RawItemID: item.ID,
					ScopedID:  scopedID,
					Kind:      "service",
					Project:   entry.Project,
					Service:   &item,
				}
			}
		}
		for i := range entry.Project.Deliveries {
			item := entry.Project.Deliveries[i]
			if item.ID == "" {
				continue
			}
			scopedID := item.ID
			if idCounts[item.ID] > 1 {
				scopedID = entry.RepoID + ":" + item.ID
			}
			prefixedID := entry.RepoID + ":" + item.ID
			if itemID == scopedID || itemID == prefixedID {
				return &model.MultiRootTarget{
					RootPath:  entry.RootPath,
					RepoID:    entry.RepoID,
					RawItemID: item.ID,
					ScopedID:  scopedID,
					Kind:      "delivery",
					Project:   entry.Project,
					Delivery:  &item,
				}
			}
		}
	}

	// Fallback: match bare id if unique or hinted.
	for _, entry := range searchList {
		if entry.Project == nil {
			continue
		}
		for i := range entry.Project.Services {
			item := entry.Project.Services[i]
			if item.ID == itemID {
				scopedID := item.ID
				if idCounts[item.ID] > 1 {
					scopedID = entry.RepoID + ":" + item.ID
				}
				return &model.MultiRootTarget{
					RootPath:  entry.RootPath,
					RepoID:    entry.RepoID,
					RawItemID: item.ID,
					ScopedID:  scopedID,
					Kind:      "service",
					Project:   entry.Project,
					Service:   &item,
				}
			}
		}
		for i := range entry.Project.Deliveries {
			item := entry.Project.Deliveries[i]
			if item.ID == itemID {
				scopedID := item.ID
				if idCounts[item.ID] > 1 {
					scopedID = entry.RepoID + ":" + item.ID
				}
				return &model.MultiRootTarget{
					RootPath:  entry.RootPath,
					RepoID:    entry.RepoID,
					RawItemID: item.ID,
					ScopedID:  scopedID,
					Kind:      "delivery",
					Project:   entry.Project,
					Delivery:  &item,
				}
			}
		}
	}
	return nil
}

func (m *Manager) GetMultiRootProjectView(ctx context.Context, workspacePaths []string) (model.ProjectView, error) {
	wsList, entries, idCounts := m.BuildMultiRootEntries(workspacePaths)
	if len(wsList) == 0 {
		view := model.ProjectView{
			Registered:     false,
			WorkspacePath:  "",
			WorkspacePaths: []string{},
			DisplayName:    "AGY Runner",
			Repos:          []model.RepoSpec{},
			UiPrefs:        m.getPrefs("", nil),
			Services:       []model.ServiceView{},
			Deliveries:     []model.DeliveryView{},
			OtherRunning:   []model.RunningService{},
		}
		view.EnsureNonNil()
		return view, nil
	}
	if len(wsList) == 1 {
		return m.GetProjectView(ctx, wsList[0])
	}

	// Single snapshot across ALL roots and ALL services.
	snap := m.fetchSnapshot(ctx, false)
	otherRunning := m.GetGlobalRunning(wsList)

	repos := make([]model.RepoSpec, 0, len(entries))
	services := []model.ServiceView{}
	deliveries := []model.DeliveryView{}
	prefServices := []model.ServiceSpec{}
	prefDeliveries := []model.DeliverySpec{}
	anyRegistered := false

	for _, entry := range entries {
		if entry.Project == nil {
			repos = append(repos, model.RepoSpec{
				ID:            entry.RepoID,
				Name:          entry.Name,
				Path:          entry.RootPath,
				WorkspacePath: entry.RootPath,
				Branch:        cloneStrPtr(entry.GitInfo.Branch),
				IsWorktree:    entry.GitInfo.IsWorktree,
				Unregistered:  true,
			})
			continue
		}

		anyRegistered = true
		repoName := entry.Project.DisplayName
		if repoName == "" {
			repoName = entry.Name
		}
		branch := cloneStrPtr(entry.Project.GitBranch)
		if branch == nil {
			branch = cloneStrPtr(entry.GitInfo.Branch)
		}
		repos = append(repos, model.RepoSpec{
			ID:            entry.RepoID,
			Name:          repoName,
			Path:          entry.RootPath,
			WorkspacePath: entry.RootPath,
			Branch:        branch,
			IsWorktree:    entry.Project.IsWorktree,
		})

		for _, spec := range entry.Project.Services {
			svcView := m.reconcileServiceWithSnapshot(ctx, entry.RootPath, spec, snap)
			scopedID := svcView.ID
			if idCounts[svcView.ID] > 1 {
				scopedID = entry.RepoID + ":" + svcView.ID
			}
			rawID := svcView.ID
			svcView.ID = scopedID
			svcView.RawID = rawID
			svcView.Repo = strPtr(entry.RepoID)
			svcView.WorkspacePath = entry.RootPath
			services = append(services, svcView)

			prefSpec := spec
			prefSpec.ID = scopedID
			prefSpec.Repo = entry.RepoID
			prefServices = append(prefServices, prefSpec)
		}

		m.mu.Lock()
		for _, spec := range entry.Project.Deliveries {
			st := m.getOrCreateDeliveryStateLocked(entry.RootPath, spec.ID)
			delView := buildDeliveryViewLocked(spec, st)
			scopedID := delView.ID
			if idCounts[delView.ID] > 1 {
				scopedID = entry.RepoID + ":" + delView.ID
			}
			rawID := delView.ID
			delView.ID = scopedID
			delView.RawID = rawID
			delView.Repo = strPtr(entry.RepoID)
			delView.WorkspacePath = entry.RootPath
			deliveries = append(deliveries, delView)

			prefSpec := spec
			prefSpec.ID = scopedID
			prefSpec.Repo = entry.RepoID
			prefDeliveries = append(prefDeliveries, prefSpec)
		}
		m.mu.Unlock()
	}

	multiProjectID := computeMultiRootProjectID(wsList)
	uiPrefs := m.getPrefsByProjectID(multiProjectID, &model.Project{
		Repos:      repos,
		Services:   prefServices,
		Deliveries: prefDeliveries,
	})

	displayName := strings.TrimSpace(os.Getenv("ANTIGRAVITY_PROJECT_NAME"))
	if displayName == "" {
		switch {
		case len(repos) > 1:
			displayName = fmt.Sprintf("%s +%d", repos[0].Name, len(repos)-1)
		case len(repos) == 1:
			displayName = repos[0].Name
		default:
			displayName = "AGY Runner"
		}
	}

	view := model.ProjectView{
		Registered:     anyRegistered,
		WorkspacePath:  wsList[0],
		WorkspacePaths: wsList,
		MultiRoot:      true,
		DisplayName:    displayName,
		Repos:          repos,
		UiPrefs:        uiPrefs,
		Services:       services,
		Deliveries:     deliveries,
		OtherRunning:   otherRunning,
	}
	view.EnsureNonNil()
	return view, nil
}

func matchesMultiRootPref(prefList []string, repoID, rawID, scopedID string, isUnique bool) bool {
	if len(prefList) == 0 {
		return false
	}
	repoKey := makeItemPrefKey(repoID, rawID)
	if sliceContains(prefList, repoKey) || sliceContains(prefList, scopedID) {
		return true
	}
	return isUnique && sliceContains(prefList, rawID)
}

func (m *Manager) ControlMultiRootScope(ctx context.Context, workspacePaths []string, opts model.ControlScopeOptions) (model.ScopeResult, error) {
	action := opts.Action
	respectAutoStart := true
	if opts.RespectAutoStart != nil {
		respectAutoStart = *opts.RespectAutoStart
	}

	if action == "stop_all_global" {
		return m.ControlScope(ctx, "", model.ControlScopeOptions{Action: "stop_all_global"})
	}

	wsList, entries, idCounts := m.BuildMultiRootEntries(workspacePaths)

	type multiService struct {
		spec     model.ServiceSpec
		scopedID string
		rawID    string
		repoID   string
		rootPath string
	}

	repos := make([]model.RepoSpec, 0, len(entries))
	services := make([]multiService, 0)
	prefServices := make([]model.ServiceSpec, 0)
	for _, entry := range entries {
		repos = append(repos, model.RepoSpec{ID: entry.RepoID, Name: entry.Name})
		if entry.Project == nil {
			continue
		}
		for _, spec := range entry.Project.Services {
			scopedID := spec.ID
			if idCounts[spec.ID] > 1 {
				scopedID = entry.RepoID + ":" + spec.ID
			}
			services = append(services, multiService{
				spec:     spec,
				scopedID: scopedID,
				rawID:    spec.ID,
				repoID:   entry.RepoID,
				rootPath: entry.RootPath,
			})
			ps := spec
			ps.ID = scopedID
			ps.Repo = entry.RepoID
			prefServices = append(prefServices, ps)
		}
	}

	uiPrefs := m.getPrefsByProjectID(computeMultiRootProjectID(wsList), &model.Project{
		Repos:      repos,
		Services:   prefServices,
		Deliveries: []model.DeliverySpec{},
	})

	hiddenRepoSet := make(map[string]bool, len(uiPrefs.HiddenRepos))
	for _, r := range uiPrefs.HiddenRepos {
		hiddenRepoSet[r] = true
	}
	targetRepoSet := make(map[string]bool, len(opts.RepoIDs))
	for _, r := range opts.RepoIDs {
		targetRepoSet[r] = true
	}

	decorate := func(svc multiService, rawView model.ServiceView) model.ServiceView {
		v := m.attachTailIfNeeded(svc.rootPath, rawView)
		v.ID = svc.scopedID
		v.RawID = svc.rawID
		v.Repo = strPtr(svc.repoID)
		v.WorkspacePath = svc.rootPath
		return v
	}

	affected := []model.ServiceView{}
	skippedCount := 0
	stoppedCount := 0

	for _, svc := range services {
		isUnique := idCounts[svc.rawID] <= 1
		isRepoHidden := hiddenRepoSet[svc.repoID]
		isHiddenItem := matchesMultiRootPref(uiPrefs.HiddenItems, svc.repoID, svc.rawID, svc.scopedID, isUnique)
		isExcluded := matchesMultiRootPref(uiPrefs.StartupExcludedItems, svc.repoID, svc.rawID, svc.scopedID, isUnique)

		m.mu.Lock()
		status := m.getOrCreateServiceStateLocked(svc.rootPath, svc.rawID).status
		m.mu.Unlock()

		switch action {
		case "start_visible":
			if isRepoHidden || isHiddenItem {
				continue
			}
			if respectAutoStart && isExcluded {
				skippedCount++
				continue
			}
			v, err := m.StartService(ctx, svc.rootPath, svc.rawID, model.StartServiceOptions{ForceReleasePort: opts.ForceReleasePort})
			if err != nil {
				return model.ScopeResult{}, err
			}
			affected = append(affected, decorate(svc, v))
		case "stop_visible":
			if isRepoHidden {
				continue
			}
			if status == "running" || status == "starting" {
				v, err := m.StopService(ctx, svc.rootPath, svc.rawID)
				if err != nil {
					return model.ScopeResult{}, err
				}
				affected = append(affected, decorate(svc, v))
				stoppedCount++
			}
		case "stop_hidden":
			if !isRepoHidden && !isHiddenItem {
				continue
			}
			if status == "running" || status == "starting" {
				v, err := m.StopService(ctx, svc.rootPath, svc.rawID)
				if err != nil {
					return model.ScopeResult{}, err
				}
				affected = append(affected, decorate(svc, v))
				stoppedCount++
			}
		case "start_repos":
			if !targetRepoSet[svc.repoID] {
				continue
			}
			if respectAutoStart && isExcluded {
				skippedCount++
				continue
			}
			v, err := m.StartService(ctx, svc.rootPath, svc.rawID, model.StartServiceOptions{ForceReleasePort: opts.ForceReleasePort})
			if err != nil {
				return model.ScopeResult{}, err
			}
			affected = append(affected, decorate(svc, v))
		case "stop_repos":
			if !targetRepoSet[svc.repoID] {
				continue
			}
			if status == "running" || status == "starting" {
				v, err := m.StopService(ctx, svc.rootPath, svc.rawID)
				if err != nil {
					return model.ScopeResult{}, err
				}
				affected = append(affected, decorate(svc, v))
				stoppedCount++
			}
		case "restart_repos":
			if !targetRepoSet[svc.repoID] {
				continue
			}
			if respectAutoStart && isExcluded {
				skippedCount++
				continue
			}
			if status == "running" || status == "starting" {
				if _, err := m.StopService(ctx, svc.rootPath, svc.rawID); err != nil {
					return model.ScopeResult{}, err
				}
				stoppedCount++
			}
			v, err := m.StartService(ctx, svc.rootPath, svc.rawID, model.StartServiceOptions{ForceReleasePort: opts.ForceReleasePort})
			if err != nil {
				return model.ScopeResult{}, err
			}
			affected = append(affected, decorate(svc, v))
		case "start_all":
			v, err := m.StartService(ctx, svc.rootPath, svc.rawID, model.StartServiceOptions{ForceReleasePort: opts.ForceReleasePort})
			if err != nil {
				return model.ScopeResult{}, err
			}
			affected = append(affected, decorate(svc, v))
		case "stop_all":
			if status == "running" || status == "starting" {
				v, err := m.StopService(ctx, svc.rootPath, svc.rawID)
				if err != nil {
					return model.ScopeResult{}, err
				}
				affected = append(affected, decorate(svc, v))
				stoppedCount++
			}
		default:
			return model.ScopeResult{}, fmt.Errorf("Unsupported controlScope action: %s", action)
		}
	}

	res := model.ScopeResult{
		OK:           true,
		Action:       action,
		Affected:     affected,
		SkippedCount: skippedCount,
		StoppedCount: stoppedCount,
	}
	res.EnsureNonNil()
	return res, nil
}

func (m *Manager) StopAllGlobal(ctx context.Context, excludeWorkspacePaths []string) (int, error) {
	running := m.GetGlobalRunning(excludeWorkspacePaths)
	for _, item := range running {
		if _, err := m.StopService(ctx, item.WorkspacePath, item.ServiceID); err != nil {
			return 0, err
		}
	}
	return len(running), nil
}

func (m *Manager) Dispose(ctx context.Context) error {
	type killTarget struct {
		st  *serviceState
		pid int
		cmd *exec.Cmd
	}

	m.mu.Lock()
	targets := make([]killTarget, 0)
	for _, st := range m.serviceStates {
		if (st.cmd != nil || st.pid > 0) && !st.external {
			st.intentionalStop = true
			st.runToken++
			pid := st.pid
			if st.cmd != nil && st.cmd.Process != nil {
				pid = st.cmd.Process.Pid
			}
			targets = append(targets, killTarget{st: st, pid: pid, cmd: st.cmd})
			st.cmd = nil
			st.pid = 0
			st.status = "stopped"
		}
	}
	m.mu.Unlock()

	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		go func(t killTarget) {
			defer wg.Done()
			if m.portProbe != nil && t.pid > 0 {
				m.portProbe.TerminatePID(ctx, t.pid, disposeTerminateGraceMs)
			} else if t.cmd != nil && t.cmd.Process != nil {
				_ = t.cmd.Process.Kill()
			}
		}(t)
	}
	wg.Wait()

	if m.staticPreview != nil {
		return m.staticPreview.CloseAll()
	}
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
