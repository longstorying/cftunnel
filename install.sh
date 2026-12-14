#!/usr/bin/env bash
# Build this checkout. Never substitute the original upstream binary.
set -euo pipefail

src="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
if [[ ! -f "$src/go.mod" || ! -f "$src/README.md" ]]; then
  echo "请从 Access-only 源码目录运行 ./install.sh，不要用 curl | bash。" >&2
  exit 1
fi
install_dir="${CFTUNNEL_INSTALL_DIR:-$HOME/.local/bin}"
mkdir -p -- "$install_dir"
install_dir="$(cd -- "$install_dir" && pwd)"
cd -- "$src"
go build -trimpath -o "$install_dir/cftunnel" .
echo "已构建 Access-only 版本：$install_dir/cftunnel"
echo "运行 cftunnel init -h 查看配置方式。"
