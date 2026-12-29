$ErrorActionPreference = 'Stop'

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$TargetDir = Join-Path $env:USERPROFILE '.gemini\config\plugins\agy-runner'
$BinDir = Join-Path $ScriptDir 'bin'
$BinPath = Join-Path $BinDir 'agy-runner.exe'

if (-not (Test-Path -LiteralPath $BinDir)) {
  New-Item -ItemType Directory -Path $BinDir -Force | Out-Null
}

Write-Host "Building agy-runner.exe ..."
Push-Location $ScriptDir
try {
  $hasWorkingGo = $false
  if (Get-Command go -ErrorAction SilentlyContinue) {
    & go version *> $null
    if ($LASTEXITCODE -eq 0) {
      $hasWorkingGo = $true
    }
  }
  if ($hasWorkingGo) {
    & go build -trimpath -ldflags="-s -w" -o $BinPath ./cmd/agy-runner
  } elseif (Get-Command mise -ErrorAction SilentlyContinue) {
    & mise exec go@1.27.4 -- go build -trimpath -ldflags="-s -w" -o $BinPath ./cmd/agy-runner
  } else {
    throw 'Go toolchain not found (install Go or mise).'
  }
  if ($LASTEXITCODE -ne 0) {
    throw "go build failed with exit code $LASTEXITCODE"
  }
} finally {
  Pop-Location
}

Write-Host "Installing agy-runner to $TargetDir ..."
if (-not (Test-Path -LiteralPath $TargetDir)) {
  New-Item -ItemType Directory -Path $TargetDir -Force | Out-Null
}

# Clean any unlocked stale .old binaries and rename-swap an in-use agy-runner.exe
# so Windows allows updating without killing active Antigravity MCP/sidecar processes.
$TargetBinDir = Join-Path $TargetDir 'bin'
$TargetBinPath = Join-Path $TargetBinDir 'agy-runner.exe'
$MovedOldBin = $null
if (Test-Path -LiteralPath $TargetBinDir) {
  Get-ChildItem -LiteralPath $TargetBinDir -Filter 'agy-runner.exe.*.old' -ErrorAction SilentlyContinue | ForEach-Object {
    Remove-Item -LiteralPath $_.FullName -Force -ErrorAction SilentlyContinue
  }
  if (Test-Path -LiteralPath $TargetBinPath) {
    $Stamp = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
    $CandidateOld = Join-Path $TargetBinDir "agy-runner.exe.$Stamp.old"
    Move-Item -LiteralPath $TargetBinPath -Destination $CandidateOld -Force
    $MovedOldBin = $CandidateOld
  }
}

# Sync runtime plugin payload without touching user plugin_data or dev/source files.
# bin/agy-runner.exe IS included in the mirrored payload.
$ExcludedDirs = @('.git', 'node_modules', 'test', '.worktrees', 'cmd', 'internal', 'src', 'mcp')
$ExcludedFiles = @('.sidecar.pid', '.DS_Store', 'go.mod', 'go.sum', '*.go', 'agy-runner.exe.*.old')

$RobocopyArgs = @(
  $ScriptDir,
  $TargetDir,
  '/MIR',
  '/NFL', '/NDL', '/NJH', '/NJS', '/NP',
  '/R:2', '/W:1',
  '/XD'
) + $ExcludedDirs + @('/XF') + $ExcludedFiles

& robocopy @RobocopyArgs | Out-Null
$Code = $LASTEXITCODE
if ($Code -ge 8) {
  if ($MovedOldBin -and (Test-Path -LiteralPath $MovedOldBin) -and -not (Test-Path -LiteralPath $TargetBinPath)) {
    Move-Item -LiteralPath $MovedOldBin -Destination $TargetBinPath -Force -ErrorAction SilentlyContinue
  }
  throw "robocopy failed with exit code $Code while syncing to $TargetDir"
}

if ($MovedOldBin -and (Test-Path -LiteralPath $MovedOldBin)) {
  Remove-Item -LiteralPath $MovedOldBin -Force -ErrorAction SilentlyContinue
}

Write-Host 'Installed agy-runner successfully.'
Write-Host "Open Antigravity Customizations to verify 'AGY Runner' is enabled, then reload/restart Antigravity so the updated sidecar and Powertools slot worker take effect."
