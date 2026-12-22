@echo off
setlocal
set "EXE="
set "DIR="
if exist "%~dp0windows\ZaloGo.exe" (
  set "EXE=%~dp0windows\ZaloGo.exe"
  set "DIR=%~dp0windows"
) else if exist "%~dp0..\dist\windows\ZaloGo.exe" (
  set "EXE=%~dp0..\dist\windows\ZaloGo.exe"
  set "DIR=%~dp0..\dist\windows"
) else if not exist "%~dp0build.json" if not exist "%~dp0..\build.ps1" if exist "%~dp0ZaloGo.exe" (
  set "EXE=%~dp0ZaloGo.exe"
  set "DIR=%~dp0."
)
if not defined EXE (
  echo Khong tim thay ban dung chinh thuc windows\ZaloGo.exe. Chay .\build.ps1 de tao ban moi. >&2
  exit /b 1
)
if not exist "%DIR%\SDL2.dll" (
  echo Thieu SDL2.dll canh %EXE%. >&2
  exit /b 1
)
start "" /D "%DIR%" "%EXE%" sample %*
