# 构建 MyGo 壳的 Windows x64 发布目录：<out>\GuiZhi.exe + dist\{renderer,preload} + reading_libraries.json
# 用法（仓库根）：.\apps\desktop-go\scripts\build-shell.ps1 [-Out apps\desktop-go\out\win-x64]
# 产物写入 -Out 指定目录；不要覆盖用户正在运行的 GuiZhi.exe（验证用 pnpm shot，它在隔离副本里构建）。
param([string]$Out = "apps\desktop-go\out\win-x64")
$ErrorActionPreference = "Stop"
$root = (Resolve-Path "$PSScriptRoot\..\..\..").Path
Set-Location $root
$version = (Get-Content apps\desktop\package.json -Raw | ConvertFrom-Json).version
$shell = Join-Path $root "apps\desktop-go"
$dist = Join-Path $shell "dist"

Write-Host "[1/4] 渲染进程与 preload（vite）"
Push-Location apps\desktop
try {
  pnpm exec vite build --config ..\..\apps\desktop-go\vite.preload.config.ts
  if ($LASTEXITCODE) { throw "preload 构建失败" }
  pnpm exec vite build --config ..\..\apps\desktop-go\vite.renderer.config.ts
  if ($LASTEXITCODE) { throw "renderer 构建失败" }
} finally { Pop-Location }

Write-Host "[2/4] 内置阅读库（reading_libraries.json）"
pnpm dlx tsx apps\desktop-go\jsgen\build-reading-libs.mts
if ($LASTEXITCODE) { throw "阅读库生成失败" }

Write-Host "[3/4] Go 壳（windows/amd64，GUI 子系统）"
$outDir = Join-Path $root $Out
New-Item -ItemType Directory -Force $outDir | Out-Null
Push-Location $shell
try {
  $env:GOOS = "windows"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
  # mygo_nodownload：发布版从不联网下载原生库（缺 DLL 时立刻明确报错，而不是静默去 GitHub 拉二进制），与 mygo build 的生产构建一致。
  go build -trimpath -tags mygo_nodownload -ldflags "-s -w -H=windowsgui -X main.packagedBuild=true -X main.appVersion=$version" -o (Join-Path $outDir "GuiZhi.exe") .
  if ($LASTEXITCODE) { throw "go build 失败" }
  # 独立轻量 MCP server：与 GuiZhi.exe 同目录分发，零 GUI/MyGo/goja 依赖（mcp:config 优先用它，缺失时回退 GuiZhi.exe --mcp）。
  # -H=windowsgui：被 GUI 宿主（Cursor / T3 Code 等）不带 CREATE_NO_WINDOW 拉起时不闪黑色控制台窗口；管道上的 stdin/stdout 不受影响。
  # packagedBuild=true：与 GuiZhi.exe 一致，允许把「安装目录旁的 data」解析为数据目录。不带 mygo_nodownload：它不依赖 MyGo。
  go build -trimpath -ldflags "-s -w -H=windowsgui -X main.packagedBuild=true -X main.mcpServerVersion=$version" -o (Join-Path $outDir "guizhi-mcp.exe") ./cmd/guizhi-mcp
  if ($LASTEXITCODE) { throw "guizhi-mcp.exe 构建失败" }
} finally { Pop-Location; Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue }

Write-Host "[4/4] 汇总产物"
Remove-Item (Join-Path $outDir "dist") -Recurse -Force -ErrorAction SilentlyContinue
Copy-Item $dist (Join-Path $outDir "dist") -Recurse
Copy-Item (Join-Path $shell "reading_libraries.json") $outDir

# 第三方许可证随包（Viva 为 Apache-2.0，要求再分发时附带 LICENSE 与 NOTICE；go-winio 为 MIT）。
# 清单与 build-installer.ps1 的必备项、scripts/tests/third-party-licenses.test.mjs 的完整性检查保持一致：third-party 下新增文件必须同时加进来。
$licenseFiles = @("viva\LICENSE", "viva\NOTICE", "viva\THIRD_PARTY_NOTICES.md", "go-winio\LICENSE")
foreach ($rel in $licenseFiles) {
  $src = Join-Path $root "third-party\$rel"
  if (-not (Test-Path $src)) { throw "缺少第三方许可证文件 $src，拒绝构建不带许可证的发布目录" }
  $dst = Join-Path $outDir "third-party\$rel"
  New-Item -ItemType Directory -Force (Split-Path $dst) | Out-Null
  Copy-Item $src $dst -Force
}

# MyGo 0.9 起 SQLite 是原生模块（Sqlitecore.dll），必须随发布目录放在 exe 同目录，否则全新机器首次启动必败。
# 取库、校验与下载逻辑集中在 ensure-sqlitecore.ps1（pnpm shot 的隔离构建也用它），原因与细节见该脚本头部。
& (Join-Path $PSScriptRoot "ensure-sqlitecore.ps1") -Out $outDir -GoRoot $shell   # 失败时脚本自己 throw，$ErrorActionPreference=Stop 会中止构建
$size = (Get-ChildItem $outDir -Recurse -File | Measure-Object Length -Sum).Sum / 1MB
Write-Host ("完成：{0}（版本 {1}，共 {2:N1} MB）" -f $outDir, $version, $size)
