param(
    [string[]]$Agent = @(),
    [switch]$Project,
    [string]$Source = '',
    [string]$Ref = 'master',
    [switch]$Uninstall,
    [string]$HomeDir = '',
    [switch]$Help
)
# install.ps1 - install the "mash-sync" AI agent skill for Mash Potato (Windows PowerShell 5.1+).
#
# One-liner:
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent claude
# Local:
#   .\install\install.ps1 -Agent claude,cursor [-Project] [-Ref <git ref>] [-Source <dir>] [-Uninstall]
#
# Errors are reported with 'throw' (never 'exit') so that running it as a scriptblock
# does not close the caller's PowerShell session.

Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'

$Repo = 'NathanGdS/mash-potato'
$SkillName = 'mash-sync'
$SkillFiles = @('SKILL.md', 'references/payload.md', 'references/tests-dsl.md', 'references/scanning.md')
$ValidAgents = @('claude', 'cursor', 'codex', 'antigravity', 'gemini')

function Show-MashSyncUsage {
    $text = @'
Install the mash-sync skill (sync an API codebase into Mash Potato) for your AI coding agent.

Usage:
  install.ps1 [-Agent <names>] [-Project] [-Ref <git ref>] [-Source <dir>] [-Uninstall] [-HomeDir <dir>]

Options:
  -Agent <names>   claude | cursor | codex | antigravity | gemini | all
                   Array or comma list (-Agent claude,cursor).
                   Default: auto-detect agents from existing config dirs
                   (~\.claude, ~\.cursor, ~\.codex or ~\.agents, ~\.gemini, ~\.gemini\antigravity).
  -Project         Install into the current directory (project scope) instead of your home dir.
  -Ref <ref>       Git branch/tag/commit to download the skill from (default: master).
  -Source <dir>    Copy the skill from a local skills\mash-sync checkout instead of downloading.
  -Uninstall       Remove the mash-sync skill from the selected agents' skill dirs.
  -HomeDir <dir>   Override the home directory (also: MASH_SYNC_HOME env var).
  -Help            Show this help.

Install locations (a "mash-sync" folder is created inside each):
  agent        user (default)                         project (-Project)
  claude       ~\.claude\skills                       .claude\skills
  cursor       ~\.cursor\skills                       .cursor\skills
  codex        ~\.agents\skills and ~\.codex\skills   .agents\skills
  antigravity  ~\.gemini\antigravity\skills           .agents\skills
  gemini       ~\.gemini\skills                       .gemini\skills

Example:
  & ([scriptblock]::Create((irm https://raw.githubusercontent.com/NathanGdS/mash-potato/master/install/install.ps1))) -Agent claude
'@
    Write-Host $text
}

if ($Help) {
    Show-MashSyncUsage
    return
}

if ([string]::IsNullOrWhiteSpace($Ref)) {
    throw 'mash-sync install: -Ref must not be empty'
}

# ---- home directory --------------------------------------------------------
$homePath = $HomeDir
if ([string]::IsNullOrWhiteSpace($homePath)) { $homePath = $env:MASH_SYNC_HOME }
if ([string]::IsNullOrWhiteSpace($homePath)) { $homePath = $env:USERPROFILE }
if ([string]::IsNullOrWhiteSpace($homePath)) { $homePath = $HOME }
if (-not $Project -and [string]::IsNullOrWhiteSpace($homePath)) {
    throw 'mash-sync install: cannot determine home directory; pass -HomeDir'
}

# ---- agents ----------------------------------------------------------------
$agents = New-Object System.Collections.Generic.List[string]
function Add-MashSyncAgent([string]$name) {
    if (-not $agents.Contains($name)) { $agents.Add($name) }
}

foreach ($entry in $Agent) {
    if ($null -eq $entry) { continue }
    foreach ($raw in ($entry -split ',')) {
        $a = $raw.Trim().ToLowerInvariant()
        if ($a -eq '') { continue }
        if ($a -eq 'all') {
            foreach ($v in $ValidAgents) { Add-MashSyncAgent $v }
        }
        elseif ($ValidAgents -contains $a) {
            Add-MashSyncAgent $a
        }
        else {
            throw ("mash-sync install: unknown agent '{0}' (expected: {1}, all)" -f $a, ($ValidAgents -join ', '))
        }
    }
}

if ($agents.Count -eq 0) {
    if (Test-Path -LiteralPath (Join-Path $homePath '.claude') -PathType Container) { Add-MashSyncAgent 'claude' }
    if (Test-Path -LiteralPath (Join-Path $homePath '.cursor') -PathType Container) { Add-MashSyncAgent 'cursor' }
    if ((Test-Path -LiteralPath (Join-Path $homePath '.codex') -PathType Container) -or
        (Test-Path -LiteralPath (Join-Path $homePath '.agents') -PathType Container)) { Add-MashSyncAgent 'codex' }
    if (Test-Path -LiteralPath (Join-Path $homePath '.gemini\antigravity') -PathType Container) { Add-MashSyncAgent 'antigravity' }
    if (Test-Path -LiteralPath (Join-Path $homePath '.gemini') -PathType Container) { Add-MashSyncAgent 'gemini' }
    if ($agents.Count -eq 0) {
        Show-MashSyncUsage
        throw ("mash-sync install: no supported agent found in {0}; pass -Agent <name>" -f $homePath)
    }
    Write-Host ('Detected agents: {0}' -f ($agents -join ' '))
}

# ---- target dirs (deduped) -------------------------------------------------
if ($Project) { $base = (Get-Location).ProviderPath } else { $base = $homePath }

$targets = New-Object System.Collections.Generic.List[string]
function Add-MashSyncTarget([string]$rel) {
    $full = [System.IO.Path]::GetFullPath((Join-Path $base $rel))
    foreach ($t in $targets) {
        if ([string]::Equals($t, $full, [System.StringComparison]::OrdinalIgnoreCase)) { return }
    }
    $targets.Add($full)
}

foreach ($a in $agents) {
    if ($Project) {
        switch ($a) {
            'claude' { Add-MashSyncTarget '.claude\skills' }
            'cursor' { Add-MashSyncTarget '.cursor\skills' }
            'codex' { Add-MashSyncTarget '.agents\skills' }
            'antigravity' { Add-MashSyncTarget '.agents\skills' }
            'gemini' { Add-MashSyncTarget '.gemini\skills' }
        }
    }
    else {
        switch ($a) {
            'claude' { Add-MashSyncTarget '.claude\skills' }
            'cursor' { Add-MashSyncTarget '.cursor\skills' }
            'codex' { Add-MashSyncTarget '.agents\skills'; Add-MashSyncTarget '.codex\skills' }
            'antigravity' { Add-MashSyncTarget '.gemini\antigravity\skills' }
            'gemini' { Add-MashSyncTarget '.gemini\skills' }
        }
    }
}

# ---- uninstall -------------------------------------------------------------
if ($Uninstall) {
    $removed = 0
    foreach ($t in $targets) {
        $dest = Join-Path $t $SkillName
        if (Test-Path -LiteralPath $dest) {
            Remove-Item -LiteralPath $dest -Recurse -Force
            Write-Host ('Removed {0}' -f $dest)
            $removed++
        }
        else {
            Write-Host ('Not installed: {0}' -f $dest)
        }
    }
    Write-Host ('Uninstall complete ({0} removed).' -f $removed)
    return
}

# ---- stage, verify, install ------------------------------------------------
$tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ('mash-sync-' + [guid]::NewGuid().ToString('N'))
try {
    $stage = Join-Path $tmpDir $SkillName
    New-Item -ItemType Directory -Path (Join-Path $stage 'references') -Force | Out-Null

    if (-not [string]::IsNullOrWhiteSpace($Source)) {
        if (-not (Test-Path -LiteralPath $Source -PathType Container)) {
            throw ('mash-sync install: -Source directory not found: {0}' -f $Source)
        }
        Write-Host ('Copying skill from {0}' -f $Source)
        foreach ($f in $SkillFiles) {
            $src = Join-Path $Source $f
            if (-not (Test-Path -LiteralPath $src -PathType Leaf)) {
                throw ('mash-sync install: missing file in source: {0}' -f $src)
            }
            Copy-Item -LiteralPath $src -Destination (Join-Path $stage $f) -Force
        }
    }
    else {
        # raw.githubusercontent.com requires TLS 1.2; PS 5.1 may default to older protocols.
        try {
            [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
        }
        catch { }
        $rawBase = 'https://raw.githubusercontent.com/{0}/{1}/skills/{2}' -f $Repo, $Ref, $SkillName
        Write-Host ('Downloading skill from {0}' -f $rawBase)
        $oldProgress = $ProgressPreference
        $ProgressPreference = 'SilentlyContinue'
        try {
            foreach ($f in $SkillFiles) {
                $url = '{0}/{1}' -f $rawBase, $f
                try {
                    Invoke-WebRequest -Uri $url -OutFile (Join-Path $stage $f) -UseBasicParsing
                }
                catch {
                    throw ('mash-sync install: download failed: {0} ({1}) - nothing was installed' -f $url, $_.Exception.Message)
                }
            }
        }
        finally {
            $ProgressPreference = $oldProgress
        }
    }

    foreach ($f in $SkillFiles) {
        $p = Join-Path $stage $f
        if (-not (Test-Path -LiteralPath $p -PathType Leaf) -or (Get-Item -LiteralPath $p).Length -eq 0) {
            throw ('mash-sync install: skill file is missing or empty: {0} - nothing was installed' -f $f)
        }
    }
    $firstLine = (Get-Content -LiteralPath (Join-Path $stage 'SKILL.md') -TotalCount 1)
    if ($null -eq $firstLine -or $firstLine.Trim() -ne '---') {
        throw "mash-sync install: SKILL.md does not start with '---' front matter - nothing was installed"
    }

    foreach ($t in $targets) {
        $dest = Join-Path $t $SkillName
        $tmpDest = Join-Path $t ('.' + $SkillName + '.tmp.' + $PID)
        New-Item -ItemType Directory -Path $t -Force | Out-Null
        if (Test-Path -LiteralPath $tmpDest) { Remove-Item -LiteralPath $tmpDest -Recurse -Force }
        try {
            Copy-Item -LiteralPath $stage -Destination $tmpDest -Recurse -Force
        }
        catch {
            if (Test-Path -LiteralPath $tmpDest) { Remove-Item -LiteralPath $tmpDest -Recurse -Force }
            throw ('mash-sync install: failed to copy skill into {0}: {1}' -f $t, $_.Exception.Message)
        }
        if (Test-Path -LiteralPath $dest) { Remove-Item -LiteralPath $dest -Recurse -Force }
        Move-Item -LiteralPath $tmpDest -Destination $dest
        Write-Host ('Installed {0}' -f $dest)
    }
}
finally {
    if (Test-Path -LiteralPath $tmpDir) { Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue }
}

Write-Host ''
Write-Host ('mash-sync installed for: {0}' -f ($agents -join ' '))
Write-Host 'Next step: open Mash Potato, then ask your agent: "sync this API into Mash Potato"'
