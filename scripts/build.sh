#!/usr/bin/env bash
# SD-WAN 数据面（Agent）构建脚本
#
# 用法：
#   bash scripts/build.sh                # 构建本机架构 bin/
#   bash scripts/build.sh --all          # 构建 amd64 + arm64 发布包 dist/
#   bash scripts/build.sh --arch arm64   # 交叉编译 arm64 到 bin/
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

SKIP_WEB=0
BUILD_ALL=0
ARCH=""
OUT_DIR="bin"
while [ $# -gt 0 ]; do
  case "$1" in
    --all)      BUILD_ALL=1 ;;
    --arch)     ARCH="${2:-}"; shift ;;
    --arch=*)   ARCH="${1#--arch=}" ;;
    -h|--help)  sed -n '2,9p' "$0"; exit 0 ;;
    *)          OUT_DIR="$1" ;;
  esac
  shift
done

# 发布流水线可通过环境变量注入版本；本地构建时回落到 git describe。
VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null | sed 's/^v//' || echo dev)}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo none)}"
BUILD_TIME="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
LDFLAGS="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildTime=${BUILD_TIME}"

# 前端产物同步：web/dist 存在时更新嵌入目录；否则使用仓库内已有产物。
if [ -f web/dist/index.html ]; then
  echo "==> 同步前端产物到 internal/agent/webdist"
  rm -rf internal/agent/webdist
  cp -r web/dist internal/agent/webdist
fi
[ -f internal/agent/webdist/index.html ] || {
  echo "缺少前端产物：请先在 web/ 执行 pnpm install && pnpm build" >&2
  exit 1
}

build_arch() {
  local goarch="$1" outdir="$2"
  echo "==> 编译 linux/${goarch} → ${outdir}"
  mkdir -p "$outdir"
  CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" \
    go build -trimpath -ldflags "$LDFLAGS" -o "$outdir/sdwan-agent" ./cmd/agent
  echo "==> 编译 nebula（go.mod 依赖版本）"
  CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" \
    go build -trimpath -ldflags "-s -w" -o "$outdir/nebula" github.com/slackhq/nebula/cmd/nebula
}

host_arch() {
  case "$(uname -m)" in
    x86_64|amd64)  echo amd64 ;;
    aarch64|arm64) echo arm64 ;;
    *) echo "不支持的架构: $(uname -m)" >&2; exit 1 ;;
  esac
}

if [ "$BUILD_ALL" -eq 1 ]; then
  echo "==> 构建 linux/amd64"
  build_arch amd64 dist/sdwan-linux-amd64
  echo "==> 构建 linux/arm64"
  build_arch arm64 dist/sdwan-linux-arm64
  for d in dist/sdwan-linux-amd64 dist/sdwan-linux-arm64; do
    cp scripts/node-install.sh "$d/"
    for f in "$d"/sdwan-agent "$d"/nebula; do [ -f "$f" ] && chmod +x "$f"; done
    rm -f "$d/agent.yaml"
    mkdir -p "$d/configs"
    cp configs/agent.yaml "$d/configs/"
    {
      echo "version=${VERSION}"
      echo "commit=${COMMIT}"
      echo "build_time=${BUILD_TIME}"
      echo "platform=linux-${d##*-}"
    } > "$d/VERSION.txt"
    (cd "$d" && sha256sum sdwan-agent nebula node-install.sh configs/agent.yaml VERSION.txt > SHA256SUMS.txt)
    tar czf "$d.tar.gz" -C dist "$(basename "$d")"
  done
  (cd dist && sha256sum sdwan-linux-*.tar.gz > SHA256SUMS.txt)
  echo "==> 完成：dist/sdwan-linux-{amd64,arm64}.tar.gz"
else
  build_arch "${ARCH:-$(host_arch)}" "$OUT_DIR"
  echo "==> 完成：$OUT_DIR/sdwan-agent"
fi
