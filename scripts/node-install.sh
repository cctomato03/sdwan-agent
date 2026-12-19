#!/usr/bin/env bash
# SD-WAN 节点 Agent 安装脚本（面向 Ubuntu 22.04/24.04，x86_64 / ARM64）
#
# 仓库/出厂预装用：安装程序、生成硬件派生设备标识、生成强密码管理口令、注册 systemd 服务。
# 设备上电后由现场人员在本地 Web（默认 8181）完成「注册」（填控制面地址 + 一次性入网令牌）
# 并等待控制面审批，全程无需再执行脚本。
#
# 安装目录布局（全部集中在同一个程序目录下，方便打包/迁移/卸载）：
#   <程序目录>/                    默认 /opt/sdwan
#   ├── sdwan-agent                节点 Agent 二进制
#   ├── nebula                     Nebula 数据面二进制
#   ├── agent.yaml                 节点配置
#   ├── web-pin                    本地管理口令（0600）
#   ├── device-id                  设备唯一标识（实时值的缓存）
#   ├── setup.json                 现场注册连接配置（注册后生成）
#   ├── data/                      Nebula 实例与运行数据（虚拟网络的 tun/证书等）
#   ├── state/                     运行状态、管理证书、本地管理数据
#   └── machine-serial             虚拟化环境的平台序列号（在 state/ 下）
#
# 安装包目录：
#   sdwan-agent / nebula / node-install.sh / configs/agent.yaml
#
# 用法：
#   sudo bash node-install.sh [--dir DIR] [--port 8181] [--pin 强密码]
#                             [--device-id ID] [--controller URL] [--token 令牌]
#                             [--sn SN] [--ip 公网IP]
#   sudo bash node-install.sh --show-pin    # 查看当前管理口令（root）
#   sudo bash node-install.sh --status      # 查看服务与注册/入网状态
#   sudo bash node-install.sh --uninstall   # 卸载（保留程序目录，加 --purge 一并删除）
#
# 说明：
#   - 只支持 Ubuntu 22.04/24.04；Root 权限；systemd 托管。
#   - 所有文件（程序/配置/数据/状态）都放在同一个自定义程序目录下，默认 /opt/sdwan。
#   - 设备标识按主板 DMI UUID/主板序列号/系统盘序列号派生，重装系统不变；
#     仅核心硬件更换才会变化。可用 --device-id 显式指定（写入后只读）。
#   - 管理口令强制为强密码：≥8 位且包含大写/小写/数字/特殊字符中的至少三类。
#     不指定 --pin 时自动生成 16 位强口令并打印一次（也可之后用 --show-pin 查看）。
#   - 默认不写控制器地址/令牌：注册在本地 Web 完成。传入 --controller/--token 时作为
#     预置值写入（兼容旧流程），仍需在 Web 上确认注册。
set -euo pipefail

PKG_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# 统一程序目录（所有安装/配置/数据都放入此目录）。可用参数或环境变量覆盖。
APP_DIR="${SDWAN_DIR:-/opt/sdwan}"
SERVICE="${SDWAN_SERVICE:-sdwan-agent}"
WEB_PORT="${SDWAN_WEB_PORT:-8181}"

# 兼容旧参数：--install-dir/--conf-dir/--data-dir 统一映射到 APP_DIR。
# 若显式传入不一致的目录，会给出提示仅使用 --dir 指定的单一目录。
INSTALL_DIR=""
CONF_DIR=""
DATA_DIR=""

APP_DIR_EXPLICIT=""
CONTROLLER=""
TOKEN=""
SN=""
PUBLIC_IP=""
ACTION=install
PURGE=0
DEVICE_ID=""
WEB_PIN=""

log()  { printf '\033[32m[agent]\033[0m %s\n' "$*"; }
warn() { printf '\033[33m[agent]\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[31m[agent]\033[0m %s\n' "$*" >&2; exit 1; }

usage() { sed -n '2,44p' "$0" | sed 's/^# \{0,1\}//'; exit 0; }

