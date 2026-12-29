package model

import "context"

// RegistryStore persists and resolves project registrations (workspace config,
// local cache, multi-repo auto-discovery, and git worktree inheritance).
type RegistryStore interface {
	DataDir() string
	GetProject(workspacePath string) *Project
	RegisterProject(workspacePath, displayName string, repos []RepoSpec, services []ServiceSpec, deliveries []DeliverySpec) (*Project, error)
	UpsertService(workspacePath string, spec ServiceSpec) (*Project, error)
	UpsertDelivery(workspacePath string, spec DeliverySpec) (*Project, error)
	RemoveItem(workspacePath, itemID string) (*Project, error)
	ListProjects() []ProjectRecord
}

// UiPrefsStore persists per-project UI visibility and filter preferences.
type UiPrefsStore interface {
	DataDir() string
	GetPrefs(workspacePath string, project *Project) UiPrefs
	GetPrefsByProjectID(projectID string, project *Project) UiPrefs
	UpdatePrefs(workspacePath string, patch UiPrefsPatch, project *Project) (UiPrefs, error)
	UpdatePrefsByProjectID(projectID string, patch UiPrefsPatch, project *Project) (UiPrefs, error)
}

// PortProber handles native TCP listener snapshots, process CWD/owner attribution,
// URL extraction, readiness probes, and process termination.
type PortProber interface {
	Snapshot(ctx context.Context, forceFresh bool) (*PortSnapshot, error)
	InspectPortOwner(ctx context.Context, port int, workspacePath string, forceFresh bool) (PortOwnerInfo, error)
	ExtractURLsFromText(text string) []ExtractedURL
	ProbePortReady(ctx context.Context, opts ProbeOptions) bool
	TerminatePID(ctx context.Context, pid int, graceMs int) bool
	TerminatePortOwner(ctx context.Context, port int, graceMs int) bool
}

// EnvLoader constructs merged execution environments for services and deliveries.
type EnvLoader interface {
	ParseDotEnv(content string) map[string]string
	LoadExecutionEnv(ctx context.Context, opts LoadEnvOptions) (map[string]string, error)
}

// ArtifactVerifier validates build deliverables and executes post-build actions.
type ArtifactVerifier interface {
	VerifyDeliveryArtifacts(ctx context.Context, opts VerifyArtifactsOptions) VerifyArtifactsResult
	ExecuteDeliveryAction(ctx context.Context, opts ExecuteDeliveryActionOptions, previewer StaticPreviewer) DeliveryActionResult
}

// StaticPreviewer manages loopback HTTP static file servers for delivery previews.
type StaticPreviewer interface {
	EnsurePreviewServer(rootDir string) (PreviewInfo, error)
	ListPreviews() []PreviewInfo
	CloseAll() error
}

// ProcessManager coordinates service/delivery execution, live port reconciliation,
// log tail buffers, and multi-root workspace aggregation.
type ProcessManager interface {
	GetProjectView(ctx context.Context, workspacePath string) (ProjectView, error)
	GetMultiRootProjectView(ctx context.Context, workspacePaths []string) (ProjectView, error)
	BuildMultiRootEntries(workspacePaths []string) ([]string, []MultiRootEntry, map[string]int)
	ResolveMultiRootTarget(workspacePaths []string, itemID, repoIDHint string) *MultiRootTarget
	ControlScope(ctx context.Context, workspacePath string, opts ControlScopeOptions) (ScopeResult, error)
	ControlMultiRootScope(ctx context.Context, workspacePaths []string, opts ControlScopeOptions) (ScopeResult, error)
	StartService(ctx context.Context, workspacePath, serviceID string, opts StartServiceOptions) (ServiceView, error)
	StopService(ctx context.Context, workspacePath, serviceID string) (ServiceView, error)
	RestartService(ctx context.Context, workspacePath, serviceID string) (ServiceView, error)
	StartAllServices(ctx context.Context, workspacePath string) ([]ServiceView, error)
	StopAllServices(ctx context.Context, workspacePath string) ([]ServiceView, error)
	RunDelivery(ctx context.Context, workspacePath, deliveryID string) (DeliveryView, error)
	RunDeliveryAction(ctx context.Context, workspacePath, deliveryID string, opts DeliveryActionOptions) (DeliveryActionResult, error)
	GetTailOutput(workspacePath, itemID string) string
	GetTailLines(workspacePath, itemID string, maxLines int) string
	GetRuntimeSnapshot(workspacePath, itemID string) *RuntimeSnapshot
	GetGlobalRunning(excludeWorkspacePaths []string) []RunningService
	StopAllGlobal(ctx context.Context, excludeWorkspacePaths []string) (int, error)
	Dispose(ctx context.Context) error
}

// DemoController manages interactive in-memory demo scenarios.
type DemoController interface {
	ListScenarios() []DemoScenarioInfo
	GetScenarioID() string
	SelectScenario(scenarioID string) ProjectView
	Reset(scenarioID string) ProjectView
	GetProjectView(scenarioID string) ProjectView
	UpdateUiPrefs(patch UiPrefsPatch, scenarioID string) ProjectView
	UpdateItem(opts DemoUpdateItemOptions) DemoActionResult
	PerformServiceAction(opts DemoServiceActionOptions) DemoActionResult
	PerformDeliveryAction(opts DemoDeliveryActionOptions) DemoActionResult
	PerformGlobalAction(opts DemoGlobalActionOptions) DemoActionResult
	SimulateRegister(scenarioID string) ProjectView
	SimulateAIFix(itemID, kind, scenarioID string) ProjectView
	GetTailOutput(itemID string) string
	BuildHandoff(opts DemoBuildHandoffOptions) (title string, prompt string)
	Dispose()
}
