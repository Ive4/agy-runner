$ErrorActionPreference = 'Stop'

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$TargetDir = Join-Path $env:USERPROFILE '.gemini\config\plugins\agy-runner'

Write-Host "Installing agy-runner to $TargetDir ..."
if (-not (Test-Path -LiteralPath $TargetDir)) {
  New-Item -ItemType Directory -Path $TargetDir -Force | Out-Null
}

# Sync plugin files without touching user plugin_data or dev/test metadata.
$ExcludedDirs = @('.git', 'node_modules', 'test', '.worktrees')
$ExcludedFiles = @('.sidecar.pid', '.DS_Store')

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
  throw "robocopy failed with exit code $Code while syncing to $TargetDir"
}

Write-Host 'Installed agy-runner successfully.'
Write-Host "Open Antigravity Customizations to verify 'AGY Runner' is enabled, then reload/restart Antigravity so the updated sidecar and Powertools slot worker take effect."
