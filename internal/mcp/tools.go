package mcp

// ToolDef describes an MCP tool definition returned by tools/list.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func repoSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": true,
		"required":             []string{"id", "name", "path"},
		"properties": map[string]any{
			"id":            map[string]any{"type": "string", "description": "Stable identifier for the repo/subproject (e.g. web-client)."},
			"name":          map[string]any{"type": "string", "description": "Short display name."},
			"path":          map[string]any{"type": "string", "description": "Path relative to workspacePath (e.g. apps/web-client or web-client)."},
			"defaultHidden": map[string]any{"type": "boolean", "description": "Optional: hide this repo by default on first open."},
		},
	}
}

func serviceSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": true,
		"required":             []string{"id", "name", "command"},
		"properties": map[string]any{
			"id":           map[string]any{"type": "string", "description": "Stable identifier for the service (e.g. web, api)."},
			"name":         map[string]any{"type": "string", "description": "Short display name (e.g. Frontend, API)."},
			"command":      map[string]any{"type": "string", "description": "Shell command to launch the persistent service."},
			"cwd":          map[string]any{"type": "string", "description": "Working directory relative to workspacePath or absolute."},
			"repo":         map[string]any{"type": "string", "description": "Optional owning repo.id for multi-repo grouping."},
			"autoStart":    map[string]any{"type": "boolean", "description": "Whether this service starts with start_visible/repo start (default true)."},
			"stopCommand":  map[string]any{"type": "string", "description": "Optional custom stop command if signals are insufficient."},
			"expectedPort": map[string]any{"type": "number", "description": "Expected TCP/HTTP port."},
			"protocol":     map[string]any{"type": "string", "enum": []string{"http", "tcp"}, "description": "Readiness probe protocol."},
			"healthPath":   map[string]any{"type": "string", "description": "Optional HTTP readiness probe path (default /)."},
			"urlTemplate":  map[string]any{"type": "string", "description": "Optional URL template (default http://localhost:{port})."},
			"env":          map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
			"dependsOn":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
	}
}

func deliverySchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": true,
		"required":             []string{"id", "name", "command", "artifactPatterns"},
		"properties": map[string]any{
			"id":      map[string]any{"type": "string", "description": "Stable identifier for the delivery item (e.g. macos-dmg)."},
			"name":    map[string]any{"type": "string", "description": "Short display name (e.g. DMG, Web Dist)."},
			"command": map[string]any{"type": "string", "description": "Shell command that builds the deliverable artifact."},
			"cwd":     map[string]any{"type": "string", "description": "Working directory relative to workspacePath or absolute."},
			"repo":    map[string]any{"type": "string", "description": "Optional owning repo.id for multi-repo grouping."},
			"artifactPatterns": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Relative or absolute paths/globs verified by fresh mtime after build.",
			},
			"env":            map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
			"notifyOnFinish": map[string]any{"type": "boolean"},
			"postActions": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": true,
					"required":             []string{"id", "label", "kind"},
					"properties": map[string]any{
						"id":      map[string]any{"type": "string"},
						"label":   map[string]any{"type": "string", "description": "Minimalist button label (e.g. 安装, 预览, 打开)."},
						"kind":    map[string]any{"type": "string", "enum": []string{"install_macos_app", "preview_static", "open_file", "custom_command"}},
						"target":  map[string]any{"type": "string"},
						"command": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
}

