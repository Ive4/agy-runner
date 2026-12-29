package model

import (
	"encoding/json"
	"strings"
)

// --- Core Specs & Registry ---

// RepoSpec represents a logical repository or subproject group in a workspace.
type RepoSpec struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Path          string  `json:"path"`
	DefaultHidden *bool   `json:"defaultHidden,omitempty"`
	WorkspacePath string  `json:"workspacePath,omitempty"`
	Branch        *string `json:"branch,omitempty"`
	IsWorktree    bool    `json:"isWorktree,omitempty"`
	Unregistered  bool    `json:"unregistered,omitempty"`
}

// ServiceSpec defines a persistent background service in a project registry.
type ServiceSpec struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Command      string            `json:"command"`
	Cwd          string            `json:"cwd,omitempty"`
	Repo         string            `json:"repo,omitempty"`
	AutoStart    *bool             `json:"autoStart,omitempty"`
	StopCommand  string            `json:"stopCommand,omitempty"`
	ExpectedPort *int              `json:"expectedPort,omitempty"`
	Protocol     string            `json:"protocol,omitempty"`
	HealthPath   string            `json:"healthPath,omitempty"`
	URLTemplate  string            `json:"urlTemplate,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	DependsOn    []string          `json:"dependsOn,omitempty"`
}

// PostActionSpec defines a follow-up action button shown after a delivery succeeds.
type PostActionSpec struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Target  string `json:"target,omitempty"`
	Command string `json:"command,omitempty"`
}

// DeliverySpec defines a build/packaging deliverable in a project registry.
type DeliverySpec struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Command          string            `json:"command"`
	Cwd              string            `json:"cwd,omitempty"`
	Repo             string            `json:"repo,omitempty"`
	ArtifactPatterns []string          `json:"artifactPatterns"`
	Env              map[string]string `json:"env,omitempty"`
	NotifyOnFinish   *bool             `json:"notifyOnFinish,omitempty"`
	PostActions      []PostActionSpec  `json:"postActions,omitempty"`
}

// EnsureNonNil ensures slice fields serialize as [] rather than null.
func (d *DeliverySpec) EnsureNonNil() {
	if d.ArtifactPatterns == nil {
		d.ArtifactPatterns = []string{}
	}
}

// PortableConfig matches the in-repo `.agents/agy-runner.json` schema.
type PortableConfig struct {
	SchemaVersion int            `json:"schemaVersion"`
	DisplayName   string         `json:"displayName"`
	Repos         []RepoSpec     `json:"repos,omitempty"`
	Services      []ServiceSpec  `json:"services"`
	Deliveries    []DeliverySpec `json:"deliveries"`
	UpdatedAt     string         `json:"updatedAt,omitempty"`
}

// EnsureNonNil ensures Services and Deliveries serialize as [] rather than null.
func (c *PortableConfig) EnsureNonNil() {
	if c.Services == nil {
		c.Services = []ServiceSpec{}
	}
	if c.Deliveries == nil {
		c.Deliveries = []DeliverySpec{}
	}
	for i := range c.Deliveries {
		c.Deliveries[i].EnsureNonNil()
	}
}

// ProjectRecord is the JSON record persisted under `<dataDir>/projects/<projectId>.json`.
type ProjectRecord struct {
	ProjectID     string         `json:"projectId"`
	WorkspacePath string         `json:"workspacePath"`
	GitCommonDir  string         `json:"gitCommonDir,omitempty"`
	DisplayName   string         `json:"displayName"`
	UpdatedAt     string         `json:"updatedAt"`
	Repos         []RepoSpec     `json:"repos,omitempty"`
	Services      []ServiceSpec  `json:"services"`
	Deliveries    []DeliverySpec `json:"deliveries"`
}

// EnsureNonNil ensures slice fields serialize as [] rather than null.
func (r *ProjectRecord) EnsureNonNil() {
	if r.Services == nil {
		r.Services = []ServiceSpec{}
	}
	if r.Deliveries == nil {
		r.Deliveries = []DeliverySpec{}
	}
	for i := range r.Deliveries {
		r.Deliveries[i].EnsureNonNil()
	}
}

// Project is the enriched project object returned by RegistryStore.
type Project struct {
	ProjectID     string         `json:"projectId"`
	WorkspacePath string         `json:"workspacePath"`
	GitCommonDir  *string        `json:"gitCommonDir"`
	DisplayName   string         `json:"displayName"`
	UpdatedAt     string         `json:"updatedAt"`
	Repos         []RepoSpec     `json:"repos,omitempty"`
	Services      []ServiceSpec  `json:"services"`
	Deliveries    []DeliverySpec `json:"deliveries"`
	GitBranch     *string        `json:"gitBranch"`
	IsWorktree    bool           `json:"isWorktree"`
	InheritedFrom *string        `json:"inheritedFrom"`
	InheritedName *string        `json:"inheritedName"`
	ConfigPath    *string        `json:"configPath"`
	ConfigSource  string         `json:"configSource"`
}

// EnsureNonNil ensures slice fields serialize as [] rather than null.
func (p *Project) EnsureNonNil() {
	if p.Services == nil {
		p.Services = []ServiceSpec{}
	}
	if p.Deliveries == nil {
		p.Deliveries = []DeliverySpec{}
	}
	for i := range p.Deliveries {
		p.Deliveries[i].EnsureNonNil()
	}
}

// GitInfo describes git repository/worktree metadata for a workspace path.
type GitInfo struct {
	GitCommonDir *string `json:"gitCommonDir"`
	Branch       *string `json:"branch"`
	IsWorktree   bool    `json:"isWorktree"`
}

// ChildGitRepo describes an immediate child directory containing a `.git` entry.
type ChildGitRepo struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Path          string  `json:"path"`
	WorkspacePath string  `json:"workspacePath"`
	Branch        *string `json:"branch"`
	IsWorktree    bool    `json:"isWorktree"`
	Registered    bool    `json:"registered,omitempty"`
}

// --- UI Preferences ---

// UiPrefs holds per-project local UI visibility and filter preferences.
type UiPrefs struct {
	SchemaVersion        int      `json:"schemaVersion"`
	UpdatedAt            *string  `json:"updatedAt"`
	CollapsedRepos       []string `json:"collapsedRepos"`
	HiddenRepos          []string `json:"hiddenRepos"`
	HiddenItems          []string `json:"hiddenItems"`
	StartupExcludedItems []string `json:"startupExcludedItems"`
	PtFilter             *string  `json:"ptFilter"`
}

// NewEmptyUiPrefs returns a UiPrefs value with all slice fields initialized to non-nil empty slices.
func NewEmptyUiPrefs() UiPrefs {
	return UiPrefs{
		SchemaVersion:        1,
		CollapsedRepos:       []string{},
		HiddenRepos:          []string{},
		HiddenItems:          []string{},
		StartupExcludedItems: []string{},
	}
}

// EnsureNonNil ensures all slice fields serialize as [] rather than null.
func (u *UiPrefs) EnsureNonNil() {
	if u.CollapsedRepos == nil {
		u.CollapsedRepos = []string{}
	}
	if u.HiddenRepos == nil {
		u.HiddenRepos = []string{}
	}
	if u.HiddenItems == nil {
		u.HiddenItems = []string{}
	}
	if u.StartupExcludedItems == nil {
		u.StartupExcludedItems = []string{}
	}
}

// UiPrefsPatch represents a partial update to UiPrefs.
// HasPtFilter distinguishes an omitted ptFilter from an explicit null reset.
type UiPrefsPatch struct {
	CollapsedRepos       []string        `json:"collapsedRepos,omitempty"`
	HiddenRepos          []string        `json:"hiddenRepos,omitempty"`
	HiddenItems          []string        `json:"hiddenItems,omitempty"`
	StartupExcludedItems []string        `json:"startupExcludedItems,omitempty"`
	PtFilter             *string         `json:"ptFilter,omitempty"`
	HasPtFilter          bool            `json:"-"`
	OnlyRepos            []string        `json:"onlyRepos,omitempty"`
	ShowRepos            []string        `json:"showRepos,omitempty"`
	HideRepos            []string        `json:"hideRepos,omitempty"`
	CollapseRepos        []string        `json:"collapseRepos,omitempty"`
	ExpandRepos          []string        `json:"expandRepos,omitempty"`
	HideItems            []string        `json:"hideItems,omitempty"`
	ShowItems            []string        `json:"showItems,omitempty"`
	SetAutoStart         map[string]bool `json:"setAutoStart,omitempty"`
	Reset                bool            `json:"reset,omitempty"`

	HasCollapsedRepos       bool `json:"-"`
	HasHiddenRepos          bool `json:"-"`
	HasHiddenItems          bool `json:"-"`
	HasStartupExcludedItems bool `json:"-"`
	HasOnlyRepos            bool `json:"-"`
	HasShowRepos            bool `json:"-"`
	HasHideRepos            bool `json:"-"`
	HasCollapseRepos        bool `json:"-"`
	HasExpandRepos          bool `json:"-"`
	HasHideItems            bool `json:"-"`
	HasShowItems            bool `json:"-"`
}

// UnmarshalJSON tracks field presence (especially explicit ptFilter: null and empty arrays)
// and supports both map and {key, autoStart} forms of setAutoStart.
func (p *UiPrefsPatch) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if v, ok := raw["collapsedRepos"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.CollapsedRepos); err != nil {
			return err
		}
		p.HasCollapsedRepos = true
	}
	if v, ok := raw["hiddenRepos"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.HiddenRepos); err != nil {
			return err
		}
		p.HasHiddenRepos = true
	}
	if v, ok := raw["hiddenItems"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.HiddenItems); err != nil {
			return err
		}
		p.HasHiddenItems = true
	}
	if v, ok := raw["startupExcludedItems"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.StartupExcludedItems); err != nil {
			return err
		}
		p.HasStartupExcludedItems = true
	}
	if v, ok := raw["ptFilter"]; ok {
		p.HasPtFilter = true
		if string(v) == "null" {
			p.PtFilter = nil
		} else {
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return err
			}
			p.PtFilter = &s
		}
	}
	if v, ok := raw["onlyRepos"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.OnlyRepos); err != nil {
			return err
		}
		p.HasOnlyRepos = true
	}
	if v, ok := raw["showRepos"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.ShowRepos); err != nil {
			return err
		}
		p.HasShowRepos = true
	}
	if v, ok := raw["hideRepos"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.HideRepos); err != nil {
			return err
		}
		p.HasHideRepos = true
	}
	if v, ok := raw["collapseRepos"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.CollapseRepos); err != nil {
			return err
		}
		p.HasCollapseRepos = true
	}
	if v, ok := raw["expandRepos"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.ExpandRepos); err != nil {
			return err
		}
		p.HasExpandRepos = true
	}
	if v, ok := raw["hideItems"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.HideItems); err != nil {
			return err
		}
		p.HasHideItems = true
	}
	if v, ok := raw["showItems"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.ShowItems); err != nil {
			return err
		}
		p.HasShowItems = true
	}
	if v, ok := raw["reset"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &p.Reset); err != nil {
			return err
		}
	}
	if v, ok := raw["setAutoStart"]; ok && string(v) != "null" {
		var single struct {
			Key       string `json:"key"`
			AutoStart *bool  `json:"autoStart"`
		}
		if err := json.Unmarshal(v, &single); err == nil && strings.TrimSpace(single.Key) != "" && single.AutoStart != nil {
			p.SetAutoStart = map[string]bool{strings.TrimSpace(single.Key): *single.AutoStart}
		} else {
			var asMap map[string]bool
			if err := json.Unmarshal(v, &asMap); err != nil {
				return err
			}
			p.SetAutoStart = asMap
		}
	}
	return nil
}

// --- Views & Runtime ---

// ArtifactInfo describes a verified build deliverable artifact.
type ArtifactInfo struct {
	Name          string  `json:"name"`
	Path          string  `json:"path"`
	RelativePath  string  `json:"relativePath"`
	SizeBytes     int64   `json:"sizeBytes"`
	SizeFormatted string  `json:"sizeFormatted"`
	MtimeMs       float64 `json:"mtimeMs"`
	IsAppBundle   bool    `json:"isAppBundle"`
}

// ServiceView combines ServiceSpec metadata with live runtime status.
type ServiceView struct {
	ID              string  `json:"id"`
	RawID           string  `json:"rawId,omitempty"`
	Name            string  `json:"name"`
	Command         string  `json:"command"`
	Cwd             *string `json:"cwd"`
	ExpectedPort    *int    `json:"expectedPort"`
	Protocol        *string `json:"protocol"`
	StopCommand     *string `json:"stopCommand"`
	Repo            *string `json:"repo"`
	WorkspacePath   string  `json:"workspacePath,omitempty"`
	AutoStart       bool    `json:"autoStart"`
	Status          string  `json:"status"`
	ActivePort      *int    `json:"activePort"`
	ActiveURL       *string `json:"activeUrl"`
	DriftedFromPort *int    `json:"driftedFromPort"`
	External        bool    `json:"external"`
	ExternalPID     *int    `json:"externalPid"`
	ConflictKind    *string `json:"conflictKind"`
	ConflictOwner   *string `json:"conflictOwner"`
	ErrorSummary    *string `json:"errorSummary"`
	TailOutput      string  `json:"tailOutput,omitempty"`
}

// DeliveryView combines DeliverySpec metadata with the latest build result.
type DeliveryView struct {
	ID               string           `json:"id"`
	RawID            string           `json:"rawId,omitempty"`
	Name             string           `json:"name"`
	Command          string           `json:"command"`
	Cwd              *string          `json:"cwd"`
	ArtifactPatterns []string         `json:"artifactPatterns"`
	Repo             *string          `json:"repo"`
	WorkspacePath    string           `json:"workspacePath,omitempty"`
	Status           string           `json:"status"`
	DurationMs       *int64           `json:"durationMs"`
	DurationText     *string          `json:"durationText"`
	FinishedAt       *string          `json:"finishedAt"`
	Artifact         *ArtifactInfo    `json:"artifact"`
	PostActions      []PostActionSpec `json:"postActions"`
	ErrorSummary     *string          `json:"errorSummary"`
	TailOutput       string           `json:"tailOutput,omitempty"`
}

// EnsureNonNil ensures slice fields serialize as [] rather than null.
func (d *DeliveryView) EnsureNonNil() {
	if d.ArtifactPatterns == nil {
		d.ArtifactPatterns = []string{}
	}
	if d.PostActions == nil {
		d.PostActions = []PostActionSpec{}
	}
}

// RunningService summarizes a managed running service in another project.
type RunningService struct {
	WorkspacePath string  `json:"workspacePath"`
	ProjectName   string  `json:"projectName"`
	ServiceID     string  `json:"serviceId"`
	ServiceName   string  `json:"serviceName"`
	ActivePort    *int    `json:"activePort"`
	ActiveURL     *string `json:"activeUrl"`
}

// ProjectView is the top-level view returned to the UI, Powertools slot, and MCP tools.
type ProjectView struct {
	Registered     bool             `json:"registered"`
	WorkspacePath  string           `json:"workspacePath"`
	WorkspacePaths []string         `json:"workspacePaths,omitempty"`
	MultiRoot      bool             `json:"multiRoot,omitempty"`
	DisplayName    string           `json:"displayName"`
	GitBranch      *string          `json:"gitBranch"`
	IsWorktree     bool             `json:"isWorktree"`
	InheritedFrom  *string          `json:"inheritedFrom"`
	InheritedName  *string          `json:"inheritedName"`
	Repos          []RepoSpec       `json:"repos"`
	UiPrefs        UiPrefs          `json:"uiPrefs"`
	Services       []ServiceView    `json:"services"`
	Deliveries     []DeliveryView   `json:"deliveries"`
	OtherRunning   []RunningService `json:"otherRunning"`
}

// NewEmptyProjectView returns a ProjectView with all slice fields initialized to non-nil empty slices.
func NewEmptyProjectView(workspacePath, displayName string) ProjectView {
	return ProjectView{
		Registered:    false,
		WorkspacePath: workspacePath,
		DisplayName:   displayName,
		Repos:         []RepoSpec{},
		UiPrefs:       NewEmptyUiPrefs(),
		Services:      []ServiceView{},
		Deliveries:    []DeliveryView{},
		OtherRunning:  []RunningService{},
	}
}

// EnsureNonNil ensures all slice fields serialize as [] rather than null.
func (v *ProjectView) EnsureNonNil() {
	if v.Repos == nil {
		v.Repos = []RepoSpec{}
	}
	v.UiPrefs.EnsureNonNil()
	if v.Services == nil {
		v.Services = []ServiceView{}
	}
	if v.Deliveries == nil {
		v.Deliveries = []DeliveryView{}
	}
	for i := range v.Deliveries {
		v.Deliveries[i].EnsureNonNil()
	}
	if v.OtherRunning == nil {
		v.OtherRunning = []RunningService{}
	}
}

// RuntimeSnapshot captures the current runtime state of a single service or delivery.
type RuntimeSnapshot struct {
	Kind            string        `json:"kind"`
	Status          string        `json:"status"`
	ActivePort      *int          `json:"activePort,omitempty"`
	ActiveURL       *string       `json:"activeUrl,omitempty"`
	DriftedFromPort *int          `json:"driftedFromPort,omitempty"`
	External        bool          `json:"external,omitempty"`
	ExternalPID     *int          `json:"externalPid,omitempty"`
	ConflictKind    *string       `json:"conflictKind,omitempty"`
	ConflictOwner   *string       `json:"conflictOwner,omitempty"`
	DurationMs      *int64        `json:"durationMs,omitempty"`
	DurationText    *string       `json:"durationText,omitempty"`
	FinishedAt      *string       `json:"finishedAt,omitempty"`
	Artifact        *ArtifactInfo `json:"artifact,omitempty"`
	ErrorSummary    *string       `json:"errorSummary"`
	ExitCode        *int          `json:"exitCode"`
}

// ScopeResult reports the outcome of a batch scope control operation.
type ScopeResult struct {
	OK           bool          `json:"ok"`
	Action       string        `json:"action"`
	Affected     []ServiceView `json:"affected"`
	SkippedCount int           `json:"skippedCount"`
	StoppedCount int           `json:"stoppedCount"`
}

// EnsureNonNil ensures Affected serializes as [] rather than null.
func (s *ScopeResult) EnsureNonNil() {
	if s.Affected == nil {
		s.Affected = []ServiceView{}
	}
}

// MultiRootEntry describes one workspace root inside a multi-root workspace.
type MultiRootEntry struct {
	RepoID        string   `json:"repoId"`
	Name          string   `json:"name"`
	RootPath      string   `json:"rootPath"`
	WorkspacePath string   `json:"workspacePath"`
	GitInfo       GitInfo  `json:"gitInfo"`
	Project       *Project `json:"project,omitempty"`
	Registered    bool     `json:"registered"`
}

// MultiRootTarget identifies the resolved owning root and raw item for a multi-root item ID.
type MultiRootTarget struct {
	RootPath  string        `json:"rootPath"`
	RepoID    string        `json:"repoId"`
	RawItemID string        `json:"rawItemId"`
	ScopedID  string        `json:"scopedId"`
	Kind      string        `json:"kind"`
	Project   *Project      `json:"project,omitempty"`
	Service   *ServiceSpec  `json:"service,omitempty"`
	Delivery  *DeliverySpec `json:"delivery,omitempty"`
}

// ControlScopeOptions configures batch service scope control.
type ControlScopeOptions struct {
	Action           string   `json:"action"`
	RepoIDs          []string `json:"repoIds,omitempty"`
	RespectAutoStart *bool    `json:"respectAutoStart,omitempty"`
	ForceReleasePort bool     `json:"forceReleasePort,omitempty"`
}

// StartServiceOptions configures starting a single service.
type StartServiceOptions struct {
	ForceReleasePort bool `json:"forceReleasePort,omitempty"`
}

// DeliveryActionOptions configures running a delivery post-action.
type DeliveryActionOptions struct {
	Kind         string `json:"kind,omitempty"`
	PostActionID string `json:"postActionId,omitempty"`
}

// DeliveryActionResult reports the outcome of executing a delivery post-action.
type DeliveryActionResult struct {
	OK            bool   `json:"ok"`
	Message       string `json:"message,omitempty"`
	Error         string `json:"error,omitempty"`
	PreviewURL    string `json:"previewUrl,omitempty"`
	InstalledPath string `json:"installedPath,omitempty"`
}

// DaemonInfo matches `<dataDir>/daemon.json`.
type DaemonInfo struct {
	Port      int    `json:"port"`
	Token     string `json:"token"`
	PID       int    `json:"pid"`
	StartedAt string `json:"startedAt"`
}

// PreviewInfo describes an active local static preview server.
type PreviewInfo struct {
	URL     string `json:"url"`
	Port    int    `json:"port"`
	RootDir string `json:"rootDir"`
}

// --- Port Probe ---

// ExtractedURL represents a URL sniffed from process output.
type ExtractedURL struct {
	URL      string `json:"url"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

