@echo off
setlocal
cd /d "%~dp0"

git describe --tags --abbrev=0 >nul 2>&1
if errorlevel 1 (
    echo No git tag found. Create one first, e.g.: git tag v0.1.0
    exit /b 1
)
for /f "delims=" %%i in ('git describe --tags --always --dirty') do set VERSION=%%i

go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 --product-version=git-tag --file-version=git-tag || exit /b 1
go mod tidy || exit /b 1
go build -ldflags "-H=windowsgui -X main.version=%VERSION%" -o keepassxc-focus.exe || exit /b 1
echo Built keepassxc-focus.exe %VERSION%