// MCPTools lists all 8 AGY Runner MCP tools with exact schemas and descriptions.
var MCPTools = []ToolDef{
	{
		Name:        "runner_get_project",
		Description: "Read a project registration (including Git Worktree inheritance) and live runtime view.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"workspacePath"},
			"properties": map[string]any{
				"workspacePath": map[string]any{"type": "string", "description": "Project root directory or file:// URI."},
			},
		},
	},
	{
		Name:        "runner_register_project",
		Description: "Register or overwrite a project with its persistent services and build deliverables.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"workspacePath"},
			"properties": map[string]any{
				"workspacePath": map[string]any{"type": "string", "description": "Project root directory or file:// URI."},
				"displayName":   map[string]any{"type": "string", "description": "Human-readable project name."},
				"repos":         map[string]any{"type": "array", "items": repoSchema(), "description": "Optional multi-repo or monorepo logical subproject groups."},
				"services":      map[string]any{"type": "array", "items": serviceSchema()},
				"deliveries":    map[string]any{"type": "array", "items": deliverySchema()},
			},
		},
	},
	{
		Name:        "runner_upsert_item",
		Description: "Create or update a single service or delivery item in a project registry.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"workspacePath", "kind", "item"},
			"properties": map[string]any{
				"workspacePath": map[string]any{"type": "string", "description": "Project root directory or file:// URI."},
				"kind":          map[string]any{"type": "string", "enum": []string{"service", "delivery"}},
				"item": map[string]any{
					"type":                 "object",
					"description":          "ServiceSpec (when kind=service) or DeliverySpec (when kind=delivery).",
					"additionalProperties": true,
				},
			},
		},
	},
	{
		Name:        "runner_remove_item",
		Description: "Remove an obsolete service or delivery item from a project registry.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"workspacePath", "itemId"},
			"properties": map[string]any{
				"workspacePath": map[string]any{"type": "string", "description": "Project root directory or file:// URI."},
				"itemId":        map[string]any{"type": "string", "description": "Identifier of the service or delivery to remove."},
			},
		},
	},
	{
		Name:        "runner_trigger_item",
		Description: "Trigger a service or delivery action (start, stop, restart, build, release_and_start).",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"workspacePath", "itemId", "action"},
			"properties": map[string]any{
				"workspacePath": map[string]any{"type": "string", "description": "Project root directory or file:// URI."},
				"itemId":        map[string]any{"type": "string", "description": "Identifier of the service or delivery item."},
				"action":        map[string]any{"type": "string", "enum": []string{"start", "stop", "restart", "build", "release_and_start"}},
			},
		},
	},
	{
		Name:        "runner_list_running",
		Description: "List background services currently running across all projects.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"excludeWorkspacePath": map[string]any{"type": "string", "description": "Optional workspace path to exclude."},
			},
		},
	},
	{
		Name:        "runner_control_scope",
		Description: "Batch-control services by visibility or repo scope (start_visible, stop_visible, start_repos, stop_repos, restart_repos, stop_all_global).",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"workspacePath", "action"},
			"properties": map[string]any{
				"workspacePath": map[string]any{"type": "string", "description": "Project root directory or file:// URI."},
				"action":        map[string]any{"type": "string", "enum": []string{"start_visible", "stop_visible", "start_repos", "stop_repos", "restart_repos", "stop_all_global"}},
				"repoIds": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Target repo IDs (used for start_repos, stop_repos, restart_repos).",
				},
				"respectAutoStart": map[string]any{"type": "boolean", "description": "Skip services excluded from auto-start (default true)."},
				"forceReleasePort": map[string]any{"type": "boolean", "description": "Force-release conflicting ports before starting (default false)."},
			},
		},
	},
	{
		Name:        "runner_set_view",
		Description: "Update local UI view preferences (visible/hidden/collapsed repos, auto-start overrides, or reset) and sync Sidecar + Powertools.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"workspacePath"},
			"properties": map[string]any{
				"workspacePath": map[string]any{"type": "string", "description": "Project root directory or file:// URI."},
				"onlyRepos":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Show only these repo IDs and hide all others."},
				"showRepos":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Unhide these repo IDs."},
				"hideRepos":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Hide these repo IDs."},
				"collapseRepos": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Collapse these repo IDs."},
				"expandRepos":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Expand these repo IDs."},
				"setAutoStart": map[string]any{
					"type":                 "object",
					"additionalProperties": map[string]any{"type": "boolean"},
					"description":          "Map of item key (`repoId:itemId` or `itemId`) to boolean auto-start participation.",
				},
				"reset": map[string]any{"type": "boolean", "description": "Reset local UI preferences to project defaults."},
			},
		},
	},
}
