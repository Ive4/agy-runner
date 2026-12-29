package registry

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"agy-runner/internal/model"
	"agy-runner/internal/paths"
)

const isoMilliLayout = "2006-01-02T15:04:05.000Z"

type portableEntry struct {
	configPath  string
	displayName string
	hasRepos    bool
	repos       []model.RepoSpec
	services    []model.ServiceSpec
	deliveries  []model.DeliverySpec
	updatedAt   string
}

type cachedPortable struct {
	modTime time.Time
	size    int64
	entry   *portableEntry
}

type cachedRecord struct {
	modTime time.Time
	size    int64
	record  *model.ProjectRecord
}

type cachedList struct {
	valid   bool
	dirTime time.Time
	records []model.ProjectRecord
}

// Store persists and resolves project registrations with mtime/size-validated caching.
type Store struct {
	dataDir     string
	projectsDir string

	mu            sync.RWMutex
	portableCache map[string]cachedPortable
	recordCache   map[string]cachedRecord
	listCache     cachedList
}

var _ model.RegistryStore = (*Store)(nil)

// NewStore creates a RegistryStore rooted at dataDir (defaults to paths.ResolveDataDir()).
func NewStore(dataDir string) *Store {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = paths.ResolveDataDir()
	}
	return &Store{
		dataDir:       dataDir,
		projectsDir:   filepath.Join(dataDir, "projects"),
		portableCache: make(map[string]cachedPortable),
		recordCache:   make(map[string]cachedRecord),
	}
}

// DataDir returns the backing data directory.
func (s *Store) DataDir() string {
	return s.dataDir
}

func (s *Store) projectFilePath(projectID string) string {
	return filepath.Join(s.projectsDir, projectID+".json")
}

func cacheKey(filePath string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(filePath)
	}
	return filePath
}

func strPtr(s string) *string {
	v := s
	return &v
}

func cloneStrPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneStringMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneStringSlice(src []string, nonNil bool) []string {
	if src == nil {
		if nonNil {
			return []string{}
		}
		return nil
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func cloneRepos(src []model.RepoSpec) []model.RepoSpec {
	if len(src) == 0 {
		return nil
	}
	out := make([]model.RepoSpec, len(src))
	for i, r := range src {
		out[i] = model.RepoSpec{
			ID:            r.ID,
			Name:          r.Name,
			Path:          r.Path,
			DefaultHidden: cloneBoolPtr(r.DefaultHidden),
			WorkspacePath: r.WorkspacePath,
			Branch:        cloneStrPtr(r.Branch),
			IsWorktree:    r.IsWorktree,
			Unregistered:  r.Unregistered,
		}
	}
	return out
}

func cloneServices(src []model.ServiceSpec) []model.ServiceSpec {
	out := make([]model.ServiceSpec, len(src))
	for i, svc := range src {
		out[i] = model.ServiceSpec{
			ID:           svc.ID,
			Name:         svc.Name,
			Command:      svc.Command,
			Cwd:          svc.Cwd,
			Repo:         svc.Repo,
			AutoStart:    cloneBoolPtr(svc.AutoStart),
			StopCommand:  svc.StopCommand,
			ExpectedPort: cloneIntPtr(svc.ExpectedPort),
			Protocol:     svc.Protocol,
			HealthPath:   svc.HealthPath,
			URLTemplate:  svc.URLTemplate,
			Env:          cloneStringMap(svc.Env),
			DependsOn:    cloneStringSlice(svc.DependsOn, false),
		}
	}
	return out
}

func cloneDeliveries(src []model.DeliverySpec) []model.DeliverySpec {
	out := make([]model.DeliverySpec, len(src))
	for i, del := range src {
		var postActions []model.PostActionSpec
		if del.PostActions != nil {
			postActions = make([]model.PostActionSpec, len(del.PostActions))
			copy(postActions, del.PostActions)
		}
		out[i] = model.DeliverySpec{
			ID:               del.ID,
			Name:             del.Name,
			Command:          del.Command,
			Cwd:              del.Cwd,
			Repo:             del.Repo,
			ArtifactPatterns: cloneStringSlice(del.ArtifactPatterns, true),
			Env:              cloneStringMap(del.Env),
			NotifyOnFinish:   cloneBoolPtr(del.NotifyOnFinish),
			PostActions:      postActions,
		}
	}
	return out
}

func clonePortableEntry(e *portableEntry) *portableEntry {
	if e == nil {
		return nil
	}
	return &portableEntry{
		configPath:  e.configPath,
		displayName: e.displayName,
		hasRepos:    e.hasRepos,
		repos:       cloneRepos(e.repos),
		services:    cloneServices(e.services),
		deliveries:  cloneDeliveries(e.deliveries),
		updatedAt:   e.updatedAt,
	}
}

func cloneRecord(r *model.ProjectRecord) model.ProjectRecord {
	out := model.ProjectRecord{
		ProjectID:     r.ProjectID,
		WorkspacePath: r.WorkspacePath,
		GitCommonDir:  r.GitCommonDir,
		DisplayName:   r.DisplayName,
		UpdatedAt:     r.UpdatedAt,
		Repos:         cloneRepos(r.Repos),
		Services:      cloneServices(r.Services),
		Deliveries:    cloneDeliveries(r.Deliveries),
	}
	out.EnsureNonNil()
	return out
}

func normalizeRepos(repos []model.RepoSpec) []model.RepoSpec {
	if len(repos) == 0 {
		return nil
	}
	out := make([]model.RepoSpec, 0, len(repos))
	for _, r := range repos {
		id := strings.TrimSpace(r.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(r.Name)
		if name == "" {
			name = id
		}
		p := strings.TrimSpace(r.Path)
		if p == "" {
			p = id
		}
		out = append(out, model.RepoSpec{
			ID:            id,
			Name:          name,
			Path:          p,
			DefaultHidden: cloneBoolPtr(r.DefaultHidden),
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func enrichRepos(workspacePath string, repos []model.RepoSpec) []model.RepoSpec {
	normalized := normalizeRepos(repos)
	if len(normalized) == 0 {
		return nil
	}
	out := make([]model.RepoSpec, len(normalized))
	for i, repo := range normalized {
		repoRel := repo.Path
		if repoRel == "" {
			repoRel = repo.ID
		}
		repoDir := repoRel
		if !filepath.IsAbs(repoDir) {
			repoDir = filepath.Join(workspacePath, repoDir)
		}
		if abs, err := filepath.Abs(repoDir); err == nil {
			repoDir = abs
		}
		gitInfo := paths.ResolveGitInfo(repoDir)
		repo.Branch = gitInfo.Branch
		repo.IsWorktree = gitInfo.IsWorktree
		out[i] = repo
	}
	return out
}

func joinChildCwd(subDir, cwd string) string {
	if cwd != "" && filepath.IsAbs(cwd) {
		return cwd
	}
	if cwd == "" {
		return path.Clean(subDir)
	}
	return path.Join(subDir, filepath.ToSlash(cwd))
}

func stripChildCwdPrefix(subDir, cwd string) (string, bool) {
	if strings.TrimSpace(cwd) == "" {
		return "", false
	}
	if filepath.IsAbs(cwd) {
		return cwd, true
	}
	normSub := strings.TrimPrefix(strings.TrimRight(strings.ReplaceAll(subDir, `\`, "/"), "/"), "./")
	normCwd := strings.TrimRight(strings.TrimPrefix(strings.ReplaceAll(cwd, `\`, "/"), "./"), "/")
	if normCwd == normSub || normCwd == "." {
		return ".", true
	}
	prefix := normSub + "/"
	if strings.HasPrefix(normCwd, prefix) {
		rest := normCwd[len(prefix):]
		if rest == "" {
			return ".", true
		}
		return rest, true
	}
	return cwd, true
}

func buildPortablePayload(displayName string, repos []model.RepoSpec, services []model.ServiceSpec, deliveries []model.DeliverySpec) model.PortableConfig {
	normalizedRepos := normalizeRepos(repos)
	cfg := model.PortableConfig{
		SchemaVersion: 1,
		DisplayName:   displayName,
		Repos:         normalizedRepos,
		Services:      services,
		Deliveries:    deliveries,
	}
	cfg.EnsureNonNil()
	return cfg
}

type rawPortableConfig struct {
	SchemaVersion *int                  `json:"schemaVersion"`
	DisplayName   string                `json:"displayName"`
	Repos         *[]model.RepoSpec     `json:"repos"`
	Services      *[]model.ServiceSpec  `json:"services"`
	Deliveries    *[]model.DeliverySpec `json:"deliveries"`
	UpdatedAt     string                `json:"updatedAt"`
}

func (s *Store) readPortableConfig(workspacePath string) *portableEntry {
	configPath := paths.ResolveProjectConfigPath(workspacePath)
	if configPath == "" {
		return nil
	}
	info, err := os.Stat(configPath)
	if err != nil || info.IsDir() {
		s.mu.Lock()
		delete(s.portableCache, cacheKey(configPath))
		s.mu.Unlock()
		return nil
	}

	key := cacheKey(configPath)
	s.mu.RLock()
	cached, ok := s.portableCache[key]
	s.mu.RUnlock()
	if ok && cached.modTime.Equal(info.ModTime()) && cached.size == info.Size() {
		return clonePortableEntry(cached.entry)
	}

	rawBytes, err := os.ReadFile(configPath)
	if err != nil {
		return nil
	}
	var raw rawPortableConfig
	if err := json.Unmarshal(rawBytes, &raw); err != nil {
		s.mu.Lock()
		s.portableCache[key] = cachedPortable{modTime: info.ModTime(), size: info.Size(), entry: nil}
		s.mu.Unlock()
		return nil
	}
	if raw.SchemaVersion == nil && raw.Repos == nil && raw.Services == nil && raw.Deliveries == nil {
		s.mu.Lock()
		s.portableCache[key] = cachedPortable{modTime: info.ModTime(), size: info.Size(), entry: nil}
		s.mu.Unlock()
		return nil
	}

	displayName := strings.TrimSpace(raw.DisplayName)
	if displayName == "" {
		displayName = filepath.Base(workspacePath)
		if displayName == "" || displayName == "." {
			displayName = workspacePath
		}
	}
	var repos []model.RepoSpec
	hasRepos := false
	if raw.Repos != nil {
		repos = normalizeRepos(*raw.Repos)
		hasRepos = len(repos) > 0
	}
	services := []model.ServiceSpec{}
	if raw.Services != nil {
		services = cloneServices(*raw.Services)
	}
	deliveries := []model.DeliverySpec{}
	if raw.Deliveries != nil {
		deliveries = cloneDeliveries(*raw.Deliveries)
	}
	updatedAt := info.ModTime().UTC().Format(isoMilliLayout)
	if updatedAt == "" {
		if raw.UpdatedAt != "" {
			updatedAt = raw.UpdatedAt
		} else {
			updatedAt = time.Now().UTC().Format(isoMilliLayout)
		}
	}

	entry := &portableEntry{
		configPath:  configPath,
		displayName: displayName,
		hasRepos:    hasRepos,
		repos:       repos,
		services:    services,
		deliveries:  deliveries,
		updatedAt:   updatedAt,
	}

	s.mu.Lock()
	s.portableCache[key] = cachedPortable{modTime: info.ModTime(), size: info.Size(), entry: entry}
	s.mu.Unlock()
	return clonePortableEntry(entry)
}

func (s *Store) readRecordFile(filePath string) *model.ProjectRecord {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		s.mu.Lock()
		delete(s.recordCache, cacheKey(filePath))
		s.mu.Unlock()
		return nil
	}

	key := cacheKey(filePath)
	s.mu.RLock()
	cached, ok := s.recordCache[key]
	s.mu.RUnlock()
	if ok && cached.modTime.Equal(info.ModTime()) && cached.size == info.Size() {
		if cached.record == nil {
			return nil
		}
		cloned := cloneRecord(cached.record)
		return &cloned
	}

	var rec model.ProjectRecord
	if !paths.ReadJSONFile(filePath, &rec) || rec.ProjectID == "" || rec.WorkspacePath == "" {
		s.mu.Lock()
		s.recordCache[key] = cachedRecord{modTime: info.ModTime(), size: info.Size(), record: nil}
		s.mu.Unlock()
		return nil
	}
	rec.EnsureNonNil()
	recCopy := cloneRecord(&rec)

	s.mu.Lock()
	s.recordCache[key] = cachedRecord{modTime: info.ModTime(), size: info.Size(), record: &recCopy}
	s.mu.Unlock()
	out := cloneRecord(&recCopy)
	return &out
}

func (s *Store) invalidatePortable(configPath string) {
	if configPath == "" {
		return
	}
	s.mu.Lock()
	delete(s.portableCache, cacheKey(configPath))
	s.mu.Unlock()
}

func (s *Store) invalidateRecord(recordPath string) {
	s.mu.Lock()
	if recordPath != "" {
		delete(s.recordCache, cacheKey(recordPath))
	}
	s.listCache.valid = false
	s.mu.Unlock()
}

// ListProjects returns all registered project records sorted by updatedAt descending.
func (s *Store) ListProjects() []model.ProjectRecord {
	dirInfo, err := os.Stat(s.projectsDir)
	if err != nil || !dirInfo.IsDir() {
		s.mu.Lock()
		s.listCache = cachedList{}
		s.mu.Unlock()
		return []model.ProjectRecord{}
	}

	s.mu.RLock()
	if s.listCache.valid && s.listCache.dirTime.Equal(dirInfo.ModTime()) {
		out := make([]model.ProjectRecord, len(s.listCache.records))
		for i := range s.listCache.records {
			out[i] = cloneRecord(&s.listCache.records[i])
		}
		s.mu.RUnlock()
		return out
	}
	s.mu.RUnlock()

	entries, err := os.ReadDir(s.projectsDir)
	if err != nil {
		return []model.ProjectRecord{}
	}
	projects := make([]model.ProjectRecord, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		rec := s.readRecordFile(filepath.Join(s.projectsDir, entry.Name()))
		if rec != nil {
			projects = append(projects, *rec)
		}
	}
	sort.Slice(projects, func(i, j int) bool {
		return projects[i].UpdatedAt > projects[j].UpdatedAt
	})

	cachedSlice := make([]model.ProjectRecord, len(projects))
	for i := range projects {
		cachedSlice[i] = cloneRecord(&projects[i])
	}
	s.mu.Lock()
	s.listCache = cachedList{
		valid:   true,
		dirTime: dirInfo.ModTime(),
		records: cachedSlice,
	}
	s.mu.Unlock()

	return projects
}

func (s *Store) discoverMultiRepoProject(workspacePath, projectID string, gitInfo model.GitInfo) *model.Project {
	entries, err := os.ReadDir(workspacePath)
	if err != nil {
		return nil
	}

	subDirs := make([]string, 0)
	for _, entry := range entries {
		name := entry.Name()
		if name == "" || strings.HasPrefix(name, ".") || name == "node_modules" || name == ".git" {
			continue
		}
		if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		subDirs = append(subDirs, name)
	}
	sort.Strings(subDirs)

	type discoveredChild struct {
		subDir   string
		portable *portableEntry
		childGit model.GitInfo
	}

	children := make([]discoveredChild, 0)
	for _, subDir := range subDirs {
		childRoot := filepath.Join(workspacePath, subDir)
		info, statErr := os.Stat(childRoot)
		if statErr != nil || !info.IsDir() {
			continue
		}
		portable := s.readPortableConfig(childRoot)
		if portable == nil {
			continue
		}
		childGit := paths.ResolveGitInfo(childRoot)
		children = append(children, discoveredChild{
			subDir:   subDir,
			portable: portable,
			childGit: childGit,
		})
	}

	_, rootGitErr := os.Lstat(filepath.Join(workspacePath, ".git"))
	hasRootGit := rootGitErr == nil
	qualifies := len(children) >= 2 || (!hasRootGit && len(children) >= 1)
	if !qualifies {
		return nil
	}

	idCounts := make(map[string]int)
	for _, ch := range children {
		for _, svc := range ch.portable.services {
			if svc.ID != "" {
				idCounts[svc.ID]++
			}
		}
		for _, del := range ch.portable.deliveries {
			if del.ID != "" {
				idCounts[del.ID]++
			}
		}
	}

	repos := make([]model.RepoSpec, 0, len(children))
	configuredIDs := make(map[string]struct{}, len(children))
	services := make([]model.ServiceSpec, 0)
	deliveries := make([]model.DeliverySpec, 0)
	latestUpdatedAt := ""

	for _, ch := range children {
		configuredIDs[ch.subDir] = struct{}{}
		if ch.portable.updatedAt > latestUpdatedAt {
			latestUpdatedAt = ch.portable.updatedAt
		}
		repoName := ch.portable.displayName
		if repoName == "" {
			repoName = ch.subDir
		}
		repos = append(repos, model.RepoSpec{
			ID:            ch.subDir,
			Name:          repoName,
			Path:          ch.subDir,
			WorkspacePath: paths.NormalizeWorkspacePath(filepath.Join(workspacePath, ch.subDir)),
			Branch:        ch.childGit.Branch,
			IsWorktree:    ch.childGit.IsWorktree,
		})

		childServiceIDMap := make(map[string]string, len(ch.portable.services))
		for _, svc := range ch.portable.services {
			resolvedID := svc.ID
			if idCounts[svc.ID] > 1 {
				resolvedID = ch.subDir + ":" + svc.ID
			}
			if svc.ID != "" {
				childServiceIDMap[svc.ID] = resolvedID
			}
		}

		for _, svc := range ch.portable.services {
			resolvedID := svc.ID
			if idCounts[svc.ID] > 1 {
				resolvedID = ch.subDir + ":" + svc.ID
			}
			nextSvc := svc
			nextSvc.ID = resolvedID
			nextSvc.Repo = ch.subDir
			nextSvc.Cwd = joinChildCwd(ch.subDir, svc.Cwd)
			if svc.DependsOn != nil {
				deps := make([]string, len(svc.DependsOn))
				for i, depID := range svc.DependsOn {
					if mapped, ok := childServiceIDMap[depID]; ok {
						deps[i] = mapped
					} else {
						deps[i] = depID
					}
				}
				nextSvc.DependsOn = deps
			}
			services = append(services, nextSvc)
		}

		for _, del := range ch.portable.deliveries {
			resolvedID := del.ID
			if idCounts[del.ID] > 1 {
				resolvedID = ch.subDir + ":" + del.ID
			}
			nextDel := del
			nextDel.ID = resolvedID
			nextDel.Repo = ch.subDir
			nextDel.Cwd = joinChildCwd(ch.subDir, del.Cwd)
			nextDel.EnsureNonNil()
			deliveries = append(deliveries, nextDel)
		}
	}

	if !hasRootGit {
		for _, gitRepo := range paths.DiscoverChildGitRepos(workspacePath) {
			if _, exists := configuredIDs[gitRepo.ID]; exists {
				continue
			}
			repos = append(repos, model.RepoSpec{
				ID:            gitRepo.ID,
				Name:          gitRepo.Name,
				Path:          gitRepo.Path,
				WorkspacePath: gitRepo.WorkspacePath,
				Branch:        gitRepo.Branch,
				IsWorktree:    gitRepo.IsWorktree,
				Unregistered:  true,
			})
		}
		sort.Slice(repos, func(i, j int) bool {
			return repos[i].ID < repos[j].ID
		})
	}

	displayName := filepath.Base(workspacePath)
	if displayName == "" || displayName == "." {
		displayName = workspacePath
	}
	if latestUpdatedAt == "" {
		latestUpdatedAt = time.Now().UTC().Format(isoMilliLayout)
	}

	proj := &model.Project{
		ProjectID:     projectID,
		WorkspacePath: workspacePath,
		GitCommonDir:  cloneStrPtr(gitInfo.GitCommonDir),
		DisplayName:   displayName,
		UpdatedAt:     latestUpdatedAt,
		Repos:         repos,
		Services:      services,
		Deliveries:    deliveries,
		GitBranch:     cloneStrPtr(gitInfo.Branch),
		IsWorktree:    gitInfo.IsWorktree,
		InheritedFrom: nil,
		InheritedName: nil,
		ConfigPath:    nil,
		ConfigSource:  "multi-repo-discovered",
	}
	proj.EnsureNonNil()
	return proj
}

// GetProject resolves a project by workspacePath following the exact priority order:
// 1. `.agents/agy-runner.json`
// 2. Local cache `<dataDir>/projects/<projectId>.json` (with Windows case-insensitive legacy match)
// 3. Multi-repo discovery (when root has no `.git`)
// 4. Git worktree auto-inheritance (4a main repo portable config, 4b registered project sharing gitCommonDir)
// 5. Multi-repo discovery inside non-inheriting git root (>=2 child configs)
func (s *Store) GetProject(workspacePath string) *model.Project {
	normalized := paths.NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return nil
	}

	projectID := paths.ComputeProjectID(normalized)
	gitInfo := paths.ResolveGitInfo(normalized)

	// 1. Highest priority: portable workspace config (.agents/agy-runner.json)
	if portable := s.readPortableConfig(normalized); portable != nil {
		var enrichedRepos []model.RepoSpec
		if portable.hasRepos {
			enrichedRepos = enrichRepos(normalized, portable.repos)
		}
		proj := &model.Project{
			ProjectID:     projectID,
			WorkspacePath: normalized,
			GitCommonDir:  cloneStrPtr(gitInfo.GitCommonDir),
			DisplayName:   portable.displayName,
			UpdatedAt:     portable.updatedAt,
			Repos:         enrichedRepos,
			Services:      portable.services,
			Deliveries:    portable.deliveries,
			GitBranch:     cloneStrPtr(gitInfo.Branch),
			IsWorktree:    gitInfo.IsWorktree,
			InheritedFrom: nil,
			InheritedName: nil,
			ConfigPath:    strPtr(portable.configPath),
			ConfigSource:  "workspace",
		}
		proj.EnsureNonNil()
		return proj
	}

	// 2. Second priority: local plugin_data cache
	cachePath := s.projectFilePath(projectID)
	exact := s.readRecordFile(cachePath)
	exactCachePath := cachePath
	if exact == nil && runtime.GOOS == "windows" {
		for _, proj := range s.ListProjects() {
			if proj.WorkspacePath != "" && paths.IsPathEqual(paths.NormalizeWorkspacePath(proj.WorkspacePath), normalized) {
				cp := cloneRecord(&proj)
				exact = &cp
				exactCachePath = s.projectFilePath(proj.ProjectID)
				break
			}
		}
	}
	if exact != nil {
		var enrichedRepos []model.RepoSpec
		if len(exact.Repos) > 0 {
			enrichedRepos = enrichRepos(normalized, exact.Repos)
		}
		gitCommonDir := cloneStrPtr(gitInfo.GitCommonDir)
		if gitCommonDir == nil && exact.GitCommonDir != "" {
			gitCommonDir = strPtr(exact.GitCommonDir)
		}
		proj := &model.Project{
			ProjectID:     projectID,
			WorkspacePath: normalized,
			GitCommonDir:  gitCommonDir,
			DisplayName:   exact.DisplayName,
			UpdatedAt:     exact.UpdatedAt,
			Repos:         enrichedRepos,
			Services:      exact.Services,
			Deliveries:    exact.Deliveries,
			GitBranch:     cloneStrPtr(gitInfo.Branch),
			IsWorktree:    gitInfo.IsWorktree,
			InheritedFrom: nil,
			InheritedName: nil,
			ConfigPath:    strPtr(exactCachePath),
			ConfigSource:  "local-cache",
		}
		proj.EnsureNonNil()
		return proj
	}

	// 3. Auto-discover multi-repo workspaces when root has no .git
	_, rootGitErr := os.Lstat(filepath.Join(normalized, ".git"))
	hasRootGit := rootGitErr == nil
	if !hasRootGit {
		if discovered := s.discoverMultiRepoProject(normalized, projectID, gitInfo); discovered != nil {
			return discovered
		}
	}

	// 4. Git worktree auto-inheritance
	if gitInfo.GitCommonDir != nil && *gitInfo.GitCommonDir != "" {
		// 4a. Direct check on main repo root .agents/agy-runner.json
		if filepath.Base(*gitInfo.GitCommonDir) == ".git" {
			mainRepoRoot := paths.NormalizeWorkspacePath(filepath.Dir(*gitInfo.GitCommonDir))
			if mainRepoRoot != "" && !paths.IsPathEqual(mainRepoRoot, normalized) {
				if mainPortable := s.readPortableConfig(mainRepoRoot); mainPortable != nil {
					var enrichedRepos []model.RepoSpec
					if mainPortable.hasRepos {
						enrichedRepos = enrichRepos(normalized, mainPortable.repos)
					}
					proj := &model.Project{
						ProjectID:     projectID,
						WorkspacePath: normalized,
						GitCommonDir:  cloneStrPtr(gitInfo.GitCommonDir),
						DisplayName:   mainPortable.displayName,
						UpdatedAt:     mainPortable.updatedAt,
						Repos:         enrichedRepos,
						Services:      mainPortable.services,
						Deliveries:    mainPortable.deliveries,
						GitBranch:     cloneStrPtr(gitInfo.Branch),
						IsWorktree:    gitInfo.IsWorktree,
						InheritedFrom: strPtr(mainRepoRoot),
						InheritedName: strPtr(mainPortable.displayName),
						ConfigPath:    strPtr(mainPortable.configPath),
						ConfigSource:  "inherited",
					}
					proj.EnsureNonNil()
					return proj
				}
			}
		}

		// 4b. Fallback to registered projects sharing the same gitCommonDir
		var source *model.ProjectRecord
		for _, proj := range s.ListProjects() {
			if proj.GitCommonDir != "" && paths.IsPathEqual(paths.NormalizeWorkspacePath(proj.GitCommonDir), *gitInfo.GitCommonDir) {
				cp := cloneRecord(&proj)
				source = &cp
				break
			}
			if resolved := paths.ResolveGitCommonDir(proj.WorkspacePath); resolved != nil && paths.IsPathEqual(*resolved, *gitInfo.GitCommonDir) {
				cp := cloneRecord(&proj)
				source = &cp
				break
			}
		}
		if source != nil {
			sourcePortable := s.readPortableConfig(source.WorkspacePath)
			displayName := source.DisplayName
			sourceRepos := source.Repos
			services := source.Services
			deliveries := source.Deliveries
			updatedAt := source.UpdatedAt
			configPath := s.projectFilePath(source.ProjectID)

			if sourcePortable != nil {
				displayName = sourcePortable.displayName
				if sourcePortable.hasRepos {
					sourceRepos = sourcePortable.repos
				} else {
					sourceRepos = nil
				}
				services = sourcePortable.services
				deliveries = sourcePortable.deliveries
				updatedAt = sourcePortable.updatedAt
				configPath = sourcePortable.configPath
			}

			var enrichedRepos []model.RepoSpec
			if len(sourceRepos) > 0 {
				enrichedRepos = enrichRepos(normalized, sourceRepos)
			}
			proj := &model.Project{
				ProjectID:     projectID,
				WorkspacePath: normalized,
				GitCommonDir:  cloneStrPtr(gitInfo.GitCommonDir),
				DisplayName:   displayName,
				UpdatedAt:     updatedAt,
				Repos:         enrichedRepos,
				Services:      services,
				Deliveries:    deliveries,
				GitBranch:     cloneStrPtr(gitInfo.Branch),
				IsWorktree:    gitInfo.IsWorktree,
				InheritedFrom: strPtr(source.WorkspacePath),
				InheritedName: strPtr(displayName),
				ConfigPath:    strPtr(configPath),
				ConfigSource:  "inherited",
			}
			proj.EnsureNonNil()
			return proj
		}
	}

	// 5. Multi-repo discovery inside a non-inheriting git root (>=2 child configs)
	if hasRootGit {
		if discovered := s.discoverMultiRepoProject(normalized, projectID, gitInfo); discovered != nil {
			return discovered
		}
	}

	return nil
}

func (s *Store) persistWorkspaceAndCache(
	normalized, projectID string,
	gitInfo model.GitInfo,
	displayName string,
	repos []model.RepoSpec,
	services []model.ServiceSpec,
	deliveries []model.DeliverySpec,
) (*model.Project, error) {
	configPath := paths.ResolveProjectConfigPath(normalized)
	portablePayload := buildPortablePayload(displayName, repos, services, deliveries)
	if err := paths.WriteJSONAtomic(configPath, portablePayload, 0o644); err != nil {
		return nil, err
	}

	gitCommonDirStr := ""
	if gitInfo.GitCommonDir != nil {
		gitCommonDirStr = *gitInfo.GitCommonDir
	}
	record := model.ProjectRecord{
		ProjectID:     projectID,
		WorkspacePath: normalized,
		GitCommonDir:  gitCommonDirStr,
		DisplayName:   portablePayload.DisplayName,
		UpdatedAt:     time.Now().UTC().Format(isoMilliLayout),
		Repos:         portablePayload.Repos,
		Services:      portablePayload.Services,
		Deliveries:    portablePayload.Deliveries,
	}
	record.EnsureNonNil()

	recPath := s.projectFilePath(projectID)
	if err := paths.WriteJSONAtomic(recPath, record, 0o644); err != nil {
		return nil, err
	}

	s.invalidatePortable(configPath)
	s.invalidateRecord(recPath)

	var enrichedRepos []model.RepoSpec
	if len(portablePayload.Repos) > 0 {
		enrichedRepos = enrichRepos(normalized, portablePayload.Repos)
	}
	proj := &model.Project{
		ProjectID:     record.ProjectID,
		WorkspacePath: record.WorkspacePath,
		GitCommonDir:  cloneStrPtr(gitInfo.GitCommonDir),
		DisplayName:   record.DisplayName,
		UpdatedAt:     record.UpdatedAt,
		Repos:         enrichedRepos,
		Services:      cloneServices(record.Services),
		Deliveries:    cloneDeliveries(record.Deliveries),
		GitBranch:     cloneStrPtr(gitInfo.Branch),
		IsWorktree:    gitInfo.IsWorktree,
		InheritedFrom: nil,
		InheritedName: nil,
		ConfigPath:    strPtr(configPath),
		ConfigSource:  "workspace",
	}
	proj.EnsureNonNil()
	return proj, nil
}

// RegisterProject writes `.agents/agy-runner.json` and the local cache record for workspacePath.
func (s *Store) RegisterProject(
	workspacePath, displayName string,
	repos []model.RepoSpec,
	services []model.ServiceSpec,
	deliveries []model.DeliverySpec,
) (*model.Project, error) {
	normalized := paths.NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return nil, errors.New("workspacePath is required")
	}
	projectID := paths.ComputeProjectID(normalized)
	gitInfo := paths.ResolveGitInfo(normalized)
	if strings.TrimSpace(displayName) == "" {
		displayName = filepath.Base(normalized)
		if displayName == "" || displayName == "." {
			displayName = normalized
		}
	}
	return s.persistWorkspaceAndCache(normalized, projectID, gitInfo, displayName, repos, services, deliveries)
}

// UpsertService inserts or updates a service specification.
func (s *Store) UpsertService(workspacePath string, spec model.ServiceSpec) (*model.Project, error) {
	if strings.TrimSpace(spec.ID) == "" {
		return nil, errors.New("item with a valid id is required")
	}
	return s.upsertItem(workspacePath, "service", &spec, nil)
}

// UpsertDelivery inserts or updates a delivery specification.
func (s *Store) UpsertDelivery(workspacePath string, spec model.DeliverySpec) (*model.Project, error) {
	if strings.TrimSpace(spec.ID) == "" {
		return nil, errors.New("item with a valid id is required")
	}
	spec.EnsureNonNil()
	return s.upsertItem(workspacePath, "delivery", nil, &spec)
}

func (s *Store) upsertItem(workspacePath, kind string, svcSpec *model.ServiceSpec, delSpec *model.DeliverySpec) (*model.Project, error) {
	normalized := paths.NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return nil, errors.New("workspacePath is required")
	}
	itemID := ""
	itemRepo := ""
	itemCwd := ""
	if kind == "service" {
		itemID = svcSpec.ID
		itemRepo = strings.TrimSpace(svcSpec.Repo)
		itemCwd = svcSpec.Cwd
	} else {
		itemID = delSpec.ID
		itemRepo = strings.TrimSpace(delSpec.Repo)
		itemCwd = delSpec.Cwd
	}

	projectID := paths.ComputeProjectID(normalized)
	gitInfo := paths.ResolveGitInfo(normalized)
	existingPortable := s.readPortableConfig(normalized)
	var fallbackView *model.Project
	if existingPortable != nil {
		fallbackView = &model.Project{
			DisplayName:  existingPortable.displayName,
			Repos:        existingPortable.repos,
			Services:     existingPortable.services,
			Deliveries:   existingPortable.deliveries,
			ConfigSource: "workspace",
		}
	} else if exact := s.readRecordFile(s.projectFilePath(projectID)); exact != nil {
		fallbackView = &model.Project{
			DisplayName:  exact.DisplayName,
			Repos:        exact.Repos,
			Services:     exact.Services,
			Deliveries:   exact.Deliveries,
			ConfigSource: "local-cache",
		}
	} else {
		fallbackView = s.GetProject(normalized)
	}

	// Update child portable config directly when workspace is multi-repo-discovered.
	if existingPortable == nil && fallbackView != nil && fallbackView.ConfigSource == "multi-repo-discovered" {
		targetRepo := itemRepo
		if targetRepo == "" {
			if kind == "service" {
				for _, entry := range fallbackView.Services {
					if entry.ID == itemID && strings.TrimSpace(entry.Repo) != "" {
						targetRepo = strings.TrimSpace(entry.Repo)
						break
					}
				}
			} else {
				for _, entry := range fallbackView.Deliveries {
					if entry.ID == itemID && strings.TrimSpace(entry.Repo) != "" {
						targetRepo = strings.TrimSpace(entry.Repo)
						break
					}
				}
			}
		}

		if targetRepo != "" {
			childRoot := filepath.Join(normalized, targetRepo)
			if abs, err := filepath.Abs(childRoot); err == nil {
				childRoot = abs
			}
			if paths.IsPathInsideDir(normalized, childRoot) && !paths.IsPathEqual(normalized, childRoot) {
				if childPortable := s.readPortableConfig(childRoot); childPortable != nil {
					childServices := cloneServices(childPortable.services)
					childDeliveries := cloneDeliveries(childPortable.deliveries)
					repoPrefix := targetRepo + ":"
					rawID := strings.TrimPrefix(itemID, repoPrefix)
					strippedCwd, hasCwd := stripChildCwdPrefix(targetRepo, itemCwd)

					if kind == "service" {
						cleaned := *svcSpec
						cleaned.ID = rawID
						if cleaned.Repo == targetRepo {
							cleaned.Repo = ""
						}
						idx := -1
						for i, entry := range childServices {
							if entry.ID == rawID {
								idx = i
								break
							}
						}
						if hasCwd {
							if strippedCwd == "." && idx >= 0 && childServices[idx].Cwd == "" {
								cleaned.Cwd = ""
							} else {
								cleaned.Cwd = strippedCwd
							}
						}
						if idx >= 0 {
							childServices[idx] = mergeService(childServices[idx], cleaned)
						} else {
							childServices = append(childServices, cleaned)
						}
					} else {
						cleaned := *delSpec
						cleaned.ID = rawID
						cleaned.EnsureNonNil()
						if cleaned.Repo == targetRepo {
							cleaned.Repo = ""
						}
						idx := -1
						for i, entry := range childDeliveries {
							if entry.ID == rawID {
								idx = i
								break
							}
						}
						if hasCwd {
							if strippedCwd == "." && idx >= 0 && childDeliveries[idx].Cwd == "" {
								cleaned.Cwd = ""
							} else {
								cleaned.Cwd = strippedCwd
							}
						}
						if idx >= 0 {
							childDeliveries[idx] = mergeDelivery(childDeliveries[idx], cleaned)
						} else {
							childDeliveries = append(childDeliveries, cleaned)
						}
					}

					payload := buildPortablePayload(childPortable.displayName, childPortable.repos, childServices, childDeliveries)
					if err := paths.WriteJSONAtomic(childPortable.configPath, payload, 0o644); err != nil {
						return nil, err
					}
					s.invalidatePortable(childPortable.configPath)
					return s.GetProject(normalized), nil
				}
			}
		}
	}

	displayName := filepath.Base(normalized)
	if displayName == "" || displayName == "." {
		displayName = normalized
	}
	var repos []model.RepoSpec
	services := []model.ServiceSpec{}
	deliveries := []model.DeliverySpec{}
	if fallbackView != nil {
		if fallbackView.DisplayName != "" {
			displayName = fallbackView.DisplayName
		}
		repos = normalizeRepos(fallbackView.Repos)
		services = cloneServices(fallbackView.Services)
		deliveries = cloneDeliveries(fallbackView.Deliveries)
	}

	if kind == "service" {
		idx := -1
		for i, entry := range services {
			if entry.ID == itemID {
				idx = i
				break
			}
		}
		if idx >= 0 {
			services[idx] = mergeService(services[idx], *svcSpec)
		} else {
			services = append(services, *svcSpec)
		}
	} else {
		idx := -1
		for i, entry := range deliveries {
			if entry.ID == itemID {
				idx = i
				break
			}
		}
		if idx >= 0 {
			deliveries[idx] = mergeDelivery(deliveries[idx], *delSpec)
		} else {
			deliveries = append(deliveries, *delSpec)
		}
	}

	return s.persistWorkspaceAndCache(normalized, projectID, gitInfo, displayName, repos, services, deliveries)
}

func mergeService(existing, patch model.ServiceSpec) model.ServiceSpec {
	out := existing
	out.ID = patch.ID
	if patch.Name != "" {
		out.Name = patch.Name
	}
	if patch.Command != "" {
		out.Command = patch.Command
	}
	if patch.Cwd != "" {
		out.Cwd = patch.Cwd
	}
	if patch.Repo != "" {
		out.Repo = patch.Repo
	}
	if patch.AutoStart != nil {
		out.AutoStart = cloneBoolPtr(patch.AutoStart)
	}
	if patch.StopCommand != "" {
		out.StopCommand = patch.StopCommand
	}
	if patch.ExpectedPort != nil {
		out.ExpectedPort = cloneIntPtr(patch.ExpectedPort)
	}
	if patch.Protocol != "" {
		out.Protocol = patch.Protocol
	}
	if patch.HealthPath != "" {
		out.HealthPath = patch.HealthPath
	}
	if patch.URLTemplate != "" {
		out.URLTemplate = patch.URLTemplate
	}
	if patch.Env != nil {
		out.Env = cloneStringMap(patch.Env)
	}
	if patch.DependsOn != nil {
		out.DependsOn = cloneStringSlice(patch.DependsOn, false)
	}
	return out
}

func mergeDelivery(existing, patch model.DeliverySpec) model.DeliverySpec {
	out := existing
	out.ID = patch.ID
	if patch.Name != "" {
		out.Name = patch.Name
	}
	if patch.Command != "" {
		out.Command = patch.Command
	}
	if patch.Cwd != "" {
		out.Cwd = patch.Cwd
	}
	if patch.Repo != "" {
		out.Repo = patch.Repo
	}
	if patch.ArtifactPatterns != nil {
		out.ArtifactPatterns = cloneStringSlice(patch.ArtifactPatterns, true)
	}
	if patch.Env != nil {
		out.Env = cloneStringMap(patch.Env)
	}
	if patch.NotifyOnFinish != nil {
		out.NotifyOnFinish = cloneBoolPtr(patch.NotifyOnFinish)
	}
	if patch.PostActions != nil {
		actions := make([]model.PostActionSpec, len(patch.PostActions))
		copy(actions, patch.PostActions)
		out.PostActions = actions
	}
	out.EnsureNonNil()
	return out
}

// RemoveItem removes a service or delivery matching itemID from workspacePath.
func (s *Store) RemoveItem(workspacePath, itemID string) (*model.Project, error) {
	normalized := paths.NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return nil, errors.New("workspacePath is required")
	}
	projectID := paths.ComputeProjectID(normalized)

	var (
		displayName string
		repos       []model.RepoSpec
		services    []model.ServiceSpec
		deliveries  []model.DeliverySpec
		found       bool
	)
	if portable := s.readPortableConfig(normalized); portable != nil {
		found = true
		displayName = portable.displayName
		repos = portable.repos
		services = portable.services
		deliveries = portable.deliveries
	} else if exact := s.readRecordFile(s.projectFilePath(projectID)); exact != nil {
		found = true
		displayName = exact.DisplayName
		repos = exact.Repos
		services = exact.Services
		deliveries = exact.Deliveries
	}
	if !found {
		return nil, nil
	}

	gitInfo := paths.ResolveGitInfo(normalized)
	if displayName == "" {
		displayName = filepath.Base(normalized)
		if displayName == "" || displayName == "." {
			displayName = normalized
		}
	}
	nextServices := make([]model.ServiceSpec, 0, len(services))
	for _, svc := range services {
		if svc.ID != itemID {
			nextServices = append(nextServices, svc)
		}
	}
	nextDeliveries := make([]model.DeliverySpec, 0, len(deliveries))
	for _, del := range deliveries {
		if del.ID != itemID {
			nextDeliveries = append(nextDeliveries, del)
		}
	}
	return s.persistWorkspaceAndCache(normalized, projectID, gitInfo, displayName, normalizeRepos(repos), nextServices, nextDeliveries)
}
