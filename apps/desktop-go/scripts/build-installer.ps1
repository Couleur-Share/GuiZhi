#Requires -Version 7
# 把 MyGo 壳的发布目录打成 NSIS 安装包并生成 latest.yml（electron-builder --prepackaged，配置见 apps\desktop-go\electron-builder.mygo.cjs）。
# 用法（仓库根）：.\apps\desktop-go\scripts\build-installer.ps1 [-Shell apps\desktop-go\out\win-x64]
# 先要有 build-shell.ps1 的产物；输出在 apps\desktop-go\out\installer。不碰 apps\desktop\out，不发布（--publish never）。
param([string]$Shell = "apps\desktop-go\out\win-x64")
$ErrorActionPreference = "Stop"
$root = (Resolve-Path "$PSScriptRoot\..\..\..").Path
Set-Location $root
$shellDir = (Resolve-Path $Shell).Path
if (-not (Test-Path (Join-Path $shellDir "GuiZhi.exe"))) { throw "$shellDir 里没有 GuiZhi.exe，请先运行 .\apps\desktop-go\scripts\build-shell.ps1" }
# 独立轻量 MCP server 缺失时，AI 客户端的 MCP 配置只能回退到 GuiZhi.exe --mcp（常驻内存大得多），发布包必须自带。
if (-not (Test-Path (Join-Path $shellDir "guizhi-mcp.exe"))) { throw "$shellDir 里没有 guizhi-mcp.exe，请用最新的 .\apps\desktop-go\scripts\build-shell.ps1 重新构建" }
# 没有 SQLite 原生库的包在全新机器（离线或访问不了 GitHub）上首次启动必败，所以拒绝打包。
if (-not (Test-Path (Join-Path $shellDir "Sqlitecore.dll"))) { throw "$shellDir 里没有 Sqlitecore.dll，请用最新的 .\apps\desktop-go\scripts\build-shell.ps1 重新构建" }
# 不带第三方许可证的包不能分发（Viva 的 Apache-2.0 与 go-winio 的 MIT 都要求随包附带许可证文本）。
foreach ($rel in @("third-party\viva\LICENSE", "third-party\go-winio\LICENSE")) {
  if (-not (Test-Path (Join-Path $shellDir $rel))) { throw "$shellDir 里没有 $rel，请用最新的 .\apps\desktop-go\scripts\build-shell.ps1 重新构建" }
}
$cfg = Join-Path $root "apps\desktop-go\electron-builder.mygo.cjs"
$out = Join-Path $root "apps\desktop-go\out\installer"
if (Test-Path $out) { Get-ChildItem $out -File | Remove-Item -Force }
# 构建器会往预打包目录的 resources\ 放 elevate.exe（Electron 版天然有这个目录）。复制到暂存目录再打包，不改动 build-shell 的产物。
$stage = Join-Path $root "apps\desktop-go\out\installer-stage"
if (Test-Path $stage) { Remove-Item $stage -Recurse -Force }
Copy-Item $shellDir $stage -Recurse
New-Item -ItemType Directory -Force (Join-Path $stage "resources") | Out-Null
Push-Location (Join-Path $root "apps\desktop-go")
try { pnpm exec electron-builder --config $cfg --prepackaged $stage --win nsis --x64 --publish never } finally { Pop-Location }
if ($LASTEXITCODE -ne 0) { throw "electron-builder 失败（退出码 $LASTEXITCODE）" }
Get-ChildItem $out -File | Select-Object Name, @{n = 'MB'; e = { [math]::Round($_.Length / 1MB, 1) } } | Format-Table -AutoSize
"--- latest.yml ---"
Get-Content (Join-Path $out "latest.yml")
