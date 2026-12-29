# AGY Runner Go Rewrite Design Spec

Date: 2026-12-29
Branch: `feat/go-rewrite`
Status: Approved (Wave 1 Foundation & Contract)

## 1. Intent & Why

On Windows, the existing Node.js implementation of AGY Runner suffers from severe status-refresh latency on multi-repo workspaces.

### Baseline Benchmark (`HSWL-ALL`)
Workspace: 6 repositories (`ToTalk`, `yudao-cloud`, `h5-group`, `xzg-mini-app`, `admin-vben-frontend`, `staff_mini_app`), 15 services, 13 expected ports.

| Metric | Measured Baseline |
| --- | --- |
| First `getMultiRootProjectView` | **7,421 ms** |
| Immediate second `getMultiRootProjectView` | **7,323 ms** (0% cache hit) |
| Target cold scan | `< 50 ms` (stretch goal `< 10 ms`) |
| Target cached read | `< 2 ms` |
| Windows child processes per scan | `0` (`netstat`/`powershell.exe` eliminated) |

### Root Causes
1. **Serial child-process spawning on Windows:** 13 serial `netstat -ano -p tcp` calls + 4 serial `powershell.exe -Command "Get-CimInstance Win32_Process ..."` calls per refresh cycle.
2. **Broken cache TTL:** `LSOF_TTL_MS = 1500ms < 7421ms`, so every entry expired before the scan even finished, producing a 0% cache hit rate.
3. **Duplicate offline scan on timeout:** Powertools slot worker uses a 3s daemon RPC timeout; when the daemon takes 7.4s, the worker falls back to running a second duplicate offline scan in-process.
4. **Wasted `/api/events` work:** On the 20s long-poll timeout (`changed == false`), the server still recomputed the full `ProjectView`.
5. **Uncached disk I/O:** `.agents/agy-runner.json` and `.git/HEAD` were re-read from disk repeatedly on every repo/service check.
6. **Inaccurate Windows process attribution:** `Win32_Process` only exposes `CommandLine`, not the true OS working directory. Services like `java.exe` launched without the workspace path in their command line were misclassified as `conflict` instead of `same-project` / `sibling-worktree`.

## 2. Approaches Considered

| Approach | Summary | Decision |
| --- | --- | --- |
| A. Patch Node.js | Batch `netstat` + one PowerShell call + longer TTL | Rejected: still spawns `powershell.exe` (~300–600ms), still lacks real PEB CWD for `java.exe`, and keeps high Node runtime overhead per helper. |
| B. Hybrid Node + Native Addon | N-API/C++ addon for Win32 APIs | Rejected: toolchain friction (`node-gyp`, MSVC), distribution complexity across macOS/Windows/Linux, dual build/test pipelines. |
| C. Single-Binary Go Rewrite (stdlib only) | One Go binary with subcommands (`serve`, `mcp`, `slot`), native Win32 syscalls via `syscall`/`unsafe`, zero external dependencies | **Chosen**: single static binary, sub-10ms native `GetExtendedTcpTable` + PEB CWD reads on Windows, true concurrency + singleflight caching, trivial cross-platform builds with zero `go.sum` downloads. |

## 3. Architecture

