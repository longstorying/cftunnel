# Build this checkout. Never substitute the original upstream binary.
$ErrorActionPreference = "Stop"
if (-not $PSScriptRoot -or -not (Test-Path -LiteralPath (Join-Path $PSScriptRoot "go.mod") -PathType Leaf)) {
    throw "请从 Access-only 源码目录运行 install.ps1，不要用 irm | iex。"
}
$installDir = Join-Path $env:LOCALAPPDATA "cftunnel"
New-Item -ItemType Directory -Force -Path $installDir | Out-Null
$exe = Join-Path $installDir "cftunnel.exe"
Push-Location -LiteralPath $PSScriptRoot
try {
    & go build -trimpath -o $exe .
    if ($LASTEXITCODE -ne 0) { throw "Access-only 构建失败" }
}
finally {
    Pop-Location
}
Write-Host "已构建 Access-only 版本：$exe"
Write-Host "运行 & '$exe' init -h 查看配置方式。"
