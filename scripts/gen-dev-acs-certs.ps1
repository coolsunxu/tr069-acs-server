# 在仓库根目录下生成开发用 CA 与服务端证书，输出到 CertWork/（与 configs 默认路径一致，需 openssl 在 PATH）。
$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $MyInvocation.MyCommand.Path)
$Out = Join-Path $Root "CertWork"
$San = Join-Path $Root "scripts\san_server.cnf"
New-Item -ItemType Directory -Force -Path $Out | Out-Null
Push-Location $Out
try {
    Write-Host "输出目录: $Out"
    & openssl genrsa -out ca.key 4096
    & openssl req -x509 -new -nodes -key ca.key -sha256 -days 3650 `
        -subj "/CN=TR069 ACS Dev CA" -out ca.crt
    & openssl genrsa -out server.key 2048
    & openssl req -new -key server.key -out server.csr -config $San
    & openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial `
        -out server.crt -days 825 -sha256 -extensions v3_req -extfile $San
    Remove-Item -Force server.csr -ErrorAction SilentlyContinue
    Write-Host "完成: ca.crt, ca.key, server.crt, server.key（自签，仅用于开发）"
}
finally {
    Pop-Location
}
