#!/usr/bin/env bash
# SD-WAN 节点 Agent 安装脚本（面向 Ubuntu 22.04/24.04，x86_64 / ARM64）
#
# 仓库/出厂预装用：安装程序、生成硬件派生设备标识、生成强密码管理口令、注册 systemd 服务。
# 设备上电后由现场人员在本地 Web（默认 8181）完成「注册」（填控制面地址 + 一次性入网令牌）
# 并等待控制面审批，全程无需再执行脚本。
#
# 安装包目录：
#   sdwan-agent        节点 Agent 二进制
#   nebula             Nebula 数据面二进制
#   node-install.sh    本脚本
#   configs/           默认配置模板（agent.yaml）
#
# 用法：
#   sudo bash node-install.sh [--install-dir DIR] [--conf-dir DIR] [--data-dir DIR]
#                             [--port 8181] [--pin 强密码] [--device-id ID]
#                             [--controller URL] [--token 令牌] [--sn SN] [--ip 公网IP]
#   sudo bash node-install.sh --show-pin    # 查看当前管理口令（root）
#   sudo bash node-install.sh --status      # 查看服务与注册/入网状态
#   sudo bash node-install.sh --uninstall   # 卸载（保留数据目录，加 --purge 一并删除）
#
# 说明：
#   - 只支持 Ubuntu 22.04/24.04；Root 权限；systemd 托管。
#   - 设备标识按主板 DMI UUID/主板序列号/系统盘序列号派生，重装系统不变；
#     仅核心硬件更换才会变化。可用 --device-id 显式指定（写入后只读）。
#   - 管理口令强制为强密码：≥8 位且包含大写/小写/数字/特殊字符中的至少三类。
#     不指定 --pin 时自动生成 16 位强口令并打印一次（也可之后用 --show-pin 查看）。
#   - 默认不写控制器地址/令牌：注册在本地 Web 完成。传入 --controller/--token 时作为
#     预置值写入（兼容旧流程），仍需在 Web 上确认注册。
set -euo pipefail

PKG_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# 默认路径（可用参数/环境变量覆盖）
INSTALL_DIR="${SDWAN_INSTALL_DIR:-/opt/sdwan}"
CONF_DIR="${SDWAN_CONF_DIR:-/etc/sdwan}"
DATA_DIR="${SDWAN_DATA_DIR:-/var/lib/sdwan}"
SERVICE="${SDWAN_SERVICE:-sdwan-agent}"
WEB_PORT="${SDWAN_WEB_PORT:-8181}"

CONTROLLER=""
TOKEN=""
SN=""
PUBLIC_IP=""
ACTION=install
PURGE=0
DEVICE_ID=""
WEB_PIN=""
PIN_FILE=""

log()  { printf '\033[32m[agent]\033[0m %s\n' "$*"; }
warn() { printf '\033[33m[agent]\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[31m[agent]\033[0m %s\n' "$*" >&2; exit 1; }

usage() { sed -n '2,32p' "$0" | sed 's/^# \{0,1\}//'; exit 0; }

