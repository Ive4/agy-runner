package uiprefs

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"agy-runner/internal/model"
	"agy-runner/internal/paths"
)

// Store persists per-project UI visibility and filter preferences.
type Store struct {
	dataDir string
	mu      sync.Mutex
}

var _ model.UiPrefsStore = (*Store)(nil)

// NewStore creates a UiPrefsStore rooted at dataDir (defaults to paths.ResolveDataDir()).
func NewStore(dataDir string) *Store {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = paths.ResolveDataDir()
	}
	return &Store{dataDir: dataDir}
}

// DataDir returns the backing data directory.
func (s *Store) DataDir() string {
	return s.dataDir
}

// MakeItemPrefKey combines optional repoID and itemID as "<repoId>:<itemId>" or "<itemId>".
func MakeItemPrefKey(repoID, itemID string) string {
	if repoID != "" {
		return repoID + ":" + itemID
	}
	return itemID
}

func dedupeStrings(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, val := range values {
		trimmed := strings.TrimSpace(val)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func normalizePtFilter(value *string) *string {
	if value == nil {
		return nil
	}
	if *value == "service" || *value == "delivery" {
		v := *value
		return &v
	}
	return nil
}

func deriveDefaults(project *model.Project) model.UiPrefs {
	var rawHidden []string
	var rawExcluded []string
	if project != nil {
		for _, r := range project.Repos {
			if r.DefaultHidden != nil && *r.DefaultHidden {
				rawHidden = append(rawHidden, r.ID)
			}
		}
		for _, svc := range project.Services {
			if svc.AutoStart != nil && !*svc.AutoStart {
				rawExcluded = append(rawExcluded, MakeItemPrefKey(svc.Repo, svc.ID))
			}
		}
	}
	return model.UiPrefs{
		SchemaVersion:        1,
		UpdatedAt:            nil,
		CollapsedRepos:       []string{},
		HiddenRepos:          dedupeStrings(rawHidden),
		HiddenItems:          []string{},
		StartupExcludedItems: dedupeStrings(rawExcluded),
		PtFilter:             nil,
	}
}

func removeValues(list, toRemove []string) []string {
	removeList := dedupeStrings(toRemove)
	if len(removeList) == 0 {
		return list
	}
	removeSet := make(map[string]struct{}, len(removeList))
	for _, r := range removeList {
		removeSet[r] = struct{}{}
	}
	out := make([]string, 0, len(list))
	for _, entry := range list {
		if _, drop := removeSet[entry]; !drop {
			out = append(out, entry)
		}
	}
	return out
}

func addValues(list, toAdd []string) []string {
	combined := make([]string, 0, len(list)+len(toAdd))
	combined = append(combined, list...)
	combined = append(combined, dedupeStrings(toAdd)...)
	return dedupeStrings(combined)
}

func resolveCanonicalAutoStartKey(rawKey string, project *model.Project) string {
	if strings.Contains(rawKey, ":") {
		return rawKey
	}
	if project == nil {
		return rawKey
	}
	matchIdx := -1
	matchCount := 0
	for i, svc := range project.Services {
		if svc.ID == rawKey {
			matchIdx = i
			matchCount++
		}
	}
	if matchCount == 1 && project.Services[matchIdx].Repo != "" {
		return MakeItemPrefKey(project.Services[matchIdx].Repo, project.Services[matchIdx].ID)
	}
	return rawKey
}

func removeAutoStartKey(list []string, rawKey string, project *model.Project) []string {
	isScoped := strings.Contains(rawKey, ":")
	bareIDForScoped := ""
	if isScoped && project != nil {
		colonIdx := strings.IndexByte(rawKey, ':')
		repoPart := rawKey[:colonIdx]
		idPart := rawKey[colonIdx+1:]
		matchCount := 0
		matchRepo := ""
		for _, svc := range project.Services {
			if svc.ID == idPart {
				matchCount++
				matchRepo = svc.Repo
			}
		}
		if matchCount == 1 && matchRepo == repoPart {
			bareIDForScoped = idPart
		}
	}
	out := make([]string, 0, len(list))
	for _, entry := range list {
		if entry == rawKey {
			continue
		}
		if !isScoped && strings.HasSuffix(entry, ":"+rawKey) {
			continue
		}
		if bareIDForScoped != "" && entry == bareIDForScoped {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func cloneStrings(src []string) []string {
	if len(src) == 0 {
		return []string{}
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func (s *Store) getPrefsByProjectIDLocked(projectID string, project *model.Project) model.UiPrefs {
	defaults := deriveDefaults(project)
	if strings.TrimSpace(projectID) == "" {
		return defaults
	}
	filePath := paths.ResolveUiPrefsPath(s.dataDir, projectID)

	var raw map[string]json.RawMessage
	if !paths.ReadJSONFile(filePath, &raw) || raw == nil {
		return defaults
	}

	out := defaults
	out.SchemaVersion = 1
	out.UpdatedAt = nil

	if v, ok := raw["updatedAt"]; ok && string(v) != "null" {
		var ts string
		if err := json.Unmarshal(v, &ts); err == nil {
			out.UpdatedAt = &ts
		}
	}
	if v, ok := raw["collapsedRepos"]; ok && string(v) != "null" {
		var arr []string
		if err := json.Unmarshal(v, &arr); err == nil && arr != nil {
			out.CollapsedRepos = dedupeStrings(arr)
		}
	}
	if v, ok := raw["hiddenRepos"]; ok && string(v) != "null" {
		var arr []string
		if err := json.Unmarshal(v, &arr); err == nil && arr != nil {
			out.HiddenRepos = dedupeStrings(arr)
		}
	}
	if v, ok := raw["hiddenItems"]; ok && string(v) != "null" {
		var arr []string
		if err := json.Unmarshal(v, &arr); err == nil && arr != nil {
			out.HiddenItems = dedupeStrings(arr)
		}
	}
	if v, ok := raw["startupExcludedItems"]; ok && string(v) != "null" {
		var arr []string
		if err := json.Unmarshal(v, &arr); err == nil && arr != nil {
			out.StartupExcludedItems = dedupeStrings(arr)
		}
	}
	if v, ok := raw["ptFilter"]; ok {
		if string(v) == "null" {
			out.PtFilter = nil
		} else {
			var pf string
			if err := json.Unmarshal(v, &pf); err == nil {
				out.PtFilter = normalizePtFilter(&pf)
			} else {
				out.PtFilter = nil
			}
		}
	}
	out.EnsureNonNil()
	return out
}

// GetPrefsByProjectID loads UI preferences for projectID, merging onto defaults derived from project.
func (s *Store) GetPrefsByProjectID(projectID string, project *model.Project) model.UiPrefs {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getPrefsByProjectIDLocked(projectID, project)
}

// GetPrefs loads UI preferences for workspacePath, merging onto defaults derived from project.
func (s *Store) GetPrefs(workspacePath string, project *model.Project) model.UiPrefs {
	normalized := paths.NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return deriveDefaults(project)
	}
	return s.GetPrefsByProjectID(paths.ComputeProjectID(normalized), project)
}

// UpdatePrefsByProjectID applies patch to the stored UI preferences for projectID and persists atomically.
func (s *Store) UpdatePrefsByProjectID(projectID string, patch model.UiPrefsPatch, project *model.Project) (model.UiPrefs, error) {
	if strings.TrimSpace(projectID) == "" {
		return model.NewEmptyUiPrefs(), errors.New("projectId is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	filePath := paths.ResolveUiPrefsPath(s.dataDir, projectID)
	var current model.UiPrefs
	if patch.Reset {
		current = deriveDefaults(project)
	} else {
		current = s.getPrefsByProjectIDLocked(projectID, project)
	}

	collapsedRepos := cloneStrings(current.CollapsedRepos)
	hiddenRepos := cloneStrings(current.HiddenRepos)
	hiddenItems := cloneStrings(current.HiddenItems)
	startupExcludedItems := cloneStrings(current.StartupExcludedItems)
	ptFilter := current.PtFilter

	if patch.HasCollapsedRepos || patch.CollapsedRepos != nil {
		collapsedRepos = dedupeStrings(patch.CollapsedRepos)
	}
	if patch.HasHiddenRepos || patch.HiddenRepos != nil {
		hiddenRepos = dedupeStrings(patch.HiddenRepos)
	}
	if patch.HasHiddenItems || patch.HiddenItems != nil {
		hiddenItems = dedupeStrings(patch.HiddenItems)
	}
	if patch.HasStartupExcludedItems || patch.StartupExcludedItems != nil {
		startupExcludedItems = dedupeStrings(patch.StartupExcludedItems)
	}
	if patch.HasPtFilter || patch.PtFilter != nil {
		ptFilter = normalizePtFilter(patch.PtFilter)
	}

	if patch.HasOnlyRepos || patch.OnlyRepos != nil {
		keepList := dedupeStrings(patch.OnlyRepos)
		keepSet := make(map[string]struct{}, len(keepList))
		for _, k := range keepList {
			keepSet[k] = struct{}{}
		}
		var allRepoIDs []string
		if project != nil {
			rawIDs := make([]string, 0, len(project.Repos))
			for _, r := range project.Repos {
				rawIDs = append(rawIDs, r.ID)
			}
			allRepoIDs = dedupeStrings(rawIDs)
		}
		if len(allRepoIDs) > 0 {
			nextHidden := make([]string, 0)
			for _, id := range allRepoIDs {
				if _, keep := keepSet[id]; !keep {
					nextHidden = append(nextHidden, id)
				}
			}
			hiddenRepos = nextHidden
		} else {
			nextHidden := make([]string, 0)
			for _, id := range hiddenRepos {
				if _, keep := keepSet[id]; !keep {
					nextHidden = append(nextHidden, id)
				}
			}
			hiddenRepos = nextHidden
		}
	}
	if patch.HasShowRepos || patch.ShowRepos != nil {
		hiddenRepos = removeValues(hiddenRepos, patch.ShowRepos)
	}
	if patch.HasHideRepos || patch.HideRepos != nil {
		hiddenRepos = addValues(hiddenRepos, patch.HideRepos)
	}
	if patch.HasCollapseRepos || patch.CollapseRepos != nil {
		collapsedRepos = addValues(collapsedRepos, patch.CollapseRepos)
	}
	if patch.HasExpandRepos || patch.ExpandRepos != nil {
		collapsedRepos = removeValues(collapsedRepos, patch.ExpandRepos)
	}
	if patch.HasHideItems || patch.HideItems != nil {
		hiddenItems = addValues(hiddenItems, patch.HideItems)
	}
	if patch.HasShowItems || patch.ShowItems != nil {
		hiddenItems = removeValues(hiddenItems, patch.ShowItems)
	}
	if len(patch.SetAutoStart) > 0 {
		for rawKey, enabled := range patch.SetAutoStart {
			key := strings.TrimSpace(rawKey)
			if key == "" {
				continue
			}
			if !enabled {
				canonical := resolveCanonicalAutoStartKey(key, project)
				startupExcludedItems = addValues(startupExcludedItems, []string{canonical})
			} else {
				startupExcludedItems = removeAutoStartKey(startupExcludedItems, key, project)
			}
		}
	}

	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	next := model.UiPrefs{
		SchemaVersion:        1,
		UpdatedAt:            &now,
		CollapsedRepos:       collapsedRepos,
		HiddenRepos:          hiddenRepos,
		HiddenItems:          hiddenItems,
		StartupExcludedItems: startupExcludedItems,
		PtFilter:             ptFilter,
	}
	next.EnsureNonNil()

	if err := paths.WriteJSONAtomic(filePath, next, 0o644); err != nil {
		return model.NewEmptyUiPrefs(), err
	}
	return next, nil
}

// UpdatePrefs applies patch to the stored UI preferences for workspacePath and persists atomically.
func (s *Store) UpdatePrefs(workspacePath string, patch model.UiPrefsPatch, project *model.Project) (model.UiPrefs, error) {
	normalized := paths.NormalizeWorkspacePath(workspacePath)
	if normalized == "" {
		return model.NewEmptyUiPrefs(), errors.New("workspacePath is required")
	}
	return s.UpdatePrefsByProjectID(paths.ComputeProjectID(normalized), patch, project)
}