### Repository Layout
```text
cmd/agy-runner/main.go               # Unified entrypoint: serve (default) | mcp | slot
internal/model/
  types.go                           # Shared JSON DTOs and runtime structs (exact camelCase contract)
  interfaces.go                      # Core subsystem interfaces
internal/paths/                      # Path normalization, SHA-1 project IDs, git/worktree discovery, mtime cache
internal/registry/                   # .agents/agy-runner.json + local cache + multi-repo discovery (mtime-validated)
internal/uiprefs/                    # Per-project UI preferences store (atomic JSON writes)
internal/envloader/                  # .env / .env.local parser, PATH consolidation, Unix login shell PATH cache
internal/portprobe/
  probe_windows.go                   # Native GetExtendedTcpTable (IPv4+IPv6) + PEB CurrentDirectory/CommandLine
  probe_unix.go                      # Batched single lsof snapshot (listeners + CWDs)
  probe_common.go                    # Snapshot cache, singleflight, URL extraction, readiness probe, termination
internal/artifact/                   # Glob matching, mtime verification, dir/bundle size stats, post-actions
internal/preview/                    # Local static file HTTP preview servers (path traversal safe, SPA fallback)
internal/ai/                         # Register/sync/fix prompt builders + 3-tier dispatch (agentapi / Connect RPC / modal)
internal/demo/                       # Interactive 6-scenario demo controller
internal/procman/                    # Process lifecycle, ring buffer logs, port reconciliation, multi-root aggregation
internal/server/                     # Sidecar + Standalone HTTP server, internal loopback daemon API, /api/events
internal/mcp/                        # Dual-framing (Content-Length + NDJSON) MCP stdio server (8 tools)
internal/slot/                       # Powertools UI Slots v1 NDJSON handler
bin/launch.mjs                       # Thin Node shim delegating to prebuilt Go binary (or fallback info)
sidecars/runner/powertools-slot-provider.mjs  # Thin Node wrapper spawning `agy-runner slot` (required because agy-powertools hardcodes `node` for slot workers)
```

### Static Assets & Unchanged Contracts
The following files remain unchanged by the Go rewrite:
- `sidecars/runner/public/*` (`index.html`, `styles.css`, `app.js`)
- `assets/logo.svg`
- `plugin.json`
- `powertools-slots.json`
- `rules/AGENTS.md`
- `skills/agy-runner/SKILL.md`
- `.agents/agy-runner.json`

### Zero External Dependencies
- Only Go standard library packages are permitted (`syscall`, `unsafe`, `net/http`, `os/exec`, `encoding/json`, `sync`, `crypto/sha1`, `crypto/rand`, `crypto/subtle`, `context`, `time`, etc.).
- No `go.sum` or third-party modules.
- Toolchain pinned via `.mise.toml` (`go = "1.27.4"`); `go.mod` specifies `go 1.24` for broad compatibility.

## 4. Platform-Native Port & Process Inspection

### Windows (`internal/portprobe/probe_windows.go`)
Zero child processes (`netstat`, `powershell.exe`, `wmic`) during inspection:

1. **Listening sockets via `iphlpapi.dll!GetExtendedTcpTable`:**
   - Call twice for `AF_INET` (`TCP_TABLE_OWNER_PID_LISTENER`) and twice for `AF_INET6` (`TCP_TABLE_OWNER_PID_LISTENER`) — first call obtains buffer size, second fills `MIB_TCPTABLE_OWNER_PID` / `MIB_TCP6TABLE_OWNER_PID`.
   - Convert network-order port bytes (`ntohs`) and collect unique `(port, pid, family)` listeners into a single `PortSnapshot`.
   - Loopback/wildcard addresses (`0.0.0.0`, `127.0.0.1`, `::`, `::1`) are preserved cleanly for owner matching.

2. **Real process CWD & CommandLine via PEB (`ntdll.dll` + `kernel32.dll`):**
   - For each unique PID owning a listener of interest (deduplicated across ports):
     - `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_VM_READ, false, pid)` (fallback to `PROCESS_QUERY_LIMITED_INFORMATION` for image name if VM read is denied).
     - `QueryFullProcessImageNameW` for executable name/basename (e.g. `java.exe`, `node.exe`).
     - `NtQueryInformationProcess(ProcessBasicInformation)` to obtain `PebBaseAddress`.
     - `ReadProcessMemory` to read `PEB.ProcessParameters` (offset `0x20` on amd64).
     - `ReadProcessMemory` to read `RTL_USER_PROCESS_PARAMETERS.CurrentDirectory.DosPath` (offset `0x38` on amd64) and `CommandLine` (offset `0x70` on amd64) as `UNICODE_STRING` structs.
     - Decode UTF-16LE buffer to Go string and normalize trailing separator.
   - **Attribution rules:**
     - Prefer real PEB `CurrentDirectory` first: if equal to or inside `workspacePath` -> `same-project`; if sharing `gitCommonDir` -> `sibling-worktree`.
     - Fallback to `CommandLine` path extraction (same logic as existing Node implementation) if PEB read is denied or CWD is outside workspace.
     - Fixes `java.exe` (and `node.exe`/`go` servers launched from a repo subdirectory) being misclassified as `conflict`.

