@echo off
setlocal
pushd "%~dp0" || exit /b 1
set "mode=auto"
if /i "%~1"=="--pull" set "mode=--pull"
if /i "%~1"=="--build" set "mode=--build"
wsl.exe --exec sh ./start.sh %mode%
if errorlevel 1 goto failed
if /i "%~1"=="--no-browser" goto done
start "" "http://127.0.0.1:8080/admin/"
echo Keep this window open to keep WSL running.
wsl.exe --exec docker wait lite-http
:done
popd
exit /b 0
:failed
echo Check Docker and Docker Compose in your default WSL distribution.
popd
if /i not "%~1"=="--no-browser" pause
exit /b 1
