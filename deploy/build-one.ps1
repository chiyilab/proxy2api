# build-one.ps1 打包模式构建:前端 dist 嵌进单二进制(linux/amd64)。
# 用法: deploy/build-one.ps1 [-Out proxy2api-linux-amd64]
param([string]$Out = "proxy2api-linux-amd64")

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

Push-Location "$root\frontend"
try {
    npm run build
    if ($LASTEXITCODE -ne 0) { throw "npm run build failed" }
} finally { Pop-Location }

$dist = "$root\backend\internal\web\dist"
if (Test-Path $dist) { Remove-Item $dist -Recurse -Force }
Copy-Item "$root\frontend\dist" $dist -Recurse

Push-Location "$root\backend"
try {
    $env:GOOS = 'linux'; $env:GOARCH = 'amd64'; $env:CGO_ENABLED = '0'
    go build -ldflags="-s -w" -o "$root\$Out" ./cmd/one
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }
} finally {
    Remove-Item Env:\GOOS,Env:\GOARCH,Env:\CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}
Write-Host "ok -> $root\$Out"
