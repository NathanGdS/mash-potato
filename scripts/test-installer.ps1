<#
.SYNOPSIS
  Exercises the NSIS installer the way the in-app updater runs it.

.DESCRIPTION
  Run on a disposable Windows machine with administrator rights (CI): it
  installs into a temporary folder and uninstalls at the end.

  1. Fresh silent install into a folder with a space (/D= must be unquoted).
  2. Update install with /WAITPID=<pid>: the installer must wait for that
     process to exit, and must not recreate a desktop shortcut the user removed.
  3. Update install with /RELAUNCH: the app must be started again.
#>
param(
  [Parameter(Mandatory = $true)][string]$Installer
)

$ErrorActionPreference = 'Stop'
$Installer = (Resolve-Path $Installer).Path
$dir = Join-Path $env:RUNNER_TEMP 'mash potato install test'
$exe = Join-Path $dir 'mash-potato.exe'
$shortcut = Join-Path ([Environment]::GetFolderPath('CommonDesktopDirectory')) 'Mash Potato.lnk'

function Invoke-Setup([string]$arguments) {
  $p = Start-Process -FilePath $Installer -ArgumentList $arguments -Wait -PassThru
  if ($p.ExitCode -ne 0) { throw "installer exited with $($p.ExitCode) ($arguments)" }
}

function Assert([bool]$condition, [string]$message) {
  if (-not $condition) { throw "FAILED: $message" }
  Write-Host "ok - $message"
}

# 1. Fresh install
Invoke-Setup "/S /D=$dir"
Assert (Test-Path $exe) 'fresh install puts mash-potato.exe in the /D folder'
Assert (Test-Path (Join-Path $dir 'uninstall.exe')) 'fresh install writes uninstall.exe (marks an installed copy)'
Assert (Test-Path $shortcut) 'fresh install creates the desktop shortcut'
Remove-Item $shortcut

# 2. Update install waits for the running app
$sleeper = Start-Process -FilePath 'powershell' -ArgumentList '-NoProfile', '-Command', 'Start-Sleep -Seconds 6' -PassThru -WindowStyle Hidden
$watch = [Diagnostics.Stopwatch]::StartNew()
Invoke-Setup "/S /WAITPID=$($sleeper.Id) /D=$dir"
$watch.Stop()
Assert $sleeper.HasExited 'update install returns only after the /WAITPID process exited'
Assert ($watch.Elapsed.TotalSeconds -ge 4) "update install waited for /WAITPID ($([int]$watch.Elapsed.TotalSeconds)s)"
Assert (-not (Test-Path $shortcut)) 'update install keeps a removed desktop shortcut removed'
Assert (Test-Path $exe) 'update install keeps mash-potato.exe in place'

# 3. Relaunch after install
Get-Process mash-potato -ErrorAction SilentlyContinue | Stop-Process -Force
Invoke-Setup "/S /WAITPID=999999 /RELAUNCH /D=$dir"
$started = $null
for ($i = 0; $i -lt 30 -and -not $started; $i++) {
  Start-Sleep -Seconds 1
  $started = Get-Process mash-potato -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe }
}
Assert ($null -ne $started) '/RELAUNCH starts the installed app'
$started | Stop-Process -Force

# Clean up
Start-Sleep -Seconds 1
Start-Process -FilePath (Join-Path $dir 'uninstall.exe') -ArgumentList '/S' -Wait
Write-Host 'installer test passed'