while [ $# -gt 0 ]; do
  case "$1" in
    --dir|--app-dir) APP_DIR="${2:-}"; APP_DIR_EXPLICIT=1; shift ;;
    --install-dir) INSTALL_DIR="${2:-}"; shift ;;
    --conf-dir)    CONF_DIR="${2:-}"; shift ;;
    --data-dir)    DATA_DIR="${2:-}"; shift ;;
    --port|--web-port) WEB_PORT="${2:-}"; shift ;;
    --service-name) SERVICE="${2:-}"; shift ;;
    --pin|--password) WEB_PIN="${2:-}"; shift ;;
    --controller) CONTROLLER="${2:-}"; shift ;;
    --token)      TOKEN="${2:-}"; shift ;;
    --sn)         SN="${2:-}"; shift ;;
    --ip|--public-ip) PUBLIC_IP="${2:-}"; shift ;;
    --device-id)  DEVICE_ID="${2:-}"; shift ;;
    --show-pin)   ACTION=show-pin ;;
    --status)     ACTION=status ;;
    --uninstall)  ACTION=uninstall ;;
    --purge)      PURGE=1 ;;
    -h|--help)    usage ;;
    *) die "未知参数: $1（--help 查看用法）" ;;
  esac
  shift
done

# 若使用旧参数指定目录，统一归并到 APP_DIR（保持单一目录语义）。
for legacy in "$INSTALL_DIR" "$CONF_DIR" "$DATA_DIR"; do
  if [ -n "$legacy" ] && [ "$legacy" != "$APP_DIR" ]; then
    warn "已忽略 --install-dir/--conf-dir/--data-dir（$legacy）：现已统一到单一程序目录 $APP_DIR"
  fi
done

# 自动探测程序目录：未显式 --dir 但已安装过服务时，从 systemd 单元读取实际程序目录，
# 使 --status/--show-pin/--uninstall 无需重复传 --dir 也能定位。
if [ -z "${APP_DIR_EXPLICIT:-}" ]; then
  _unit="/etc/systemd/system/${SERVICE}.service"
  if [ -f "$_unit" ]; then
    _detected="$(sed -n 's#^ExecStart=\([^ ]*/sdwan-agent\).*#\1#p' "$_unit" | head -1)"
    [ -n "$_detected" ] && APP_DIR="$(dirname "$_detected")"
  fi
fi

