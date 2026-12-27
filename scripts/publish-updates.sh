#!/usr/bin/env bash
# 把一次发布构建的产物上传到 Kite 官网后端（cmd/site）：
#   - 更新文件（update-*.json、kite-<version>-*.tar.gz、install.ps1 等）→ POST /api/admin/updates
#   - Windows 安装包 → POST /api/admin/installers（version / notes / current=1）
#
# 用法（需官网后端已启用 MySQL 并运行）：
#   SITE_URL=http://192.0.2.10:8090 \
#   ADMIN_USER=admin ADMIN_PASSWORD='<管理员密码>' \
#   scripts/publish-updates.sh [build/windows-amd64]
set -euo pipefail

SITE_URL="${SITE_URL:-http://127.0.0.1:8090}"
ADMIN_USER="${ADMIN_USER:-admin}"
ADMIN_PASSWORD="${ADMIN_PASSWORD:-}"
BUILD_DIR="${1:-build/windows-amd64}"
COOKIE_JAR="$(mktemp)"
trap 'rm -f "$COOKIE_JAR"' EXIT

if [[ -z "$ADMIN_PASSWORD" ]]; then
  echo "缺少 ADMIN_PASSWORD（官网管理员密码）" >&2
  exit 2
fi
if [[ ! -d "$BUILD_DIR" ]]; then
  echo "构建目录不存在：$BUILD_DIR（先运行 KITE_BUILD_UPDATES=1 ./node_modules/.bin/mygo build）" >&2
  exit 2
fi

echo "== 登录官网 $SITE_URL =="
curl -fsS -c "$COOKIE_JAR" -H "X-Kite-Site: 1" -H "Content-Type: application/json" \
  -d "{\"login\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" \
  "$SITE_URL/api/auth/login" >/dev/null

# 1) 上传更新文件（update-*.json + 更新归档 + install.ps1 等）
update_args=()
shopt -s nullglob
for f in "$BUILD_DIR"/update-*.json "$BUILD_DIR"/kite-*-windows-*.tar.gz "$BUILD_DIR"/kite-*-*.delta* "$BUILD_DIR"/install.ps1; do
  update_args+=(-F "files=@$f")
done
shopt -u nullglob
if [[ ${#update_args[@]} -eq 0 ]]; then
  echo "构建目录里没有找到更新文件（update-*.json 等）" >&2
  exit 2
fi
echo "== 上传更新文件 ${#update_args[@]} 项（每项 -F） =="
curl -fsS -b "$COOKIE_JAR" -H "X-Kite-Site: 1" "${update_args[@]}" \
  "$SITE_URL/api/admin/updates" | head -c 800; echo

# 2) 上传 Windows 安装包并设为当前版本（版本号取 update-*.json 或文件名）
VERSION="${KITE_VERSION:-}"
if [[ -z "$VERSION" ]]; then
  mf="$(ls "$BUILD_DIR"/update-*.json 2>/dev/null | head -1 || true)"
  if [[ -n "$mf" ]]; then
    VERSION="$(grep -o '"version"[[:space:]]*:[[:space:]]*"[^"]*"' "$mf" | head -1 | sed -E 's/.*"([^"]+)"$/\1/')"
  fi
fi
if [[ -z "$VERSION" ]]; then
  echo "无法确定版本号，请设置 KITE_VERSION" >&2
  exit 2
fi
INSTALLER="$(ls "$BUILD_DIR"/kite-setup-"$VERSION"-*.exe 2>/dev/null | head -1 || true)"
if [[ -n "$INSTALLER" ]]; then
  NOTES="${KITE_RELEASE_NOTES:-Kite $VERSION}"
  # 同一版本已存在时（重跑同版本发布）先删除旧安装包记录，再重新上传
  EXISTING_ID="$(curl -fsS "$SITE_URL/api/installers" | grep -oE "\"id\":[0-9]+,\"version\":\"$VERSION\"" | head -1 | sed -E 's/.*"id":([0-9]+).*/\1/' || true)"
  if [[ -n "$EXISTING_ID" ]]; then
    echo "== 移除已存在的安装包版本 $VERSION（id=$EXISTING_ID）后重新上传 =="
    curl -fsS -b "$COOKIE_JAR" -H "X-Kite-Site: 1" -X DELETE "$SITE_URL/api/admin/installers/$EXISTING_ID" >/dev/null
  fi
  echo "== 上传安装包 $(basename "$INSTALLER")（version=$VERSION，设为当前版本） =="
  curl -fsS -b "$COOKIE_JAR" -H "X-Kite-Site: 1" \
    -F "version=$VERSION" -F "notes=$NOTES" -F "current=1" -F "file=@$INSTALLER" \
    "$SITE_URL/api/admin/installers" | head -c 500; echo
else
  echo "提示：未找到 kite-setup-$VERSION-*.exe，跳过安装包上传"
fi

echo "== 校验更新清单可公开读取 =="
TARGET_FILE=""
for f in "$BUILD_DIR"/update-*.json; do [ -f "$f" ] && TARGET_FILE="${f##*/}" && break; done
if [[ -n "$TARGET_FILE" ]]; then
  curl -fsS "$SITE_URL/api/updates/$TARGET_FILE" | head -c 300; echo
fi
echo "发布完成：$SITE_URL"
