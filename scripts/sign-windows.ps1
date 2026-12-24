# Windows 代码签名脚本（signtool）。
# 用法：scripts\sign-windows.cmd path\to\file.exe
# 环境变量：
#   SIGNTOOL                可选：signtool.exe 完整路径（默认自动查找 Windows Kits 10）
#   KITE_WIN_CERTIFICATE    可选：.pfx 证书路径（与 MYGO_WINDOWS_CERTIFICATE_PASSWORD 配合）
#   KITE_WIN_CERT_THUMBPRINT 可选：证书指纹（从当前用户 / 机器证书库按 SHA1 查找；与 .pfx 二选一）
#   KITE_SIGN_TIMESTAMP_URL 可选：时间戳服务（默认 http://timestamp.digicert.com）
param(
  [Parameter(Mandatory = $true)][string]$File
)
$ErrorActionPreference = "Stop"
if (-not (Test-Path -LiteralPath $File)) { throw "待签名文件不存在：$File" }

$signtool = $env:SIGNTOOL
if (-not $signtool) {
  $roots = @("${env:ProgramFiles(x86)}\Windows Kits\10\bin", "$env:ProgramFiles\Windows Kits\10\bin")
  foreach ($root in $roots) {
    if ($root -and (Test-Path $root)) {
      $found = Get-ChildItem -Path $root -Recurse -Filter signtool.exe -ErrorAction SilentlyContinue |
        Where-Object { $_.FullName -match '\\x64\\signtool\.exe$' } |
        Sort-Object FullName -Descending | Select-Object -First 1
      if ($found) { $signtool = $found.FullName; break }
    }
  }
}
if (-not $signtool -or -not (Test-Path -LiteralPath $signtool)) {
  throw "找不到 signtool.exe：请安装 Windows SDK 或设置环境变量 SIGNTOOL"
}

$ts = $env:KITE_SIGN_TIMESTAMP_URL
if (-not $ts) { $ts = "http://timestamp.digicert.com" }
$argsList = @("sign", "/fd", "SHA256", "/tr", $ts, "/td", "SHA256")
if ($env:KITE_WIN_CERTIFICATE) {
  if (-not (Test-Path -LiteralPath $env:KITE_WIN_CERTIFICATE)) { throw "证书文件不存在：$env:KITE_WIN_CERTIFICATE" }
  $argsList += @("/f", $env:KITE_WIN_CERTIFICATE)
  if ($env:MYGO_WINDOWS_CERTIFICATE_PASSWORD) { $argsList += @("/p", $env:MYGO_WINDOWS_CERTIFICATE_PASSWORD) }
} elseif ($env:KITE_WIN_CERT_THUMBPRINT) {
  $argsList += @("/sha1", $env:KITE_WIN_CERT_THUMBPRINT)
} else {
  throw "未配置签名证书：请设置 KITE_WIN_CERTIFICATE（.pfx）或 KITE_WIN_CERT_THUMBPRINT"
}
$argsList += $File
Write-Host "[sign-windows] $signtool $($argsList -join ' ')"
& $signtool @argsList
if ($LASTEXITCODE -ne 0) { throw "signtool 签名失败（exit $LASTEXITCODE）" }
Write-Host "[sign-windows] 已签名：$File"
