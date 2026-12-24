@echo off
rem 包装 sign-windows.ps1，供 `KITE_WIN_SIGN_CMD=scripts\sign-windows.cmd %1` 调用。
setlocal
if "%~1"=="" (
  echo 用法: scripts\sign-windows.cmd ^<file^>
  exit /b 2
)
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0sign-windows.ps1" "%~1"
exit /b %ERRORLEVEL%
