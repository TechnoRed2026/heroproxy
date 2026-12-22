@echo off
cd /d "%~dp0"
echo Exit HeroProxy from the tray before continuing.
pause
git pull --ff-only || goto fail
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; .\build.ps1; exit $LASTEXITCODE" || goto fail
echo Updated HeroProxy.exe
pause
exit /b 0
:fail
echo Update failed, see the message above.
pause
exit /b 1
