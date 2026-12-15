# SD-WAN 数据面（Agent）

基于 [slackhq/nebula](https://github.com/slackhq/nebula) 的 SD-WAN **数据面节点工程**。
部署在分支节点 / 终端盒子上的常驻进程，负责：

- **零接触入网（ZTP）**：凭一次性入网令牌向控制面注册、审批后领取证书与长期令牌；
- **心跳与配置同步**：周期心跳上报状态，按版本拉取/回执虚拟网络配置；
- **Nebula 进程托管**：每个虚拟网络一个独立 Nebula 实例（独立 tun 设备、独立 CA/证书）；
- **角色运行**：`member`（成员）/ `relay`（中继）/ `lighthouse`（灯塔）由控制面按配置分配，
  同一 Agent 二进制无需为角色区分安装；
- **设备本地管理平台**：基于 **Web Basic 脚手架**（Vue 3 + Web Admin Pro + Go/Gin + JWT），
  PIN 保护，地址 `http://<设备IP>:8181/`，包含设备概况、连接控制面、本地设备、运行日志、关于/改 PIN；
- **不可变设备标识**：首次安装生成 `/etc/sdwan/device-id`，用于库存台账对账与入网身份校验。

配套控制面仓库：[cctomato03/sdwan-controller](https://github.com/cctomato03/sdwan-controller)

## 仓库结构

```text
cmd/agent/            入口（薄）
internal/agent/       入网/心跳/配置同步/状态/日志缓冲/本地管理平台后端（Gin，含嵌入 webdist）
internal/nebula/      Nebula 配置模型与多实例进程托管
internal/protocol/    与控制面共享的协议 DTO 与错误码（两侧副本必须一致）
internal/config/      节点侧配置加载（sdwan.agent.*）
pkg/errs/             通用错误工具
web/                  本地管理平台前端源码（Web Basic 脚手架：Vue 3 + Web Admin Pro）
scripts/              build.sh / node-install.sh / check-protocol.sh
configs/agent.yaml    节点配置样例
```

## 本地管理平台（基于 Web Basic 脚手架）

前端以 [web-basic](../../web-basic)（Web Admin Pro）为基座：动态路由 + 后端菜单驱动 +
统一布局/主题/工作标签页；后端按脚手架约定提供认证、站点配置与菜单路由接口。
与脚手架后台的区别：设备侧不依赖 MySQL/Redis，认证使用设备 PIN + JWT，菜单固定为设备页面。

| 页面 | 路径 | 说明 |
|---|---|---|
| 登录 | `/#/auth/login` | 6 位 PIN，错 5 次锁定 1 分钟 |
| 设备概况 | `/#/overview` | 设备唯一标识、连接阶段、库存/型号/项目、已下发网络 |
| 连接控制面 | `/#/connection` | 填写控制器地址与入网令牌，保存后自动重启 |
| 本地设备 | `/#/device` | 系统信息、网卡列表 |
| 运行日志 | `/#/logs` | 最近 100–500 条日志（内存缓冲） |
| 关于 | `/#/about` | 版本、协议版本、修改 PIN |

### 后端接口（脚手架约定）

| 接口 | 鉴权 | 说明 |
|---|---|---|
| `POST /api/v1/auth/login` | — | PIN 登录（`password`/`pin`），返回 access/refresh Token |
| `POST /api/v1/auth/refresh` | — | 刷新 access Token |
| `POST /api/v1/auth/logout` | — | 退出 |
| `GET /api/v1/auth/userinfo` | Bearer | 当前用户（设备管理员） |
| `GET /api/v1/auth/routes` | Bearer | 菜单路由（5 个设备页面） |
| `GET /api/v1/auth/captcha` | — | 返回 `enabled:false` |
| `GET /api/v1/public/site-config` | — | 站点名称/登录页文案 |
| `GET /api/v1/public/password-policy` | — | PIN 规则 |
| `GET /api/v1/system/configs/public` | — | 登录交互开关（关闭滑块/验证码） |
| `GET /api/v1/agent/status` | Bearer | 设备身份、连接阶段、授权、网络 |
| `POST /api/v1/agent/config` | Bearer | 保存控制器地址与令牌，重启 Agent |
| `POST /api/v1/agent/restart` | Bearer | 仅重启 Agent |
| `GET /api/v1/agent/device` | Bearer | 系统信息与网卡 |
| `GET /api/v1/agent/logs` | Bearer | 内存日志（`?limit=` 1–500） |
| `GET /api/v1/agent/version` | Bearer | Agent/Nebula/协议版本 |
| `POST /api/v1/agent/pin` | Bearer | 修改本地 PIN |

JWT 密钥持久化在 `<state_dir>/web-jwt.key`；access 有效期 12 小时，refresh 7 天。

### 前端开发

```bash
cd web
corepack pnpm install
corepack pnpm dev      # http://localhost:5173，/api 代理到 127.0.0.1:8181
corepack pnpm build    # 类型检查 + 构建；产物 web/dist，scripts/build.sh 同步到 internal/agent/webdist
```

## 协议一致性约定

`internal/protocol/` 与控制面仓库的同名包是同一份契约的副本。修改任何字段、
JSON 标签或错误码都视为**协议变更**，必须同步另一侧并在 PR 中说明。
破坏性变更递增 `protocol.ProtocolVersion`。两侧 CI 都会检出对方仓库并执行（仓库改为私有时需配置 `CROSS_REPO_TOKEN` PAT）：

```bash
bash scripts/check-protocol.sh /path/to/sdwan-controller
```

## 构建

```bash
bash scripts/build.sh          # 本机架构 → bin/
bash scripts/build.sh --all    # amd64+arm64 发布包 → dist/（含 node-install.sh）
go test ./... -count=1         # 单测（协议、入网、配置、实例托管、本地 Web）
```

## 节点安装

发布包内含 `node-install.sh`：

```bash
sudo bash node-install.sh --controller https://sdwan.example.com --token <一次性入网令牌>
sudo bash node-install.sh --status
```

安装脚本自动生成设备唯一标识与本地页 PIN，注册 systemd 服务；
控制面审批后隧道自动建立。

## 测试

多容器组网回归（81 条运行时用例）由控制面仓库的 `testbed/` 编排：
`testbed/build-artifacts.sh` 默认从同级目录 `../sdwan-agent` 取 Agent 与 Nebula 源码构建，
也可用 `AGENT_REPO` 指定路径。
