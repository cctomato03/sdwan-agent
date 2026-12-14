# SD-WAN 数据面（Agent）

基于 [slackhq/nebula](https://github.com/slackhq/nebula) 的 SD-WAN **数据面节点工程**。
部署在分支节点 / 终端盒子上的常驻进程，负责：

- **零接触入网（ZTP）**：凭一次性入网令牌向控制面注册、审批后领取证书与长期令牌；
- **心跳与配置同步**：周期心跳上报状态，按版本拉取/回执虚拟网络配置；
- **Nebula 进程托管**：每个虚拟网络一个独立 Nebula 实例（独立 tun 设备、独立 CA/证书）；
- **角色运行**：`member`（成员）/ `relay`（中继）/ `lighthouse`（灯塔）由控制面按配置分配，
  同一 Agent 二进制无需为角色区分安装；
- **设备本地管理界面**：PIN 保护的 `:8181` 本地页，现场填写控制器地址与入网令牌；
- **不可变设备标识**：首次安装生成 `/etc/sdwan/device-id`，用于库存台账对账与入网身份校验。

配套控制面仓库：[cctomato03/sdwan-controller](https://github.com/cctomato03/sdwan-controller)

## 仓库结构

```text
cmd/agent/          入口（薄）
internal/agent/     入网/心跳/配置同步/本地 Web/设备标识
internal/nebula/    Nebula 配置模型与多实例进程托管
internal/protocol/  与控制面共享的协议 DTO 与错误码（两侧副本必须一致）
internal/config/    节点侧配置加载（sdwan.agent.*）
pkg/errs/           通用错误工具
scripts/            build.sh / node-install.sh
configs/agent.yaml  节点配置样例
```

## 协议一致性约定

`internal/protocol/` 与控制面仓库的同名包是同一份契约的副本。修改任何字段、
JSON 标签或错误码都视为**协议变更**，必须同步另一侧并在 PR 中说明。
破坏性变更递增 `protocol.ProtocolVersion`。

## 构建

```bash
bash scripts/build.sh          # 本机架构 → bin/
bash scripts/build.sh --all    # amd64+arm64 发布包 → dist/
go test ./... -count=1         # 单测（含协议反序列化、实例托管）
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

`testbed`（多容器组网测试）随控制面仓库维护；本仓库的 81 条运行时用例由
控制面仓库的 `testbed/` 编排，Agent 产物通过
`go build ./cmd/agent` 或本仓库发布包提供。
