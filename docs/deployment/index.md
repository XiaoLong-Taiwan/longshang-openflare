# 部署概览

OpenFlare 将控制面与数据面拆分为独立组件，可按业务场景按需组合部署。

本指南使用 `XiaoLong-Taiwan/longshang-openflare` 的 [GitHub Releases](https://github.com/XiaoLong-Taiwan/longshang-openflare/releases)、`main` 分支脚本与 `ghcr.io/xiaolong-taiwan` 镜像命名空间。部署前请确认所需版本或标签已发布。各部署示例中的 `curl` 命令和安装脚本仅适用于可公开访问的文件与发布产物。如果仓库不公开，请通过有权限的账号获取源码和产物。如果镜像不公开，请先使用有拉取权限的账号登录 `ghcr.io`。

## 版本與發版

新版由 [Build Release](https://github.com/XiaoLong-Taiwan/longshang-openflare/actions/workflows/build-release.yml)（`.github/workflows/build-release.yml`）統一發佈。每次發行只推送一個 `vX.Y.Z.N` 四段版本標籤，例如 `v4.3.2.0`。

- 同一 GitHub Release 收錄 Server 和 CLI（Linux、macOS 的 `amd64`／`arm64` 與 Windows `amd64`），以及 Edge、DNS、Compute 和 OpenFlared（Linux `amd64`／`arm64`）原生安裝包。
- 五個映像共用同一版本標籤：`ghcr.io/xiaolong-taiwan/` 下的 `longshang-openflare`、`openflare-edge`、`openflare-dns`、`openflare-compute`、`longshang-openflared`。較新的穩定版須整套發佈成功才會提升 `latest`；手動補建不變更 `latest`。

在要發佈的提交上執行下列指令。請替換版本與標籤訊息；若用遠端名稱代替 URL，請先確認該遠端（例如 `longshang`）指向自己的發行倉庫。

```bash
git tag -a v4.3.2.0 -m "Release v4.3.2.0"
git push https://github.com/XiaoLong-Taiwan/longshang-openflare.git v4.3.2.0
```

既有 `v4.2.2` 將以原標籤指向的提交 SHA 手動補建，無須重打標籤：在 **Build Release** 選擇 **Run workflow**，將 `version` 設為 `v4.2.2`。`v4.2.2.1` 則是相容性與發版流程修訂。

## 组件分工

| 组件 | 定位 | 核心职责 | 端口与依赖 | 文档 |
| --- | --- | --- | --- | --- |
| OpenFlare Server | 控制面 | 控制台、管理 API、配置编译、任务调度与指标聚合 | 默认 `:3000`；依赖 Redis；主库支持 SQLite 或 PostgreSQL；可选 ClickHouse | [Server 部署](./server.md) |
| OpenFlare Edge | 数据面网关 | TLS 终结、WAF 过滤、缓存、Pages 托管、主动探测与反代 | `80/tcp`、`443/tcp`（容器内 `8080`/`8443`）；`19944/tcp` 隧道接入；出网访问 Server | [部署 OpenFlare Edge](./openflare-edge.md) |
| OpenFlare Compute | Wasm 应用执行器 | 准备部署版本，通过 Wasmtime 运行 WASI HTTP 应用，上报执行指标 | 同机 Unix Socket，异机主动接入 Edge | [部署 OpenFlare Compute](./openflare-compute.md) |
| OpenFlare DNS | 权威 DNS（SmartDNS） | 基于网络质量与 ECS 的权威 DNS 解析与离线快照容灾 | `53/udp`、`53/tcp`（容器内 `5353`）；出网访问 Server | [部署 OpenFlare DNS](./openflare-dns.md) |
| OpenFlared | 隧道连接器（`openflared`） | 在内网主动连接 Edge 并将流量转发至内网服务 | 无入站端口；出网访问 Server 与 Edge | [部署 OpenFlared](./openflared.md) |

## 部署路径与顺序

```mermaid
flowchart TD
    Start["评估业务场景"] --> Mode{"公网代理或内网穿透"}
    Mode -->|"公网反代 / CDN / WAF"| DeployServer["1. 部署 OpenFlare Server"]
    Mode -->|"无公网 IP 服务穿透"| DeployTunnel["部署隧道组件"]

    DeployServer --> ServerDB{"选择数据库规模"}
    ServerDB -->|"测试 / 轻量单机"| ServerLite["SQLite + Redis"]
    ServerDB -->|"标准生产"| ServerProd["PostgreSQL + Redis"]
    ServerDB -->|"大流量观测与追踪"| ServerCluster["PostgreSQL + Redis + ClickHouse + Jaeger"]

    ServerLite --> DeployEdge["2. 部署 OpenFlare Edge"]
    ServerProd --> DeployEdge
    ServerCluster --> DeployEdge

    DeployTunnel --> EnableIngress["在 Edge 启用内网穿透"]
    EnableIngress --> DeployClient["部署 OpenFlared（内网主机）"]
    DeployClient --> Finish["验证流量与节点状态"]
    DeployEdge --> Finish
```

1. **部署控制面**：按 [Server 部署](./server.md) 启动 OpenFlare Server（测试用 SQLite，生产用 PostgreSQL 与 Redis）。
2. **部署边缘网关**：按 [部署 OpenFlare Edge](./openflare-edge.md) 接入边缘节点，并在控制台分配性能策略。
3. **部署权威 DNS（可选）**：按 [部署 OpenFlare DNS](./openflare-dns.md) 部署独立解析节点并配置 NS 委派。
4. **部署隧道组件（可选）**：在 Edge 节点详情启用内网穿透，在内网主机部署 [OpenFlared](./openflared.md)；从旧独立中继迁移见 [迁移独立内网穿透中继](./relay.md)。
5. **部署边缘计算（可选）**：按 [Compute 部署指南](./openflare-compute.md) 安装节点，再按 [部署边缘计算应用](../guide/automation.md#6-部署边缘计算应用) 导入运行包并绑定站点。
6. **规划与维护**：端口与资源规划见 [部署规划与基线](./deployment.md)，更新与回滚见 [升级与维护](./upgrade.md)。


## 节点服务账号

新版 Linux 安装脚本让 Edge、Compute、连接器和 SmartDNS 使用同一系统账号 `openflare`。同机 Edge 可以通过 Compute 私有的 Unix Socket 调用执行器。各服务仍使用原有节点凭证。

已有 Edge 和 Compute 使用新版[主机更新脚本](./upgrade.md#openflare-edge-更新)时会应用新的服务账号。其他原生安装的节点可在维护窗口执行账号迁移。脚本保留节点令牌和状态，逐个更新服务并恢复原先运行的服务。SmartDNS 已启用远程更新时，先安装新版 SmartDNS 更新脚本，以便它按 systemd 中的实际账号读取更新请求。

```bash
curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/migrate-openflare-runtime-user.sh -o migrate-openflare-runtime-user.sh
sudo bash migrate-openflare-runtime-user.sh
```
