# HeroProxy installer and updater.
#   irm https://raw.githubusercontent.com/TechnoRed2026/heroproxy/main/install.ps1 | iex
# Gets the latest version from GitHub (building it only when no ready-made
# download exists), then starts the app. The desktop shortcut
# runs this again, so each launch picks up new commits.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    $repo = 'TechnoRed2026/heroproxy'
    $dir  = Join-Path $env:LOCALAPPDATA 'Programs\HeroProxy'
    $exe  = Join-Path $dir 'HeroProxy.exe'
    $ver  = Join-Path $dir 'version.txt'

    try {
        New-Item -ItemType Directory $dir -Force | Out-Null

        if (Get-Process HeroProxy -ErrorAction SilentlyContinue) {
            Write-Host 'HeroProxy is running. Right-click its tray icon, choose Exit, then run this again.' -ForegroundColor Yellow
            # Bring the open window to the front, if this copy is already installed.
            if (Test-Path $exe) { Start-Process $exe }
            return
        }

        $sha = (Invoke-RestMethod "https://api.github.com/repos/$repo/commits/main" -TimeoutSec 8).sha
        $have = if (Test-Path $ver) { (Get-Content $ver -Raw).Trim() } else { '' }

        if ($sha -ne $have -or -not (Test-Path $exe)) {
            $work = Join-Path $env:TEMP ('heroproxy-' + [guid]::NewGuid())
            New-Item -ItemType Directory $work | Out-Null
            try {
                $new = $null
                # The published program for this exact version, checked against its hash.
                try {
                    $from = "https://github.com/$repo/releases/download/build-$sha"
                    $name = 'HeroProxy-windows-x64.zip'
                    Invoke-WebRequest "$from/SHA256SUMS" -OutFile "$work\SHA256SUMS" -UseBasicParsing
                    Write-Host "Downloading version $($sha.Substring(0,7))..."
                    Invoke-WebRequest "$from/$name" -OutFile "$work\$name" -UseBasicParsing
                    $want = ((Get-Content "$work\SHA256SUMS") -match [regex]::Escape($name) -split '\s+')[0]
                    if ((Get-FileHash "$work\$name" -Algorithm SHA256).Hash -ne $want) { throw 'The download does not match its hash.' }
                    Expand-Archive "$work\$name" "$work\release"
                    $new = "$work\release\HeroProxy"
                } catch {
                    Write-Host 'No ready-made download yet, so it is built here.'
                }

                if (-not $new) {
                    $go = (Get-Command go -ErrorAction SilentlyContinue).Source
                    if (-not $go) { $go = Join-Path $env:ProgramFiles 'Go\bin\go.exe' }
                    if (-not (Test-Path $go)) {
                        Write-Host 'Go is needed to build HeroProxy. Installing it with winget...'
                        winget install -e --id GoLang.Go --accept-source-agreements
                        $go = Join-Path $env:ProgramFiles 'Go\bin\go.exe'
                        if (-not (Test-Path $go)) { throw 'Go was not installed. Get it from https://go.dev/dl and run this again.' }
                    }

                    Write-Host "Downloading version $($sha.Substring(0,7))..."
                    Invoke-WebRequest "https://github.com/$repo/archive/$sha.zip" -OutFile "$work\src.zip" -UseBasicParsing
                    Expand-Archive "$work\src.zip" $work
                    $src = Join-Path $work "heroproxy-$sha"

                    Write-Host 'Building (the first time takes longer)...'
                    $env:GOOS = 'windows'; $env:GOARCH = 'amd64'; $env:CGO_ENABLED = '0'
                    Push-Location $src
                    try {
                        & $go build -trimpath -ldflags "-H windowsgui -s -w -X heroproxy/internal/app.Commit=$sha" -o "$work\HeroProxy.exe" ./cmd/heroproxy
                        if ($LASTEXITCODE -ne 0) { throw 'The build failed.' }
                    } finally { Pop-Location }

                    Copy-Item "$src\get-windivert.ps1", "$src\install.ps1", "$src\README.md" $work
                    $new = $work
                }

                # The old version is replaced only once the new one is complete.
                Copy-Item "$new\HeroProxy.exe", "$new\get-windivert.ps1", "$new\install.ps1", "$new\README.md" $dir -Force
                Set-Content $ver $sha
            } finally {
                Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
            }
        }

        if (-not (Test-Path (Join-Path $dir 'WinDivert64.sys'))) {
            powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $dir 'get-windivert.ps1')
        }

        $link = (New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path ([Environment]::GetFolderPath('Desktop')) 'HeroProxy.lnk'))
        $link.TargetPath = 'powershell.exe'
        $link.Arguments = "-NoProfile -ExecutionPolicy Bypass -WindowStyle Minimized -File `"$dir\install.ps1`""
        $link.IconLocation = "$exe,0"
        $link.Save()
    } catch {
        Write-Host "Update failed: $($_.Exception.Message)" -ForegroundColor Red
        if (-not (Test-Path $exe)) { Read-Host 'Press Enter to close'; return }
        Write-Host 'Starting the version you already have.'
    }
    Start-Process $exe
}