3. **Termination on Windows:**
   - `taskkill /PID <pid> /T /F` (same tree-kill semantics as existing implementation) followed by liveness polling.

### Unix / macOS / Linux (`internal/portprobe/probe_unix.go`)
- Single batched `lsof -Pan -iTCP -sTCP:LISTEN -F pcn` call collects all TCP listeners in one process spawn.
- Single batched `lsof -a -p <pid1,pid2,...> -d cwd -F pn` call resolves CWDs for all unique listener PIDs at once.
- Termination sends `SIGTERM` to `-pid` (process group) with fallback to `pid`, waits up to `graceMs`, then `SIGKILL`.

## 5. Caching, Concurrency & Event Fast Path

1. **Port Snapshot Cache + Singleflight:**
   - A single `PortSnapshot` covers all listening ports and inspected PIDs at once.
   - Default TTL: `1500ms`–`2000ms` (effective because the snapshot itself takes `< 10ms`, unlike the 7.4s baseline).
   - Concurrent callers share an in-flight snapshot scan (stdlib singleflight pattern using `sync.Mutex` + done channel), preventing thundering herds when Sidecar UI, Powertools, and MCP poll simultaneously.
   - `forceFresh = true` bypasses the cache before starting a service or after port release.

2. **Mtime-Validated Registry & Git Caching:**
   - Cache parsed `.agents/agy-runner.json` keyed by normalized path, validated via `os.Stat` (`ModTime` + `Size`).
   - Cache `.git` / worktree resolution (`gitCommonDir`, `branch`, `isWorktree`) keyed by workspace path, validated via `HEAD` and `.git` / `commondir` stat metadata.
   - Cache `ProjectView` / `MultiRootProjectView` snapshots for rapid reads when version and port snapshot timestamp match.
   - Writes through `RegistryStore` and `UiPrefsStore` immediately invalidate affected cache entries.

3. **`/api/events` Fast Path:**
   - Long-poll waits on a broadcast version channel with timeout clamped to `[500ms, 20000ms]`.
   - When `changed == false` (timeout or abort without state mutation), return `{ ok: true, changed: false, version, demo }` **without** recomputing `ProjectView`.
   - Only recompute and include `view` when `changed == true` (or when demo state is requested with a fresh view if expected by UI; check frontend contract — wait: frontend skips updating view when `changed === false`, and omitting `view` or returning lightweight payload avoids scanning all 6 repos every 20 seconds).

## 6. Compatibility Contracts

### Project ID Hashing
- Single-root: `sha1(normalizedWorkspacePath)[:12]` (hex lowercase).
- Multi-root: `sha1("multi-root:\n" + sortedKeys.join("\n"))[:12]` where on Windows keys are lowercased before sorting (`localeCompare` / lexicographical).

### Daemon Loopback Protocol (`<dataDir>/daemon.json`)
- File written atomically with mode `0600`: `{ "port": int, "token": string, "pid": int, "startedAt": string }`.
- `POST /internal/*` with `Authorization: Bearer <token>` (constant-time compare via `crypto/subtle.ConstantTimeCompare`).
- Routes: `ping`, `get-project`, `register-project`, `upsert-item`, `remove-item`, `trigger-item`, `control-scope`, `set-view`, `list-running`, `ai-handoff`.

