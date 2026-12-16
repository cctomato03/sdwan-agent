#!/usr/bin/env bash
# SD-WAN 节点 Agent 安装/卸载脚本（面向 Ubuntu 22.04/24.04，x86_64 / ARM64）
#
# 安装包目录（internal/agent/install/，会随控制器镜像 / 发布包分发）：
#   sdwan-agent        节点 Agent 二进制
#   nebula             Nebula 数据面二进制
#   node-install.sh    本脚本
#   configs/           默认配置（package 时由 configs/config.yaml 生成）
#
# 用法：
#   sudo bash node-install.sh --controller https://sdwan.example.com --token 一次性入网令牌 [--sn SN] [--ip 公网IP]
#   sudo bash node-install.sh --prepare     # 仓库预安装：装程序/依赖并生成设备标识与 PIN，不启动服务
#   sudo bash node-install.sh --status      # 查看状态
#   sudo bash node-install.sh --uninstall   # 卸载（保留数据目录，加 --purge 一并删除）
#
# 说明：
#   - 只支持 Ubuntu 22.04/24.04；Root 权限；systemd 托管。
#   - 入网令牌只写入 /etc/sdwan/agent.yaml（0600），不会出现在命令行历史外的日志里。
#   - 入网+审批由控制面完成：节点启动后会出现在「节点管理 → 待审批」。
set -euo pipefail

PKG_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALL_DIR=/opt/sdwan
CONF_DIR=/etc/sdwan
DATA_DIR=/var/lib/sdwan
SERVICE=sdwan-agent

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

usage() { sed -n '2,22p' "$0" | sed 's/^# \{0,1\}//'; exit 0; }

while [ $# -gt 0 ]; do
  case "$1" in
    --controller) CONTROLLER="${2:-}"; shift ;;
    --token)      TOKEN="${2:-}"; shift ;;
    --sn)         SN="${2:-}"; shift ;;
    --ip|--public-ip) PUBLIC_IP="${2:-}"; shift ;;
    --prepare)    ACTION=prepare ;;
    --device-id)  DEVICE_ID="${2:-}"; shift ;;
    --status)     ACTION=status ;;
    --uninstall)  ACTION=uninstall ;;
    --purge)      PURGE=1 ;;
    -h|--help)    usage ;;
    *) die "未知参数: $1（--help 查看用法）" ;;
  esac
  shift
done

if [ "$(id -u)" -ne 0 ]; then
  die "请使用 sudo 执行：sudo bash $0 --controller <地址> --token <令牌>"
fi

check_os() {
  [ -f /etc/os-release ] || die "无法识别系统（缺少 /etc/os-release）"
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

# 安装程序、生成不可变设备标识与本地 PIN（install / prepare 共用）。
prepare_files() {
  [ -x "$PKG_DIR/sdwan-agent" ] || die "安装包缺少 sdwan-agent：$PKG_DIR"
  [ -x "$PKG_DIR/nebula" ] || die "安装包缺少 nebula：$PKG_DIR"
  need_tun
  ensure_tools

  log "安装二进制到 $INSTALL_DIR"
  install -d -m 0755 "$INSTALL_DIR" "$CONF_DIR"
  install -m 0755 "$PKG_DIR/sdwan-agent" "$INSTALL_DIR/sdwan-agent"
  install -m 0755 "$PKG_DIR/nebula" "$INSTALL_DIR/nebula"
  install -d -m 0700 "$DATA_DIR" "$DATA_DIR/state"

  # 不可变设备标识：首次安装生成，之后永不改变；库存/入网/本地 Web 三方对账都靠它。
  if [ ! -f /etc/sdwan/device-id ]; then
    local did="${DEVICE_ID:-}"
    [ -n "$did" ] || did="$(cat /proc/sys/kernel/random/uuid 2>/dev/null || openssl rand -hex 16)"
    case "$did" in *$'\n'*|*' '*) die "设备标识不能包含空格或换行" ;; esac
    printf '%s\n' "$did" > /etc/sdwan/device-id
    chmod 444 /etc/sdwan/device-id
    DEVICE_ID="$did"
    log "已写入设备唯一标识：$did"
  else
    DEVICE_ID="$(cat /etc/sdwan/device-id)"
    log "沿用已有设备标识：$DEVICE_ID"
  fi
  # 本地管理界面 PIN：首次安装生成并打印，现场人员凭 PIN 访问 http://<设备IP>:8181
  if [ ! -f /etc/sdwan/web-pin ]; then
    local pin
    pin="$(od -An -N4 -tu4 /dev/urandom | awk '{printf "%06d", $1 % 1000000}')"
    printf '%s\n' "$pin" > /etc/sdwan/web-pin
    chmod 600 /etc/sdwan/web-pin
    WEB_PIN="$pin"
  else
    WEB_PIN="$(cat /etc/sdwan/web-pin)"
  fi
}

