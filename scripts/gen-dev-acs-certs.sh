#!/usr/bin/env bash
# 在仓库根目录下生成开发用 CA 与服务端证书，输出到 CertWork/（与 config 默认路径一致）。
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${ROOT}/CertWork"
SAN="${ROOT}/scripts/san_server.cnf"
mkdir -p "${OUT}"
cd "${OUT}"

echo "输出目录: ${OUT}"

openssl genrsa -out ca.key 4096
openssl req -x509 -new -nodes -key ca.key -sha256 -days 3650 \
  -subj "/CN=TR069 ACS Dev CA" -out ca.crt

openssl genrsa -out server.key 2048
openssl req -new -key server.key -out server.csr -config "${SAN}"

openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
  -out server.crt -days 825 -sha256 -extensions v3_req -extfile "${SAN}"

rm -f server.csr
echo "完成: ca.crt, ca.key, server.crt, server.key（自签，仅用于开发）"
