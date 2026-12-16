<div align="center">

<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/brand/openflare-horizontal-white.svg">
    <img src="./docs/assets/brand/openflare-horizontal-black.svg" alt="OpenFlare" width="320">
  </picture>
</h1>

**轻量、安全、高性能，搭建属于你的专属 CDN。**
*Lightweight, Secure, High-Performance. Build Your Own Self-Hosted CDN.*

> **修改版发行声明。** XiaoLong-Taiwan 维护 **longshang-openflare**，并修改了上游 [Rain-kl/OpenFlare](https://github.com/Rain-kl/OpenFlare) 软件。原作者署名见 [NOTICE](./NOTICE)。

**[简体中文](./README.zh-CN.md) | [English](./README.md)**

**[在线演示](https://killercoda.com/openflare/scenario/playground-en)**

<p align="center">
  <a href="https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/LICENSE">
    <img src="https://img.shields.io/github/license/XiaoLong-Taiwan/longshang-openflare?color=brightgreen" alt="许可证">
  </a>
  <a href="https://github.com/XiaoLong-Taiwan/longshang-openflare/releases">
    <img src="https://img.shields.io/github/v/release/XiaoLong-Taiwan/longshang-openflare?color=brightgreen&amp;include_prereleases" alt="发布版本">
  </a>
  <a href="https://github.com/XiaoLong-Taiwan/longshang-openflare/pkgs/container/longshang-openflare">
    <img src="https://img.shields.io/badge/GHCR-ghcr.io%2Fxiaolong--taiwan%2Flongshang--openflare-brightgreen" alt="GHCR Server 镜像">
  </a>
  <a href="https://t.me/OpenFlareCDN">
    <img src="https://img.shields.io/badge/Upstream%20Telegram-%40OpenFlareCDN-26A5E4?logo=telegram&amp;logoColor=white" alt="上游 Telegram 群组">
  </a>
</p>

</div>

---

## 📖 什么是 OpenFlare？

OpenFlare 是一套完全开源的 CDN 平台, 它能提供分布式缓存、DNS 调度、边缘 WAF 与内网穿透等能力：

* **高性能的轻量边缘节点**：基于Pingora开发, 占用低, 性能强, 可以随意删除新增节点, 配置会自动从主控同步。
* **SmartDNS**：提供独立的权威 DNS 服务端，支持可视化调度规则编排, 通过ns委派/cname一键接入, 可以通过网络质量矩阵自动选择合适的边缘节点。
* **边缘安全防护**：内置 WAF 规则引擎、GeoIP 访问控制，以及 PoW 人机验证，阻止爬虫和恶意攻击。
* **加密内网穿透**：无需公网 IP ，直接与边缘节点建立多点加密隧道。
* **Pages**：将静态前端资源发布到边缘节点, 支持SPA路由以及反向代理。
* **证书管理**：全自动申请, 续费TLS证书。

---


## 📚 官方文档

**[https://openflare.cc](https://openflare.cc)**


## 📊 横向对比

| 维度 | 传统 Nginx (`nginx.conf`) | Nginx Proxy Manager (NPM) | **OpenFlare** |
| :--- | :--- | :--- | :--- |
| **集群架构** | 每台机器独立维护，频繁 SSH | 仅支持单机，无法多节点协同 | 集中控制面 + 分布式边缘节点集群 |
| **智能 DNS 与流量调度** | 不支持 | 不支持 | 内置权威 SmartDNS（延迟、ASN、地域与可视化调度规则） |
| **配置生效方式** | 每次需 `nginx -s reload`，连接可能抖动 | 每次变更均需重载 | 共享内存差分热同步（Zero-Reload） |
| **防 CC / 爬虫人机验证** | 仅支持基础 `limit_req` 限流 | 不支持 | 内置类似 Turnstile 的 PoW 客户端挑战 |
| **内网穿透 (Tunnels)** | 需要额外集成第三方工具 | 不支持 | 内置 `openflared` 穿透隧道，无需开放入站端口 |
| **WAF 与安全防护** | 需要自行编译和配置 ModSecurity | 仅基础 Exploits 规则 | 动态 WAF、国家级 GeoIP、基于校验和同步的 IP 组 |
| **静态 Pages 托管** | 手动上传并配置静态目录 | 仅静态文件代理 | 自动拉取 GitHub Release 并支持版本回滚 |

## 部署要求

| 组件 | 最低硬件配置 | 说明 |
| :--- | :--- | :--- |
| **Server 主控** | 1 核 CPU / 2 GB 内存 / 20 GB 磁盘 | 按访问日志存储时长和吞吐量扩展 |
| **Edge 节点** | 1 核 CPU / 512 MB 内存 / 2 GB 磁盘 | 取决于并发代理量与 WAF 规则量 |
| **OpenFlare DNS (SmartDNS)** | 1 核 CPU / 256 MB 内存 / 1 GB 磁盘  | 独立权威解析节点，支持离线快照容灾 |
| **OpenFlared 客户端** | 1 核 CPU / 256 MB 内存 / 1 GB 磁盘  | 内存占用低，保持网络连接畅通即可 |

---

## 🏗️ 架构拓扑

```mermaid
flowchart TD
    subgraph Visitors ["公网访客与客户端"]
        User["公网访客 / 移动端"]
        CF["Cloudflare CDN (可选代理层)"]
    end

    subgraph DNSPlane ["智能权威 DNS 平面"]
        SmartDNS["OpenFlare DNS (SmartDNS 权威解析节点)"]
    end

    subgraph EdgePlane ["边缘数据面 (OpenFlare Edge 节点)"]
        Edge1["边缘节点 A (OpenFlare Edge)"]
        Edge2["边缘节点 B (OpenFlare Edge)"]
    end

    subgraph ControlPlane ["控制面 (Control Plane)"]
        Server["OpenFlare Server (Web 控制台)"]
        DB[("PostgreSQL + Redis")]
    end

    subgraph Backend ["源站与内网服务"]
        Origin["公网源站 Web 服务"]
        subgraph PrivateNet ["私有网络 / Homelab"]
            NAS["私有应用 / NAS"]
            Client["OpenFlared 穿透客户端"]
        end
    end

    User -.->|1. 携带 ECS / 网络质量感知查询| SmartDNS
    User -->|2. 直连最优边缘节点 HTTPS| Edge1
    User -->|经 Cloudflare 代理| CF
    CF -->|安全回源| Edge2

    Server <-->|规则快照 / 网络质量同步| SmartDNS
    Server <-->|差分热同步 / 指标上报| Edge1
    Server <-->|差分热同步 / 指标上报| Edge2
    Server --- DB

    Edge1 -->|反向代理| Origin
    Edge2 -->|反向代理| Origin

    Client <-->|加密穿透隧道| Edge1
    NAS --- Client
```

---


## 🖥️ 界面预览

### 仪表盘与实时观测
![OpenFlare 仪表盘总览](./docs/assets/images/dashboard-overview.png)

---

## ⚡ 快速开始

### 1. 启动 Server 控制端

部署前请确认所需的镜像标签或发布产物已发布。下列下载命令和安装脚本要求对应源码文件与 GitHub Release 产物可公开访问。如果仓库不公开，请通过有权限的 GitHub 账号获取文件。如果 GHCR 镜像不公开，请先使用有拉取权限的账号登录 `ghcr.io`。

新版的原生安裝包與五個容器映像共用同一版本標籤。標籤格式與發版方式見[版本與發版](./docs/deployment/index.md#版本與發版)，既有部署的遷移方式見[升級與維護](./docs/deployment/upgrade.md)。在 Linux 主機上執行 Edge、DNS、Compute 或 OpenFlared 的安裝或更新腳本前，請先安裝 `jq`；腳本用它選取發佈標籤與精確對應的附件。

在新的部署目录中下载环境变量模板，并将下方 Compose 示例保存为 `docker-compose.yaml`。

```bash
curl -fsSLo .env.example https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/.env.example && cp .env.example .env
```

```yaml
services:
  openflare:
    image: ghcr.io/xiaolong-taiwan/longshang-openflare:latest
    restart: unless-stopped
    env_file: .env
    environment:
      TZ: ${TZ:-Asia/Shanghai}
    ports:
      - "3000:3000"
    volumes:
      - openflare_uploads:/app/uploads
    depends_on:
      postgres:
        condition: service_healthy
      redis:
        condition: service_healthy

  postgres:
    image: postgres:17-alpine
    restart: unless-stopped
    environment:
      POSTGRES_DB: ${DB_NAME:-openflare}
      POSTGRES_USER: ${DB_USERNAME:-openflare}
      POSTGRES_PASSWORD: ${DB_PASSWORD:-replace-with-strong-password}
    volumes:
      - openflare_postgres_data:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U ${DB_USERNAME:-openflare} -d ${DB_NAME:-openflare}"]
      interval: 10s
      timeout: 5s
      retries: 5

  redis:
    image: valkey/valkey:8.0-alpine
    restart: unless-stopped
    command: ["valkey-server", "--appendonly", "yes"]
    volumes:
      - openflare_redis_data:/data
    healthcheck:
      test: ["CMD", "valkey-cli", "ping"]
      interval: 10s
      timeout: 5s
      retries: 5
      start_period: 5s

volumes:
  openflare_uploads:
  openflare_postgres_data:
  openflare_redis_data:
```

* **访问控制台**：`http://localhost:3000`
* **默认账号密码**：`admin` / `12345678`


### 2. 部署边缘节点

在支持 systemd 的 Linux `amd64` 或 `arm64` 边缘服务器上安装 OpenFlare Edge，并开放 TCP 入站端口 `80` 和 `443`。在控制台「系统设置 → OpenFlare → Discovery Token 与部署」中复制 Discovery Token，然后替换命令中的控制端地址和令牌：

```bash
curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/install-openflare-edge.sh | sudo bash -s -- \
  --repo XiaoLong-Taiwan/longshang-openflare --server-url 'https://openflare.example.com' --token-type discovery --token '<Discovery Token>'
```

如果已有 Edge 正式版，安装脚本会下载最新正式版并启动 `openflare-edge` systemd 服务。若要接管已有节点，请使用该节点的专属令牌，并将 `--token-type` 设为 `node`。

更新节点：

```bash
curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-edge.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
```

如果已有预发布版本，可使用 `canary` 切换到最近发布的一版：

```bash
curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-edge.sh | sudo bash -s -- canary --repo XiaoLong-Taiwan/longshang-openflare
```

### 3. 部署智能 DNS 权威节点（可选）

如需为多地域边缘集群启用智能权威 DNS 调度，可在放行 `53/udp` 和 `53/tcp` 的 Linux（`amd64` 或 `arm64`）服务器上部署 `OpenFlare DNS`，也可以在控制台「DNS → SmartDNS → 权威实例」中直接复制预填充令牌的安装命令：

```bash
curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/install-openflare-dns.sh -o install-openflare-dns.sh && \
  sudo bash install-openflare-dns.sh \
    --repo XiaoLong-Taiwan/longshang-openflare \
    --controller-url https://openflare.example.com \
    --discovery-token '<Discovery Token>' \
    --public-addr '<节点公网 IP>' \
    --listen 0.0.0.0:53
```

启用远程更新后，可在 SmartDNS 控制台逐台或批量升级在线的 Linux systemd 实例。如果已有实例注册时使用了其他发布仓库，请在更新前查阅[升级与维护](./docs/deployment/upgrade.md)。NS 委派与 Docker 部署详见 [SmartDNS 使用指南](./docs/guide/smartdns.md)和 [OpenFlare DNS 部署指南](./docs/deployment/openflare-dns.md)。

---

## 📚 文档

* [快速入门指南](./docs/guide/quick-start.md)
* [SmartDNS 智能权威解析指南](./docs/guide/smartdns.md)
* [生产部署与架构说明](./docs/deployment/deployment.md)
* [OpenFlare DNS 部署指南](./docs/deployment/openflare-dns.md)
* [配置项详细参考](./docs/reference/configuration.md)
* [系统底层设计](./docs/design/index.md)
* [更新日志](./docs/changelog/index.md)

[上游 OpenFlare 文档站](https://openflare.cc/)

<details>
<summary><b>🔍 查看各组件最低与推荐硬件配置要求</b></summary>

| 组件 | 最低硬件配置 | 推荐硬件配置 | 说明 |
| :--- | :--- | :--- | :--- |
| **Server 控制面** | 1 核 CPU / 2 GB 内存 / 20 GB 磁盘 | 2 核 CPU / 4 GB 内存 / 50 GB+ 磁盘 | 按访问日志存储时长和吞吐量扩展 |
| **Agent 数据面** | 1 核 CPU / 512 MB 内存 / 2 GB 磁盘 | 2 核 CPU / 2 GB 内存 / 10 GB+ 磁盘 | 取决于并发代理量与 WAF 规则量 |
| **OpenFlare DNS (SmartDNS)** | 1 核 CPU / 256 MB 内存 / 1 GB 磁盘 | 2 核 CPU / 512 MB 内存 / 5 GB 磁盘 | 独立权威解析节点，支持离线快照容灾 |
| **Compute 计算节点** | 取决于 Wasm 工作负载 | 按应用并发量和内存上限规划 | 见 [Compute 部署指南](./docs/deployment/openflare-compute.md) |
| **OpenFlared 客户端** | 1 核 CPU / 256 MB 内存 / 1 GB 磁盘 | 1 核 CPU / 512 MB 内存 / 5 GB 磁盘 | 内存占用低，保持网络连接畅通即可 |

</details>

---

## 💬 社区交流

* 本发行版的缺陷和功能建议请提交至 [longshang-openflare Issues](https://github.com/XiaoLong-Taiwan/longshang-openflare/issues)。
* 上游 OpenFlare 的社区交流与问题反馈见[上游 Telegram 群组](https://t.me/OpenFlareCDN)和 [Rain-kl/OpenFlare Issues](https://github.com/Rain-kl/OpenFlare/issues)。

---

## 📄 开源协议

本项目采用 [GNU Affero General Public License v3.0 only (AGPL-3.0-only)](./LICENSE) 协议开源。

OpenFlare 是一个由社区驱动的独立开源项目，与 Cloudflare, Inc. 无任何附属、认可或赞助关系。Cloudflare 及其相关商标均为其各自持有者的财产。

---

## 📄 开源协议

本发行版采用 [GNU Affero General Public License v3.0 only (AGPL-3.0-only)](./LICENSE)。上游署名与修改声明见 [NOTICE](./NOTICE)。

个人与企业均可免费使用、修改和部署本项目（含商业用途与网络服务）；如对本项目进行修改并通过网络向用户提供交互式服务，须依据 AGPL-3.0 协议向用户公开修改后版本的完整对应源代码。

## ⭐ Star History

下图为上游 Rain-kl/OpenFlare 的 Star 历史。

<a href="https://www.star-history.com/?repos=Rain-kl%2FOpenFlare&amp;type=date&amp;legend=bottom-right">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=Rain-kl%2FOpenFlare&amp;type=date&amp;theme=dark&amp;legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=Rain-kl%2FOpenFlare&amp;type=date&amp;legend=top-left" />
   <img alt="上游 OpenFlare Star 历史" src="https://api.star-history.com/chart?repos=Rain-kl%2FOpenFlare&amp;type=date&amp;legend=top-left" />
 </picture>
</a>