prepare_agent() {
  check_os
  prepare_files
  # 仓库阶段只落配置模板，控制器地址/令牌在出库现场填写。
  if [ ! -f "$CONF_DIR/agent.yaml" ]; then
    if [ -f "$PKG_DIR/configs/agent.yaml" ]; then
      install -m 0600 "$PKG_DIR/configs/agent.yaml" "$CONF_DIR/agent.yaml"
    else
      cat > "$CONF_DIR/agent.yaml" <<'YAML'
sdwan:
  public_url: ""
  data_dir: /var/lib/sdwan
  nebula_bin: /opt/sdwan/nebula
  agent:
    controller_url: ""
    enroll_token: ""
    data_dir: /var/lib/sdwan
    nebula_bin: /opt/sdwan/nebula
    manage_nebula: true
    heartbeat_interval: 5s
    state_dir: /var/lib/sdwan/state
    device_id_file: /etc/sdwan/device-id
    setup_path: /etc/sdwan/setup.json
    web_listen: 0.0.0.0:8181
    web_pin_file: /etc/sdwan/web-pin
YAML
      chmod 600 "$CONF_DIR/agent.yaml"
    fi
  else
    log "已存在 $CONF_DIR/agent.yaml，保留现有配置"
  fi
  log "仓库预安装完成（未注册、未启动服务）"
  log "设备唯一标识：$DEVICE_ID"
  log "本地 PIN：$WEB_PIN"
  log "出库到现场后执行：sudo bash node-install.sh --controller <控制面地址>"
}

install_agent() {
  check_os
  [ -n "$CONTROLLER" ] || die "缺少 --controller（控制器 Web 地址，如 https://sdwan.example.com）"
  prepare_files

  if [ -f "$CONF_DIR/agent.yaml" ] && [ -z "$TOKEN" ]; then
    log "已存在 $CONF_DIR/agent.yaml 且未提供 --token，保留现有配置"
  else
    [ -n "$TOKEN" ] || die "首次安装必须提供 --token（在「节点管理 → 入网令牌」创建）"
    local template="$PKG_DIR/configs/agent.yaml"
    local template_tmp=""
    if [ ! -f "$template" ]; then
      template_tmp="$(mktemp)"
      template="$template_tmp"
      cat > "$template" <<'YAML'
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
    local tmp
    tmp="$(mktemp)"
    # token 含特殊字符时安全写入：用 python 处理 YAML 标量
    CONTROLLER="$CONTROLLER" TOKEN="$TOKEN" python3 - "$template" "$tmp" <<'PY'
import os, sys
src, dst = sys.argv[1], sys.argv[2]
controller = os.environ["CONTROLLER"].strip().rstrip("/")
token = os.environ["TOKEN"].strip()
lines, in_agent = [], False
for line in open(src, encoding="utf-8"):
    stripped = line.strip()
    if stripped.startswith("agent:"):
        in_agent = True
    if in_agent and stripped.startswith("controller_url:"):
        line = "    controller_url: %s\n" % controller
    if in_agent and stripped.startswith("enroll_token:"):
        line = '    enroll_token: "%s"\n' % token.replace('"', '\\"')
    in_agent = in_agent and (line.startswith("    ") or stripped == "" or stripped.startswith("agent:"))
    lines.append(line)
open(dst, "w", encoding="utf-8").write("".join(lines))
PY
    install -m 0600 "$tmp" "$CONF_DIR/agent.yaml"
    rm -f "$tmp" "$template_tmp"
  fi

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
ReadWritePaths=-/etc/netplan -/etc/sdwan -/etc/resolv.conf -/etc/hostname -/etc/timezone -/etc/localtime -/etc/systemd/timesyncd.conf
StateDirectory=sdwan

[Install]
WantedBy=multi-user.target
EOF

  systemctl daemon-reload
  systemctl enable --now "$SERVICE"
  sleep 2
  if systemctl is-active --quiet "$SERVICE"; then
    log "Agent 已启动。下一步：在 Web「SDWAN → 节点管理」审批该节点（状态会显示为待审批）"
    log "设备本地管理界面：http://<设备IP>:8181   PIN：${WEB_PIN:-（见 /etc/sdwan/web-pin）}"
    log "设备唯一标识：$(cat /etc/sdwan/device-id)"
  else
    warn "Agent 未保持运行，查看日志：journalctl -u $SERVICE -n 50 --no-pager"
  fi
}

status_agent() {
  systemctl status "$SERVICE" --no-pager 2>/dev/null || true
  echo
  if [ -f "$DATA_DIR/state/state.json" ]; then
    python3 - "$DATA_DIR/state/state.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
print("节点ID:", d.get("nodeId"))
print("SN   :", d.get("sn"))
print("管理地址:", d.get("mgmtUrl") or "HTTP")
tok = d.get("agentToken", "")
print("Agent令牌:", (tok[:8] + "…") if tok else "-")
print("已应用网络配置:", d.get("appliedVersions") or {})
PY
  else
    echo "尚未领取凭据（等待审批或入网中）"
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
    log "已卸载并删除数据目录 $DATA_DIR"
  else
    log "已卸载（数据保留在 $DATA_DIR，如需删除加 --purge）"
  fi
}

case "$ACTION" in
  install) install_agent ;;
  prepare) prepare_agent ;;
  status) status_agent ;;
  uninstall) uninstall_agent ;;
esac