# 规范化程序目录（去尾斜杠、必须是绝对路径、不能是根目录）
APP_DIR="$(printf '%s' "$APP_DIR" | sed 's#/*$##')"
[ -n "$APP_DIR" ] || die "程序目录不能为空"
case "$APP_DIR" in
  /*) ;;
  *) die "程序目录必须是绝对路径：$APP_DIR" ;;
esac
[ "$APP_DIR" = "/" ] && die "程序目录不能是根目录"

# 所有路径都基于同一个程序目录
INSTALL_DIR="$APP_DIR"
CONF_DIR="$APP_DIR"
DATA_DIR="$APP_DIR"
PIN_FILE="${APP_DIR}/web-pin"
CONFIG_FILE="${APP_DIR}/agent.yaml"
DEVICE_ID_FILE="${APP_DIR}/device-id"
DATA_ROOT="${APP_DIR}/data"       # Nebula 实例与运行数据
STATE_DIR="${APP_DIR}/state"    # 状态/证书/本地管理数据

# 校验强密码：≥8 位，至少包含大写/小写/数字/特殊字符中的三类
validate_pin() {
  local p="$1" kinds=0
  [ ${#p} -ge 8 ] || return 1
  [ ${#p} -le 64 ] || return 1
  [[ "$p" =~ [[:space:]] ]] && return 1
  [[ "$p" =~ [A-Z] ]] && kinds=$((kinds+1))
  [[ "$p" =~ [a-z] ]] && kinds=$((kinds+1))
  [[ "$p" =~ [0-9] ]] && kinds=$((kinds+1))
  [[ "$p" =~ [^A-Za-z0-9] ]] && kinds=$((kinds+1))
  [ "$kinds" -ge 3 ]
}

# 生成 16 位强口令（含四类字符）
gen_pin() {
  local upper='ABCDEFGHJKLMNPQRSTUVWXYZ'
  local lower='abcdefghijkmnopqrstuvwxyz'
  local digit='23456789'
  local special='@#$%&*+-=?'
  local all="${upper}${lower}${digit}${special}"
  local out=""
  local sets=("$upper" "$lower" "$digit" "$special")
  local s c i
  for s in "${sets[@]}"; do
    c=$(od -An -N1 -tu1 /dev/urandom | tr -d ' ')
    out+="${s:$((c % ${#s})):1}"
  done
  for i in $(seq 1 12); do
    c=$(od -An -N1 -tu1 /dev/urandom | tr -d ' ')
    out+="${all:$((c % ${#all})):1}"
  done
  local arr=() j tmp
  for ((i=0; i<${#out}; i++)); do arr+=("${out:i:1}"); done
  for ((i=${#arr[@]}-1; i>0; i--)); do
    c=$(od -An -N1 -tu1 /dev/urandom | tr -d ' ')
    j=$((c % (i+1)))
    tmp="${arr[$i]}"; arr[$i]="${arr[$j]}"; arr[$j]="$tmp"
  done
  printf '%s' "${arr[*]}" | tr -d ' '
}

check_os() {
  [ -f /etc/os-release ] || die "无法识别系统（缺少 /etc/os-release）"
  # shellcheck disable=SC1091
  . /etc/os-release
  case "${ID:-}" in
    ubuntu) ;;
    *) warn "当前系统 ${ID:-unknown} 非 Ubuntu，继续但不保证兼容" ;;
  esac
  case "$(uname -m)" in
    x86_64|aarch64) ;;
    *) die "仅支持 x86_64 / aarch64，当前 $(uname -m)" ;;
  esac
  command -v systemctl >/dev/null || die "需要 systemd"
}

# 本地管理平台依赖：netplan 配置、路由/网桥、排查工具。
# 已安装的包不重复安装；apt 不可用时仅提示，不阻断 Agent 安装。
ensure_tools() {
  local missing=""
  for bin in netplan ip ping ss ifconfig tcpdump traceroute netstat; do
    command -v "$bin" >/dev/null 2>&1 || missing="$missing $bin"
  done
  [ -z "$missing" ] && return 0
  if command -v apt-get >/dev/null 2>&1; then
    log "安装本地管理依赖：$missing"
    DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 || true
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq \
      netplan.io iproute2 iputils-ping net-tools tcpdump traceroute >/dev/null 2>&1 || \
      warn "部分依赖安装失败，请在设备上手动安装：$missing"
  else
    warn "缺少命令：$missing（当前系统无 apt-get，请手动安装）"
  fi
}

need_tun() {
  mkdir -p /dev/net
  if [ ! -c /dev/net/tun ]; then
    modprobe tun 2>/dev/null || true
    [ -c /dev/net/tun ] && chmod 600 /dev/net/tun
  fi
  [ -c /dev/net/tun ] || die "/dev/net/tun 不可用：请确认内核已加载 tun 模块（modprobe tun）"
}

# 安装程序到统一目录、生成设备标识与强密码管理口令、准备状态目录。
prepare_files() {
  [ -x "$PKG_DIR/sdwan-agent" ] || die "安装包缺少 sdwan-agent：$PKG_DIR"
  [ -x "$PKG_DIR/nebula" ] || die "安装包缺少 nebula：$PKG_DIR"
  need_tun
  ensure_tools

  log "程序目录：$APP_DIR（程序/配置/数据/状态全部在此目录，端口 $WEB_PORT）"
  install -d -m 0755 "$APP_DIR"
  install -m 0755 "$PKG_DIR/sdwan-agent" "${APP_DIR}/sdwan-agent"
  install -m 0755 "$PKG_DIR/nebula" "${APP_DIR}/nebula"
  install -d -m 0700 "$STATE_DIR" "$DATA_ROOT"

  # 不可变设备标识：优先按核心硬件派生（重装系统不变），可选显式指定；写入后只读。
  if [ ! -f "$DEVICE_ID_FILE" ]; then
    local did="${DEVICE_ID:-}"
    if [ -n "$did" ]; then
      case "$did" in *$'\n'*|*' '*) die "设备标识不能包含空格或换行" ;; esac
      [[ "$did" =~ ^[A-Za-z0-9-]{8,64}$ ]] || die "设备标识需为 8-64 位字母数字/短横线"
      printf '%s\n' "$did" > "$DEVICE_ID_FILE"
      log "已写入指定的设备唯一标识：$did"
    else
      log "设备唯一标识将在首次启动时按核心硬件派生"
    fi
    [ -n "$did" ] && chmod 444 "$DEVICE_ID_FILE"
  else
    DEVICE_ID="$(cat "$DEVICE_ID_FILE")"
    log "沿用已有设备标识：$DEVICE_ID"
  fi

  # 管理口令：强制强密码；未指定则生成 16 位强口令
  if [ -n "$WEB_PIN" ]; then
    validate_pin "$WEB_PIN" || die "口令不满足强密码策略：至少 8 位，且包含大写/小写/数字/特殊字符中的至少三类"
    printf '%s\n' "$WEB_PIN" > "$PIN_FILE"
    chmod 600 "$PIN_FILE"
    log "已设置管理口令（--pin 指定）"
    WEB_PIN=""
  elif [ ! -f "$PIN_FILE" ]; then
    WEB_PIN="$(gen_pin)"
    validate_pin "$WEB_PIN" || die "生成口令失败"
    printf '%s\n' "$WEB_PIN" > "$PIN_FILE"
    chmod 600 "$PIN_FILE"
    log "已生成 16 位强口令管理口令"
  else
    WEB_PIN="$(cat "$PIN_FILE")"
    if ! validate_pin "$WEB_PIN"; then
      warn "现有口令不满足强密码策略（旧版本 6 位 PIN？），请用 --pin 重新设置后再启动"
    fi
  fi
}

# 写配置模板（保留已有配置）；控制器地址/令牌仅作预置，注册在 Web 完成
write_config() {
  if [ -f "$CONFIG_FILE" ]; then
    log "已存在 $CONFIG_FILE，保留现有配置"
    return 0
  fi
  local template="$PKG_DIR/configs/agent.yaml"
  local tmp
  tmp="$(mktemp)"
  if [ -f "$template" ]; then
    cp "$template" "$tmp"
  else
    cat > "$tmp" <<'YAML'
sdwan:
  public_url: ""
  data_dir: ""
  nebula_bin: ""
  agent:
    controller_url: ""
    enroll_token: ""
    data_dir: ""
    nebula_bin: ""
    interface: ""
    backup_interface: ""
    netwatch_interval: 10s
    manage_nebula: true
    heartbeat_interval: 5s
    state_dir: ""
    device_id_file: ""
    setup_path: ""
    web_listen: 0.0.0.0:8181
    web_pin_file: ""
YAML
  fi
  # 所有路径统一指向程序目录；用 sed 替换避免 yaml 解析依赖
  sed -i \
    -e "s#^\( *\)data_dir: .*#\1data_dir: ${DATA_ROOT}#" \
    -e "s#^\( *\)state_dir: .*#\1state_dir: ${STATE_DIR}#" \
    -e "s#^\( *\)nebula_bin: .*#\1nebula_bin: ${APP_DIR}/nebula#" \
    -e "s#^\( *\)device_id_file: .*#\1device_id_file: ${DEVICE_ID_FILE}#" \
    -e "s#^\( *\)setup_path: .*#\1setup_path: ${APP_DIR}/setup.json#" \
    -e "s#^\( *\)web_listen: .*#\1web_listen: 0.0.0.0:${WEB_PORT}#" \
    -e "s#^\( *\)web_pin_file: .*#\1web_pin_file: ${PIN_FILE}#" \
    "$tmp"
  # 预留的控制器地址/令牌（可选预置；注册仍以 Web 操作为准）
  if [ -n "$CONTROLLER" ]; then
    CONTROLLER="$CONTROLLER" python3 - "$tmp" <<'PY'
import os, sys
p = sys.argv[1]
c = os.environ["CONTROLLER"].strip().rstrip("/")
lines, in_agent = [], False
for line in open(p, encoding="utf-8"):
    s = line.strip()
    if s.startswith("agent:"):
        in_agent = True
    if in_agent and s.startswith("controller_url:"):
        line = "    controller_url: %s\n" % c
    lines.append(line)
open(p, "w", encoding="utf-8").write("".join(lines))
PY
  fi
  install -m 0600 "$tmp" "$CONFIG_FILE"
  rm -f "$tmp"
}

install_service() {
  local extra=""
  [ -n "$SN" ] && extra+=" -sn $(printf '%q' "$SN")"
  [ -n "$PUBLIC_IP" ] && extra+=" --public-ip $(printf '%q' "$PUBLIC_IP")"

  log "注册 systemd 服务 $SERVICE"
  cat > "/etc/systemd/system/${SERVICE}.service" <<EOF
[Unit]
Description=SD-WAN Node Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=${APP_DIR}
ExecStart=${APP_DIR}/sdwan-agent -c ${CONFIG_FILE}${extra}
Restart=always
RestartSec=5
LimitNOFILE=65536
# 本地设备管理需要：网络配置(CAP_NET_ADMIN)、抓包(CAP_NET_RAW)、本地 Web(CAP_NET_BIND_SERVICE)、
# 修改系统时间(CAP_SYS_TIME)、设置主机名(CAP_SYS_ADMIN)。
AmbientCapabilities=CAP_NET_ADMIN CAP_NET_RAW CAP_NET_BIND_SERVICE CAP_SYS_TIME CAP_SYS_ADMIN
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW CAP_NET_BIND_SERVICE CAP_SYS_TIME CAP_SYS_ADMIN
NoNewPrivileges=true
ProtectSystem=full
# 运行期允许本地管理平台写入以下系统配置路径（Netplan/DNS/主机名/时区/NTP）与程序目录。
ReadWritePaths=-/etc/netplan -${APP_DIR#/} -/etc/resolv.conf -/etc/hostname -/etc/timezone -/etc/localtime -/etc/systemd/timesyncd.conf

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
}

install_agent() {
  check_os
  prepare_files
  write_config
  install_service
  systemctl enable --now "$SERVICE"
  sleep 2
  if systemctl is-active --quiet "$SERVICE"; then
    log "Agent 已启动"
  else
    warn "Agent 未保持运行，查看日志：journalctl -u $SERVICE -n 50 --no-pager"
  fi
  print_next_steps
}

print_next_steps() {
  local ip
  ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
  [ -n "$ip" ] || ip="<设备IP>"
  local did=""
  [ -f "$DEVICE_ID_FILE" ] && did="$(cat "$DEVICE_ID_FILE")"
  cat <<EOF

============================================================
 SD-WAN 节点预安装完成
------------------------------------------------------------
 程序目录     : ${APP_DIR}（程序/配置/数据/状态均在此目录）
 本地管理平台 : http://${ip}:${WEB_PORT}
 管理口令     : ${WEB_PIN:-（已设置，可用 sudo bash $0 --show-pin 查看）}
 设备唯一标识 : ${did:-（首次启动后生成，见本地平台注册页）}
 服务名       : ${SERVICE}
 配置文件     : ${CONFIG_FILE}
------------------------------------------------------------
 下一步（现场操作，全部在浏览器完成）：
 1) 打开 http://${ip}:${WEB_PORT} ，页面直接进入「设备注册」并显示 device-id
 2) 记录下 device-id，在控制面「SD-WAN → 设备库存」入库（型号/仓库/批次）
 3) 在控制面「设备库存」执行出库，并在「节点管理 → 入网令牌」创建一次性令牌
 4) 回到注册页填写控制器地址与入网令牌 → 提交注册
 5) 控制面「节点管理」审批该节点，状态变为在线即接入完成
------------------------------------------------------------
 常用命令：
  systemctl status ${SERVICE} --no-pager
  journalctl -u ${SERVICE} -n 100 --no-pager
  sudo bash $0 --show-pin
  sudo bash $0 --status
============================================================
EOF
}

show_pin() {
  [ -f "$PIN_FILE" ] || die "未找到口令文件 $PIN_FILE"
  echo "管理口令：$(cat "$PIN_FILE")"
}

status_agent() {
  systemctl status "$SERVICE" --no-pager 2>/dev/null || true
  echo
  if [ -f "${STATE_DIR}/state.json" ]; then
    python3 - "${STATE_DIR}/state.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
print("节点ID:", d.get("nodeId") or "-")
print("SN   :", d.get("sn") or "-")
print("管理地址:", d.get("mgmtUrl") or "HTTP")
tok = d.get("agentToken", "")
print("Agent令牌:", (tok[:8] + "…") if tok else "-（未入网）")
print("已应用网络配置:", d.get("appliedVersions") or {})
PY
  else
    echo "尚未入网（等待现场注册/控制面审批）"
  fi
  if [ -f "${STATE_DIR}/registry.json" ]; then
    echo "现场注册: 已注册"
  else
    echo "现场注册: 未注册（请在本地 Web 注册页填写控制器地址与令牌）"
  fi
}

uninstall_agent() {
  systemctl disable --now "$SERVICE" 2>/dev/null || true
  rm -f "/etc/systemd/system/${SERVICE}.service"
  rm -rf "/etc/systemd/system/${SERVICE}.service.d"
  systemctl daemon-reload
  # 移除程序与配置；--purge 时连同数据/状态一起删除整个程序目录
  rm -f "${APP_DIR}/sdwan-agent" "${APP_DIR}/nebula" "${APP_DIR}/agent.yaml"
  if [ "$PURGE" -eq 1 ]; then
    rm -rf "$APP_DIR"
    log "已卸载并删除程序目录 $APP_DIR（含配置/数据/状态）"
  else
    rmdir "$APP_DIR" 2>/dev/null || true
    log "已卸载（配置/数据保留在 $APP_DIR，如需彻底删除请加 --purge）"
  fi
}

case "$ACTION" in
  install) install_agent ;;
  show-pin) show_pin ;;
  status) status_agent ;;
  uninstall) uninstall_agent ;;
esac
