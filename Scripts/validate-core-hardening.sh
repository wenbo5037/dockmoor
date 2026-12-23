#!/usr/bin/env bash
# 阶段 I1：Go 内核稳定性/安全基线一键回归。
# 覆盖 gofmt、go vet、关键包单测、RPC 竞态测试与 Linux/Windows 交叉编译。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/dockmoor-core-hardening.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

cd "$ROOT/Core"

echo "[1/5] gofmt"
unformatted="$(gofmt -l .)"
if [[ -n "$unformatted" ]]; then
  echo "gofmt needed for:" >&2
  echo "$unformatted" >&2
  exit 1
fi

echo "[2/5] go vet"
go vet ./...

echo "[3/5] 安全/稳定性相关包测试"
go test -count=1 ./internal/rpc ./internal/credentials ./internal/platform ./internal/security

echo "[4/5] RPC 竞态测试"
go test -race -count=1 ./internal/rpc

echo "[5/5] Linux/Windows 交叉编译"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$TMP/dockmoord-linux" ./cmd/dockmoord
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o "$TMP/dockmoord-windows.exe" ./cmd/dockmoord

echo "core hardening validation passed"