### Public HTTP API & Security
- Strictly bound to `127.0.0.1`.
- Allowed `Host` header: `^(127\.0\.0\.1|localhost)(:\d+)?$`.
- API routes require `POST`, matching `Origin: http://<host>`, and `Content-Type: application/json...`.
- Body limit: `1 MiB` (`413` if exceeded).
- Static whitelist: `/`, `/styles.css`, `/app.js`, `/logo.svg` (plus `/preload.js` in standalone mode).
- JSON responses include `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`.
- All slice fields in JSON DTOs are initialized to non-nil empty slices (`[]`, never `null`). Nullable scalar fields use pointers without `omitempty` where JS emits `null`.

### MCP Stdio Server (`agy-runner mcp`)
- Supports **both** `Content-Length` framing and `NDJSON` framing transparently, echoing responses in the same framing used by the request.
- Protocol version default: `2024-11-05`; echoes client-requested version on `initialize`.
- Exposes all 8 tools: `runner_get_project`, `runner_register_project`, `runner_upsert_item`, `runner_remove_item`, `runner_trigger_item`, `runner_list_running`, `runner_control_scope`, `runner_set_view`.
- Falls back to direct local store / process manager when daemon is offline.

### Powertools UI Slots v1 (`agy-runner slot`)
- Reads NDJSON requests from stdin and writes NDJSON responses to stdout.
- Thin `sidecars/runner/powertools-slot-provider.mjs` spawns `agy-runner slot` (or falls back gracefully if binary missing) because `agy-powertools` hardcodes `node` as the slot runtime.
- Exact action IDs (`open-panel`, `refresh`, `filter:service`, `filter:delivery`, `ai-register`, `start:<id>`, `stop:<id>`, `takeover:<id>`, `build:<id>`, `open-url:<id>`, `reveal:<id>`, `ai-fix:<id>`), badge tones, icons, and zh/en labels preserved.

## 7. Verification Plan

1. **Unit tests (`mise exec go@1.27.4 -- go test ./...`):**
   - `internal/paths`: normalization, Windows case/drive-letter canonicalization, SHA-1 ID parity, git worktree discovery, child git repos.
   - `internal/registry` & `internal/uiprefs`: priority order (workspace > local-cache > multi-repo-discovered > inherited), mtime invalidation, atomic writes, `ptFilter` & `setAutoStart`.
   - `internal/envloader`: `.env` parsing, quotes/escapes/comments, Windows case-insensitive `PATH` consolidation.
   - `internal/portprobe`: native Windows `GetExtendedTcpTable` + PEB CWD/CommandLine test against real spawned child process (`cmd`/Go helper in temp dir), snapshot caching, singleflight coalescing, URL extraction, readiness probe.
   - `internal/artifact`, `internal/preview`, `internal/ai`, `internal/demo`: globbing/mtime verification, traversal protection, prompt snapshots, 6-scenario transitions.
   - `internal/procman`, `internal/server`, `internal/mcp`, `internal/slot`: lifecycle/drift/conflict/dependencies, HTTP security headers & `/api/events` timeout fast path, dual-framing MCP roundtrip, Powertools slot render/action roundtrip.
2. **Race / Vet / Build:**
   - `mise exec go@1.27.4 -- go vet ./...`
   - `mise exec go@1.27.4 -- go build -o bin/agy-runner.exe ./cmd/agy-runner`
3. **Real-world Benchmark (`HSWL-ALL`):**
   - Compare cold and cached `getMultiRootProjectView` latency against the 7,421ms / 7,323ms Node baseline.
   - Verify `java.exe` / multi-repo services running from subdirectories are correctly classified as `same-project` (`running`, `external: true`) instead of `conflict`.
   - Verify zero `netstat` or `powershell.exe` child processes are spawned during refresh.
4. **End-to-End Parity:**
   - Sidecar & Standalone HTTP smoke test against existing `sidecars/runner/public/*` assets and `--demo` mode.
   - Powertools slot provider roundtrip via `sidecars/runner/powertools-slot-provider.mjs`.
   - MCP stdio roundtrip with both `NDJSON` and `Content-Length` framing.