while [ $# -gt 0 ]; do
  case "$1" in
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

PIN_FILE="${CONF_DIR}/web-pin"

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
  # 简单洗牌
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

# 安装程序、生成硬件派生设备标识与强密码管理口令。
prepare_files() {
  [ -x "$PKG_DIR/sdwan-agent" ] || die "安装包缺少 sdwan-agent：$PKG_DIR"
  [ -x "$PKG_DIR/nebula" ] || die "安装包缺少 nebula：$PKG_DIR"
  need_tun
  ensure_tools

  log "安装目录：$INSTALL_DIR  配置：$CONF_DIR  数据：$DATA_DIR  端口：$WEB_PORT"
  install -d -m 0755 "$INSTALL_DIR" "$CONF_DIR"
  install -m 0755 "$PKG_DIR/sdwan-agent" "$INSTALL_DIR/sdwan-agent"
  install -m 0755 "$PKG_DIR/nebula" "$INSTALL_DIR/nebula"
  install -d -m 0700 "$DATA_DIR" "$DATA_DIR/state"

  # 不可变设备标识：优先按核心硬件派生（重装系统不变），可选显式指定；写入后只读。
  if [ ! -f "${CONF_DIR}/device-id" ]; then
    local did="${DEVICE_ID:-}"
    if [ -n "$did" ]; then
      case "$did" in *$'\n'*|*' '*) die "设备标识不能包含空格或换行" ;; esac
      [[ "$did" =~ ^[A-Za-z0-9-]{8,64}$ ]] || die "设备标识需为 8-64 位字母数字/短横线"
      printf '%s\n' "$did" > "${CONF_DIR}/device-id"
      log "已写入指定的设备唯一标识：$did"
    else
      # 由 Agent 首次启动时按硬件派生并落盘（同一硬件重装后结果一致）
      log "设备唯一标识将在首次启动时按核心硬件派生"
    fi
    [ -n "$did" ] && chmod 444 "${CONF_DIR}/device-id"
  else
    DEVICE_ID="$(cat "${CONF_DIR}/device-id")"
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
  if [ -f "$CONF_DIR/agent.yaml" ]; then
    log "已存在 $CONF_DIR/agent.yaml，保留现有配置"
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
  data_dir: /var/lib/sdwan
  nebula_bin: /opt/sdwan/nebula
  agent:
    controller_url: ""
    enroll_token: ""
    data_dir: /var/lib/sdwan
    nebula_bin: /opt/sdwan/nebula
    interface: ""
    backup_interface: ""
    netwatch_interval: 10s
    manage_nebula: true
    heartbeat_interval: 5s
    state_dir: /var/lib/sdwan/state
    device_id_file: /etc/sdwan/device-id
    setup_path: /etc/sdwan/setup.json
    web_listen: 0.0.0.0:8181
    web_pin_file: /etc/sdwan/web-pin
YAML
  fi
  # 用 sed 替换路径/端口/预置地址（避免 yaml 解析依赖）
  sed -i \
    -e "s#^\( *\)data_dir: .*#\1data_dir: ${DATA_DIR}#" \
    -e "s#^\( *\)state_dir: .*#\1state_dir: ${DATA_DIR}/state#" \
    -e "s#^\( *\)nebula_bin: .*#\1nebula_bin: ${INSTALL_DIR}/nebula#" \
    -e "s#^\( *\)device_id_file: .*#\1device_id_file: ${CONF_DIR}/device-id#" \
    -e "s#^\( *\)setup_path: .*#\1setup_path: ${DATA_DIR}/setup.json#" \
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
  install -m 0600 "$tmp" "$CONF_DIR/agent.yaml"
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
ExecStart=${INSTALL_DIR}/sdwan-agent -c ${CONF_DIR}/agent.yaml${extra}
Restart=always
RestartSec=5
LimitNOFILE=65536
# 本地设备管理需要：网络配置(CAP_NET_ADMIN)、抓包(CAP_NET_RAW)、本地 Web(CAP_NET_BIND_SERVICE)、
# 修改系统时间(CAP_SYS_TIME)、设置主机名(CAP_SYS_ADMIN)。
AmbientCapabilities=CAP_NET_ADMIN CAP_NET_RAW CAP_NET_BIND_SERVICE CAP_SYS_TIME CAP_SYS_ADMIN
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW CAP_NET_BIND_SERVICE CAP_SYS_TIME CAP_SYS_ADMIN
NoNewPrivileges=true
ProtectSystem=full
# 运行期允许本地管理平台写入以下系统配置路径（Netplan/DNS/主机名/时区/NTP）。
ReadWritePaths=-/etc/netplan -${CONF_DIR#/} -${DATA_DIR} -/etc/resolv.conf -/etc/hostname -/etc/timezone -/etc/localtime -/etc/systemd/timesyncd.conf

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
  [ -f "${CONF_DIR}/device-id" ] && did="$(cat "${CONF_DIR}/device-id")"
  cat <<EOF

============================================================
 SD-WAN 节点预安装完成
------------------------------------------------------------
 本地管理平台 : http://${ip}:${WEB_PORT}
 管理口令     : ${WEB_PIN:-（已设置，可用 sudo bash $0 --show-pin 查看）}
 设备唯一标识 : ${did:-（首次启动后生成，见本地平台注册页）}
 服务名       : ${SERVICE}
 配置文件     : ${CONF_DIR}/agent.yaml
 数据目录     : ${DATA_DIR}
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
  if [ -f "${DATA_DIR}/state/state.json" ]; then
    python3 - "${DATA_DIR}/state/state.json" <<'PY'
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
  if [ -f "${DATA_DIR}/state/registry.json" ]; then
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
  rm -f "$INSTALL_DIR/sdwan-agent" "$INSTALL_DIR/nebula" "$CONF_DIR/agent.yaml"
  rmdir "$INSTALL_DIR" 2>/dev/null || true
  rmdir "$CONF_DIR" 2>/dev/null || true
  if [ "$PURGE" -eq 1 ]; then
    rm -rf "$DATA_DIR"
    log "已卸载并删除数据目录 $DATA_DIR（设备标识与口令保留）"
  else
    log "已卸载（数据保留在 $DATA_DIR，如需删除加 --purge）"
  fi
}

case "$ACTION" in
  install) install_agent ;;
  show-pin) show_pin ;;
  status) status_agent ;;
  uninstall) uninstall_agent ;;
esac