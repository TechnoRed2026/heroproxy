# Updates HeroProxy from a downloaded HeroProxy-windows-x64.zip.
# Usage: double-click update.cmd (takes the newest zip in Downloads).
param([string]$Zip)
$ErrorActionPreference = 'Stop'

try {
    if (-not $Zip) {
        $found = Get-ChildItem (Join-Path $env:USERPROFILE 'Downloads') -Filter 'HeroProxy-windows-x64*.zip' |
            Sort-Object LastWriteTime -Descending | Select-Object -First 1
        if (-not $found) { throw 'No HeroProxy-windows-x64.zip found in your Downloads folder.' }
        $Zip = $found.FullName
    }
    Write-Host "Update from: $Zip"
    if ((Read-Host 'Continue? (y/n)') -ne 'y') { return }

    $admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole('Administrators')
    if (-not $admin) {
        # HeroProxy runs as administrator, so closing it needs the same rights.
        Get-Process HeroProxy -ErrorAction SilentlyContinue | ForEach-Object {
            Start-Process taskkill -ArgumentList '/f', '/im', 'HeroProxy.exe' -Verb RunAs -Wait
        }
    } else {
        Get-Process HeroProxy -ErrorAction SilentlyContinue | Stop-Process -Force
    }
    Start-Sleep -Seconds 2

    $work = Join-Path $env:TEMP ('heroproxy-' + [guid]::NewGuid())
    Expand-Archive $Zip $work
    try {
        $new = Join-Path $work 'HeroProxy'
        if (-not (Test-Path "$new\HeroProxy.exe")) { throw 'That zip does not contain HeroProxy.exe.' }
        $exe = Join-Path $PSScriptRoot 'HeroProxy.exe'
        if (Test-Path $exe) { Copy-Item $exe "$exe.old" -Force }
        Get-ChildItem $new -File | Where-Object Name -ne 'update.cmd' | Copy-Item -Destination $PSScriptRoot -Force
    } finally {
        Remove-Item $work -Recurse -Force
    }
    Write-Host 'Updated. The previous version is saved as HeroProxy.exe.old' -ForegroundColor Green
    Start-Process (Join-Path $PSScriptRoot 'HeroProxy.exe')
} catch {
    Write-Host "Update failed: $($_.Exception.Message)" -ForegroundColor Red
}