// ProbeOptions configures a TCP or HTTP(S) readiness probe.
type ProbeOptions struct {
	Port       int    `json:"port"`
	Host       string `json:"host,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
	HealthPath string `json:"healthPath,omitempty"`
	TimeoutMs  int    `json:"timeoutMs,omitempty"`
}

// PortOwnerInfo describes whether a port is occupied and its relationship to a workspace.
type PortOwnerInfo struct {
	Occupied bool   `json:"occupied"`
	Relation string `json:"relation,omitempty"` // "same-project" | "sibling-worktree" | "other-process"
	PID      int    `json:"pid,omitempty"`
	Command  string `json:"command,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
}

// ListenerInfo describes a single listening TCP socket.
type ListenerInfo struct {
	Port    int    `json:"port"`
	PID     int    `json:"pid"`
	Address string `json:"address,omitempty"`
	Family  string `json:"family,omitempty"` // "tcp4" | "tcp6"
}

// ProcessInfo holds inspected OS process metadata for port attribution.
type ProcessInfo struct {
	PID         int    `json:"pid"`
	Name        string `json:"name,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	CommandLine string `json:"commandLine,omitempty"`
}

// PortSnapshot is a point-in-time snapshot of all TCP listeners and inspected process metadata.
type PortSnapshot struct {
	CapturedAtMs int64                  `json:"capturedAtMs"`
	Listeners    map[int][]ListenerInfo `json:"listeners"`
	Processes    map[int]ProcessInfo    `json:"processes"`
}

// --- Artifact & Env ---

// VerifyArtifactsOptions configures post-build deliverable verification.
type VerifyArtifactsOptions struct {
	WorkspacePath string   `json:"workspacePath"`
	Cwd           string   `json:"cwd,omitempty"`
	Patterns      []string `json:"patterns"`
	StartedAtMs   int64    `json:"startedAtMs"`
	ToleranceMs   int64    `json:"toleranceMs,omitempty"`
}

// VerifyArtifactsResult reports the result of artifact verification.
type VerifyArtifactsResult struct {
	OK           bool           `json:"ok"`
	Primary      *ArtifactInfo  `json:"primary,omitempty"`
	Artifacts    []ArtifactInfo `json:"artifacts"`
	ErrorSummary string         `json:"errorSummary,omitempty"`
}

// EnsureNonNil ensures Artifacts serializes as [] rather than null.
func (r *VerifyArtifactsResult) EnsureNonNil() {
	if r.Artifacts == nil {
		r.Artifacts = []ArtifactInfo{}
	}
}

// ExecuteDeliveryActionOptions configures executing a delivery action on disk or OS.
type ExecuteDeliveryActionOptions struct {
	Kind          string `json:"kind"`
	ArtifactPath  string `json:"artifactPath,omitempty"`
	Target        string `json:"target,omitempty"`
	Command       string `json:"command,omitempty"`
	WorkspacePath string `json:"workspacePath,omitempty"`
}

// LoadEnvOptions configures building an execution environment map.
type LoadEnvOptions struct {
	WorkspacePath  string            `json:"workspacePath,omitempty"`
	Cwd            string            `json:"cwd,omitempty"`
	ItemEnv        map[string]string `json:"itemEnv,omitempty"`
	BaseEnv        map[string]string `json:"baseEnv,omitempty"`
	SkipLoginShell bool              `json:"skipLoginShell,omitempty"`
}

// --- AI Handoff ---

// BuildRegisterPromptOptions configures building an AI registration prompt.
type BuildRegisterPromptOptions struct {
	WorkspacePath      string           `json:"workspacePath"`
	WorkspacePaths     []string         `json:"workspacePaths,omitempty"`
	DisplayName        string           `json:"displayName,omitempty"`
	RootEntries        []MultiRootEntry `json:"rootEntries,omitempty"`
	DiscoveredGitRepos []ChildGitRepo   `json:"discoveredGitRepos,omitempty"`
}

// BuildSyncPromptOptions configures building an AI registry sync prompt.
type BuildSyncPromptOptions struct {
	WorkspacePath      string           `json:"workspacePath"`
	WorkspacePaths     []string         `json:"workspacePaths,omitempty"`
	DisplayName        string           `json:"displayName,omitempty"`
	CurrentProject     *Project         `json:"currentProject,omitempty"`
	CurrentView        *ProjectView     `json:"currentView,omitempty"`
	RootEntries        []MultiRootEntry `json:"rootEntries,omitempty"`
	DiscoveredGitRepos []ChildGitRepo   `json:"discoveredGitRepos,omitempty"`
}

// BuildFixPromptOptions configures building an AI self-healing fix prompt.
type BuildFixPromptOptions struct {
	WorkspacePath string           `json:"workspacePath"`
	Kind          string           `json:"kind"`
	ItemID        string           `json:"itemId"`
	ItemName      string           `json:"itemName"`
	Command       string           `json:"command"`
	RuntimeState  *RuntimeSnapshot `json:"runtimeState,omitempty"`
	TailOutput    string           `json:"tailOutput,omitempty"`
}

// DispatchAITaskOptions configures dispatching a prompt to Antigravity or modal fallback.
type DispatchAITaskOptions struct {
	Prompt         string            `json:"prompt"`
	Title          string            `json:"title,omitempty"`
	ConversationID string            `json:"conversationId,omitempty"`
	ProjectID      string            `json:"projectId,omitempty"`
	Env            map[string]string `json:"-"`
}

// DispatchAITaskResult reports how an AI handoff prompt was dispatched.
type DispatchAITaskResult struct {
	Dispatched     bool   `json:"dispatched"`
	Mode           string `json:"mode"` // "current_conversation" | "new_conversation" | "modal"
	ConversationID string `json:"conversationId,omitempty"`
	Prompt         string `json:"prompt"`
	Title          string `json:"title"`
}

// --- Demo ---

// DemoScenarioInfo describes a selectable demo scenario.
type DemoScenarioInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// DemoServiceActionOptions configures a simulated demo service action.
type DemoServiceActionOptions struct {
	ItemID     string   `json:"itemId,omitempty"`
	Action     string   `json:"action"`
	RepoID     string   `json:"repoId,omitempty"`
	RepoIDs    []string `json:"repoIds,omitempty"`
	ScenarioID string   `json:"scenarioId,omitempty"`
}

// DemoDeliveryActionOptions configures a simulated demo delivery action.
type DemoDeliveryActionOptions struct {
	ItemID       string `json:"itemId"`
	Action       string `json:"action"`
	PostActionID string `json:"postActionId,omitempty"`
	ScenarioID   string `json:"scenarioId,omitempty"`
}

// DemoGlobalActionOptions configures a simulated demo global running action.
type DemoGlobalActionOptions struct {
	Action              string `json:"action"`
	TargetWorkspacePath string `json:"targetWorkspacePath,omitempty"`
	ServiceID           string `json:"serviceId,omitempty"`
	ScenarioID          string `json:"scenarioId,omitempty"`
}

// DemoUpdateItemOptions configures updating a service/delivery item in demo state.
type DemoUpdateItemOptions struct {
	Kind       string          `json:"kind"`
	Item       json.RawMessage `json:"item"`
	AutoStart  *bool           `json:"autoStart,omitempty"`
	Restart    bool            `json:"restart,omitempty"`
	ScenarioID string          `json:"scenarioId,omitempty"`
}

// DemoBuildHandoffOptions configures generating a demo AI handoff prompt.
type DemoBuildHandoffOptions struct {
	Mode       string `json:"mode"`
	Kind       string `json:"kind,omitempty"`
	ItemID     string `json:"itemId,omitempty"`
	ScenarioID string `json:"scenarioId,omitempty"`
}

// DemoActionResult is returned by demo controller mutation methods.
type DemoActionResult struct {
	OK           bool        `json:"ok"`
	Error        string      `json:"error,omitempty"`
	Message      string      `json:"message,omitempty"`
	PreviewURL   string      `json:"previewUrl,omitempty"`
	StartedCount int         `json:"startedCount,omitempty"`
	SkippedCount int         `json:"skippedCount,omitempty"`
	StoppedCount int         `json:"stoppedCount,omitempty"`
	View         ProjectView `json:"view"`
}

// --- Powertools Slot & Sidecar ---

// SidecarTarget identifies the sidecar panel to open from a slot action.
type SidecarTarget struct {
	Title     string `json:"title"`
	SidecarID string `json:"sidecarId"`
}

// SlotAction describes a clickable header or row action button in a Powertools slot.
type SlotAction struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Icon    string `json:"icon,omitempty"`
	Tone    string `json:"tone,omitempty"`
	Tooltip string `json:"tooltip,omitempty"`
}

// SlotBadge describes a status badge attached to a Powertools slot row.
type SlotBadge struct {
	Label string `json:"label,omitempty"`
	Text  string `json:"text,omitempty"`
	Tone  string `json:"tone,omitempty"`
}

// SlotRow describes one row rendered in the Powertools overview slot.
type SlotRow struct {
	ID            string       `json:"id"`
	Title         string       `json:"title"`
	Icon          string       `json:"icon,omitempty"`
	IconTone      string       `json:"iconTone,omitempty"`
	TitleActionID string       `json:"titleActionId,omitempty"`
	Tooltip       string       `json:"tooltip,omitempty"`
	Badges        []SlotBadge  `json:"badges"`
	Actions       []SlotAction `json:"actions"`
}

// EnsureNonNil ensures Badges and Actions serialize as [] rather than null.
func (r *SlotRow) EnsureNonNil() {
	if r.Badges == nil {
		r.Badges = []SlotBadge{}
	}
	if r.Actions == nil {
		r.Actions = []SlotAction{}
	}
}

// SlotRequest represents one NDJSON request line from agy-powertools.
type SlotRequest struct {
	ID             any      `json:"id"`
	Op             string   `json:"op"`
	Slot           string   `json:"slot,omitempty"`
	Language       string   `json:"language,omitempty"`
	DataDir        string   `json:"dataDir,omitempty"`
	WorkspacePath  string   `json:"workspacePath,omitempty"`
	WorkspacePaths []string `json:"workspacePaths,omitempty"`
	ActionID       string   `json:"actionId,omitempty"`
	RowID          string   `json:"rowId,omitempty"`
	ConversationID string   `json:"conversationId,omitempty"`
}

// SlotResponse represents one NDJSON response line emitted to agy-powertools.
type SlotResponse struct {
	ID            any            `json:"id"`
	OK            bool           `json:"ok"`
	Hidden        *bool          `json:"hidden,omitempty"`
	Title         string         `json:"title,omitempty"`
	Badge         string         `json:"badge,omitempty"`
	BadgeTone     string         `json:"badgeTone,omitempty"`
	DefaultOpen   *bool          `json:"defaultOpen,omitempty"`
	HeaderActions []SlotAction   `json:"headerActions,omitempty"`
	Rows          []SlotRow      `json:"rows,omitempty"`
	EmptyText     string         `json:"emptyText,omitempty"`
	Message       string         `json:"message,omitempty"`
	Error         string         `json:"error,omitempty"`
	OpenSidecar   *SidecarTarget `json:"openSidecar,omitempty"`
	Refresh       *bool          `json:"refresh,omitempty"`
}

// MarshalJSON preserves omitted HeaderActions/Rows when nil while encoding
// non-nil empty slices as [] (required by agy-powertools slot render parity).
func (r SlotResponse) MarshalJSON() ([]byte, error) {
	var headerActions *[]SlotAction
	if r.HeaderActions != nil {
		ha := r.HeaderActions
		headerActions = &ha
	}
	var rows *[]SlotRow
	if r.Rows != nil {
		rs := r.Rows
		rows = &rs
	}
	type wire struct {
		ID            any            `json:"id"`
		OK            bool           `json:"ok"`
		Hidden        *bool          `json:"hidden,omitempty"`
		Title         string         `json:"title,omitempty"`
		Badge         string         `json:"badge,omitempty"`
		BadgeTone     string         `json:"badgeTone,omitempty"`
		DefaultOpen   *bool          `json:"defaultOpen,omitempty"`
		HeaderActions *[]SlotAction  `json:"headerActions,omitempty"`
		Rows          *[]SlotRow     `json:"rows,omitempty"`
		EmptyText     string         `json:"emptyText,omitempty"`
		Message       string         `json:"message,omitempty"`
		Error         string         `json:"error,omitempty"`
		OpenSidecar   *SidecarTarget `json:"openSidecar,omitempty"`
		Refresh       *bool          `json:"refresh,omitempty"`
	}
	return json.Marshal(wire{
		ID:            r.ID,
		OK:            r.OK,
		Hidden:        r.Hidden,
		Title:         r.Title,
		Badge:         r.Badge,
		BadgeTone:     r.BadgeTone,
		DefaultOpen:   r.DefaultOpen,
		HeaderActions: headerActions,
		Rows:          rows,
		EmptyText:     r.EmptyText,
		Message:       r.Message,
		Error:         r.Error,
		OpenSidecar:   r.OpenSidecar,
		Refresh:       r.Refresh,
	})
}
