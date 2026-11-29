# 部署概览

OpenFlare 将控制面与数据面拆分为五个独立组件，可按业务场景按需组合部署。

本指南使用 `XiaoLong-Taiwan/longshang-openflare` 的 [GitHub Releases](https://github.com/XiaoLong-Taiwan/longshang-openflare/releases)、`main` 分支脚本与 `ghcr.io/xiaolong-taiwan` 镜像命名空间。部署前请确认所需版本或标签已发布。各部署示例中的 `curl` 命令和安装脚本仅适用于可公开访问的文件与发布产物。如果仓库不公开，请通过有权限的账号获取源码和产物。如果镜像不公开，请先使用有拉取权限的账号登录 `ghcr.io`。

## 版本與發版

新版由 [Build Release](https://github.com/XiaoLong-Taiwan/longshang-openflare/actions/workflows/build-release.yml)（`.github/workflows/build-release.yml`）統一發佈。每次只推送一個 `vX.Y.Z` 標籤；本發行版的修訂使用 `vX.Y.Z.N`，例如 `v4.2.2.1`、`v4.2.2.2`，不另推元件標籤。

- 同一 GitHub Release 收錄 16 個原生安裝包：Server 和 CLI 各 5 個（Linux、macOS 各有 `amd64`／`arm64`，Windows 為 `amd64`）；Edge、DNS、Tunnel 各 2 個（Linux `amd64`／`arm64`）。每個 Tunnel 安裝包含 Relay 與 OpenFlared。
- 五個映像共用同一版本標籤：`ghcr.io/xiaolong-taiwan/` 下的 `longshang-openflare`、`openflare-edge`、`openflare-dns`、`longshang-openflare-relay`、`longshang-openflared`。較新的穩定版須整套發佈成功才會提升 `latest`；手動補建不變更 `latest`。

在要發佈的提交上執行下列指令。請替換版本與標籤訊息；若用遠端名稱代替 URL，請先確認該遠端（例如 `longshang`）指向自己的發行倉庫。

```bash
git tag -a v4.2.2.1 -m "Release v4.2.2.1"
git push https://github.com/XiaoLong-Taiwan/longshang-openflare.git v4.2.2.1
```

既有 `v4.2.2` 將以原標籤指向的提交 SHA 手動補建，無須重打標籤：在 **Build Release** 選擇 **Run workflow**，將 `version` 設為 `v4.2.2`。`v4.2.2.1` 則是相容性與發版流程修訂。

## 组件分工

| 组件 | 定位 | 核心职责 | 端口与依赖 | 文档 |
| --- | --- | --- | --- | --- |
| OpenFlare Server | 控制面 | 控制台、管理 API、配置编译、任务调度与指标聚合 | 默认 `:3000`；依赖 Redis；主库支持 SQLite 或 PostgreSQL；可选 ClickHouse | [Server 部署](./server.md) |
| OpenFlare Edge | 数据面网关 | TLS 终结、WAF 过滤、缓存、Pages 托管、主动探测与反代 | `80/tcp`、`443/tcp`（容器内 `8080`/`8443`）；出网访问 Server | [部署 OpenFlare Edge](./openflare-edge.md) |
| OpenFlare DNS | 权威 DNS（SmartDNS） | 基于网络质量与 ECS 的权威 DNS 解析与离线快照容灾 | `53/udp`、`53/tcp`（容器内 `5353`）；出网访问 Server | [部署 OpenFlare DNS](./openflare-dns.md) |
| OpenFlare Relay | 隧道中继（`openflare-relay`） | 终结加密隧道、运行 Relay Gateway 并转发 L4 TCP/UDP 流量 | `7443/tcp`、`7444/tcp`、`8443/tcp` 及已分配 L4 端口 | [部署 OpenFlare Relay](./relay.md) |
| OpenFlared | 隧道连接器（`openflared`） | 在内网主动连接健康中继并将流量转发至内网服务 | 无入站端口；出网访问 Server 与 Relay | [部署 OpenFlared](./openflared.md) |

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

    DeployTunnel --> DeployRelay["部署 OpenFlare Relay（公网主机）"]
    DeployRelay --> DeployClient["部署 OpenFlared（内网主机）"]
    DeployClient --> Finish["验证流量与节点状态"]
    DeployEdge --> Finish
```

1. **部署控制面**：按 [Server 部署](./server.md) 启动 OpenFlare Server（测试用 SQLite，生产用 PostgreSQL 与 Redis）。
2. **部署边缘网关**：按 [部署 OpenFlare Edge](./openflare-edge.md) 接入边缘节点，并在控制台分配性能策略。
3. **部署权威 DNS（可选）**：按 [部署 OpenFlare DNS](./openflare-dns.md) 部署独立解析节点并配置 NS 委派。
4. **部署隧道组件（可选）**：在公网主机部署 [OpenFlare Relay](./relay.md)，在内网主机部署 [OpenFlared](./openflared.md)。
5. **规划与维护**：端口与资源规划见 [部署规划与基线](./deployment.md)，更新与回滚见 [升级与维护](./upgrade.md)。
