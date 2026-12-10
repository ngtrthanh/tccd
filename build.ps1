<#
    Build CongDoan-CFC in the desktop app style:
      * dist\CongDoan-CFC.exe   - windowless GUI subsystem (double-click, no cmd window)
      * dist\congdoan-cli.exe   - console build for import / report / doctor
    Both are self-contained: HTML, CSS and the SQLite driver are embedded.
    Vietnamese usage notes are copied to dist\HUONG-DAN.txt.
#>
[CmdletBinding()]
param(
    [string]$OutDir = "dist",
    [string]$GoExe  = "go"
)

$ErrorActionPreference = "Stop"
Push-Location $PSScriptRoot
try {
    Write-Host "==> go mod tidy" -ForegroundColor Cyan
    & $GoExe mod tidy
    if ($LASTEXITCODE -ne 0) { throw "go mod tidy failed" }

    Write-Host "==> go vet" -ForegroundColor Cyan
    & $GoExe vet ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet failed" }

    Write-Host "==> go test" -ForegroundColor Cyan
    & $GoExe test ./...
    if ($LASTEXITCODE -ne 0) { throw "go test failed" }

    New-Item -ItemType Directory -Force -Path $OutDir | Out-Null

    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"

    Write-Host "==> build $OutDir\CongDoan-CFC.exe (windowsgui, no console)" -ForegroundColor Cyan
    & $GoExe build -tags desktop -trimpath `
        -ldflags "-s -w -H=windowsgui" `
        -o (Join-Path $OutDir "CongDoan-CFC.exe") ./cmd/congdoan
    if ($LASTEXITCODE -ne 0) { throw "GUI build failed" }

    Write-Host "==> build $OutDir\congdoan-cli.exe (console)" -ForegroundColor Cyan
    & $GoExe build -trimpath -ldflags "-s -w" `
        -o (Join-Path $OutDir "congdoan-cli.exe") ./cmd/congdoan
    if ($LASTEXITCODE -ne 0) { throw "CLI build failed" }

    Copy-Item -Force "DIST-README.txt" (Join-Path $OutDir "HUONG-DAN.txt")

    Write-Host "==> verify PE subsystems" -ForegroundColor Cyan
    foreach ($exe in @("CongDoan-CFC.exe", "congdoan-cli.exe")) {
        $path = Join-Path $OutDir $exe
        $bytes = [System.IO.File]::ReadAllBytes((Resolve-Path $path))
        $pe = [BitConverter]::ToInt32($bytes, 0x3C)
        $sub = [BitConverter]::ToUInt16($bytes, $pe + 0x5C)
        $label = switch ($sub) { 2 { "WINDOWS_GUI (no console)" } 3 { "WINDOWS_CUI (console)" } default { "subsystem $sub" } }
        Write-Host ("    {0,-20} {1}" -f $exe, $label)
    }

    Write-Host "==> done" -ForegroundColor Green
    Get-ChildItem $OutDir -File |
        Select-Object Name, @{n = "MB"; e = { [math]::Round($_.Length / 1MB, 2) } } |
        Format-Table -AutoSize

    Write-Host @"

How to use (desktop style, no cmd window):
  1. Copy the "$OutDir" folder to the target machine, e.g. C:\CongDoan
  2. Double-click CongDoan-CFC.exe -> the browser opens http://127.0.0.1:8080/
  3. Data lives in <exe folder>\data  (congdoan.db, congdoan.log)
  4. Stop with the "Tat ung dung" link in the page footer, or Task Manager

On first run the app imports any monthly .xlsx ledgers found next to the exe
(only when the database is still empty). Use congdoan-cli.exe for CLI tasks.
See $OutDir\HUONG-DAN.txt for the Vietnamese instructions.
"@ -ForegroundColor Gray
}
finally {
    Pop-Location
}
