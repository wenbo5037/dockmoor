#!/usr/bin/env bash
# 阶段 I4：安全基线静态审计 + 关键安全/稳定性包测试。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "${ROOT}"

echo "[validate-security-audit] 静态约束扫描"
python3 Scripts/audit-security.py

echo "[validate-security-audit] 平台/权限/凭据/IPC/SSH/VNC/RDP 包测试"
cd Core
go test -count=1 \
  ./internal/platform \
  ./internal/rpc \
  ./internal/credentials \
  ./internal/security \
  ./internal/ssh \
  ./internal/forward \
  ./internal/vnc \
  ./internal/rdp \
  ./internal/storage \
  ./internal/sftp

echo "[validate-security-audit] 关键包竞态测试"
go test -race -count=1 \
  ./internal/platform \
  ./internal/rpc \
  ./internal/credentials \
  ./internal/ssh \
  ./internal/security

echo "[validate-security-audit] 通过：静态安全约束与安全关键包回归均正常"
