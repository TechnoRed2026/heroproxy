# Downloads the official WinDivert 2.2.2 release and copies the 64-bit DLL and
# signed driver next to HeroProxy.exe.
$ErrorActionPreference = 'Stop'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$url  = 'https://github.com/basil00/WinDivert/releases/download/v2.2.2/WinDivert-2.2.2-A.zip'
$work = Join-Path $env:TEMP ('windivert-' + [guid]::NewGuid())
New-Item -ItemType Directory $work | Out-Null
try {
    Write-Host "Downloading $url"
    Invoke-WebRequest $url -OutFile "$work\wd.zip" -UseBasicParsing
    Expand-Archive "$work\wd.zip" $work
    $x64 = Join-Path $work 'WinDivert-2.2.2-A\x64'
    $sig = Get-AuthenticodeSignature "$x64\WinDivert64.sys"
    if ($sig.Status -ne 'Valid') { throw "Driver signature is $($sig.Status); nothing was installed." }
    Copy-Item "$x64\WinDivert.dll", "$x64\WinDivert64.sys" $PSScriptRoot -Force
    Write-Host 'Done. You can start HeroProxy.exe now.' -ForegroundColor Green
} finally {
    Remove-Item $work -Recurse -Force
}
