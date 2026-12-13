@echo off
chcp 65001 >nul
cd /d %~dp0
if "%~1"=="" (
  echo 用法: 把仓库地址拖到本文件上，或在命令行执行:
  echo   run.bat check owner/repo
  echo.
  echo 示例:
  echo   run.bat check haveqqq/logsight
  pause
  exit /b
)
dist\pr-preflight.exe %*
echo.
pause
