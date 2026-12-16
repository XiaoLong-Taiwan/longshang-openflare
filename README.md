<div align="center">

<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/brand/openflare-horizontal-white.svg">
    <img src="./docs/assets/brand/openflare-horizontal-black.svg" alt="OpenFlare" width="320">
  </picture>
</h1>

**Lightweight, Secure, High-Performance. Build Your Own Self-Hosted CDN.**

> **Modified distribution.** XiaoLong-Taiwan maintains **longshang-openflare** and has modified the upstream [Rain-kl/OpenFlare](https://github.com/Rain-kl/OpenFlare) software. See [NOTICE](./NOTICE) for attribution.

**[English](./README.md) | [简体中文](./README.zh-CN.md)**

**[Live Demo](https://killercoda.com/openflare/scenario/playground-en)**

<p align="center">
  <a href="https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/LICENSE">
    <img src="https://img.shields.io/github/license/XiaoLong-Taiwan/longshang-openflare?color=brightgreen" alt="License">
  </a>
  <a href="https://github.com/XiaoLong-Taiwan/longshang-openflare/releases">
    <img src="https://img.shields.io/github/v/release/XiaoLong-Taiwan/longshang-openflare?color=brightgreen&amp;include_prereleases" alt="Releases">
  </a>
  <a href="https://github.com/XiaoLong-Taiwan/longshang-openflare/pkgs/container/longshang-openflare">
    <img src="https://img.shields.io/badge/GHCR-ghcr.io%2Fxiaolong--taiwan%2Flongshang--openflare-brightgreen" alt="Server image on GHCR">
  </a>
  <a href="https://t.me/OpenFlareCDN">
    <img src="https://img.shields.io/badge/Upstream%20Telegram-%40OpenFlareCDN-26A5E4?logo=telegram&amp;logoColor=white" alt="Upstream Telegram group">
  </a>
</p>

</div>

---

## 📖 What is OpenFlare?

OpenFlare is a fully open-source CDN platform providing distributed caching, DNS traffic steering, edge WAF, and encrypted tunnels:

* **High-Performance Lightweight Edge Nodes**: Built on Pingora with a low footprint and high throughput. Add or remove nodes freely, with configurations synced automatically from the control plane.
* **SmartDNS**: Standalone authoritative DNS server with a visual scheduling rule editor, one-click onboarding via NS delegation or CNAME, and automatic edge node selection powered by a network quality matrix.
* **Edge Security**: Built-in WAF rule engine, GeoIP access control, and PoW bot challenges to block scrapers and malicious attacks.
* **Encrypted Tunnels**: Establish multi-point encrypted tunnels directly to edge nodes without a public IP.
* **Pages**: Deploy static frontend assets to edge nodes with SPA routing and reverse proxy support.
* **Certificate Management**: Fully automated TLS certificate issuance and renewal.

---

## 📚 Documentation

**[https://openflare.cc](https://openflare.cc)**


## 📊 Comparison

| Feature | Traditional Nginx (`nginx.conf`) | Nginx Proxy Manager (NPM) | **OpenFlare** |
| :--- | :--- | :--- | :--- |
| **Cluster Architecture** | Manual per-host editing via SSH | Single node only; no cluster sync | Central control plane + distributed edge nodes |
| **SmartDNS & Traffic Steering** | Not supported | Not supported | Built-in authoritative SmartDNS (latency, ASN, GeoIP, visual rules) |
| **Configuration Sync** | Requires `nginx -s reload` (connection churn) | Reloads on every change | Shared-memory incremental sync (zero reload) |
| **Anti-CC / Bot Protection** | Basic `limit_req` rate limiting only | Not supported | Built-in Turnstile-style PoW client challenge |
| **In-Network Tunnels** | Requires separate third-party tools | Not supported | Built-in `openflared` tunnels (no inbound ports) |
| **WAF & Threat Defense** | Requires manual ModSecurity compilation | Basic exploit rules only | Dynamic WAF, GeoIP, and checksum-synced IP lists |
| **Static Pages Hosting** | Manual directory copying and setup | Static file proxying only | Automated GitHub Release deployment and rollbacks |

## Deployment Requirements

| Component | Minimum Requirements | Note |
| :--- | :--- | :--- |
| **OpenFlare Server** | 1 CPU / 2 GB RAM / 20 GB Disk | Scale disk based on access log retention and throughput |
| **Edge Node** | 1 CPU / 512 MB RAM / 2 GB Disk | Depends on concurrent proxy traffic and WAF rules |
| **OpenFlare DNS (SmartDNS)** | 1 CPU / 256 MB RAM / 1 GB Disk | Standalone authoritative DNS node with offline snapshot failover |
| **OpenFlared Client** | 1 CPU / 256 MB RAM / 1 GB Disk | Low memory footprint; requires a stable network connection |

---

## 🏗️ Architecture

```mermaid
flowchart TD
    subgraph Visitors ["Public Visitors & Clients"]
        User["Public Users / Browsers"]
        CF["Cloudflare CDN (Optional Edge Layer)"]
    end

    subgraph DNSPlane ["Intelligent DNS Plane"]
        SmartDNS["OpenFlare DNS (SmartDNS Authoritative Nodes)"]
    end

    subgraph EdgePlane ["Edge Data Plane (Edge Nodes)"]
        Edge1["Edge Node A (OpenFlare Edge)"]
        Edge2["Edge Node B (OpenFlare Edge)"]
    end

    subgraph ControlPlane ["Control Plane"]
        Server["OpenFlare Server (Web Dashboard)"]
        DB[("PostgreSQL + Redis")]
    end

    subgraph Backend ["Upstream & Internal Services"]
        Origin["Public Origin Web Server"]
        subgraph PrivateNet ["Private Network / Homelab"]
            NAS["Internal Apps / NAS"]
            Client["OpenFlared Tunnel Client"]
        end
    end

    User -.->|1. ECS / Latency-Aware DNS Query| SmartDNS
    User -->|2. Direct HTTPS Request| Edge1
    User -->|Proxied via Cloudflare| CF
    CF -->|Secure Upstream Traffic| Edge2

    Server <-->|Snapshots / Network Quality| SmartDNS
    Server <-->|Dynamic Sync / Metrics| Edge1
    Server <-->|Dynamic Sync / Metrics| Edge2
    Server --- DB

    Edge1 -->|Reverse Proxy| Origin
    Edge2 -->|Reverse Proxy| Origin

    Client <-->|Encrypted Tunnel| Edge1
    NAS --- Client
```

---

## 🖥️ UI Preview

### Dashboard Overview
![OpenFlare Dashboard Overview](./docs/assets/images/dashboard-overview.png)

---

## ⚡ Quick Start

### 1. Launch OpenFlare Server

Before deploying, check that the image tag or release assets you need have been published. The download commands and installers require public access to the source files and Release assets they fetch. If the repository is private, obtain those files with an authorized GitHub account. If the GHCR image is private, authenticate Docker to `ghcr.io` with pull access.

New releases use one version tag for the native archives and all five container images. See [Versions and releases](./docs/en/deployment/index.md#versions-and-releases) for tag naming and publishing, and [Upgrades & maintenance](./docs/en/deployment/upgrade.md) for migrating existing deployments. Install `jq` on Linux hosts before running the Edge, DNS, Compute, or OpenFlared install or update scripts; they use it to select the release tag and exact archive.

In a new deployment directory, download the environment template and save the Compose example below as `docker-compose.yaml`.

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

* **Dashboard URL**: `http://localhost:3000`
* **Default Credentials**: `admin` / `12345678`

### 2. Deploy Edge Nodes

Install OpenFlare Edge on a Linux `amd64` or `arm64` edge server with systemd. Allow inbound TCP ports `80` and `443`. In the dashboard, copy the Discovery Token from **System Settings → OpenFlare → Discovery Token & Deployment**. Replace the server URL and token in this command:

```bash
curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/install-openflare-edge.sh | sudo bash -s -- \
  --repo XiaoLong-Taiwan/longshang-openflare --server-url 'https://openflare.example.com' --token-type discovery --token '<DISCOVERY_TOKEN>'
```

If a stable Edge release is available, the installer downloads the latest stable version and starts the `openflare-edge` systemd service. To attach an existing node, use its node token and set `--token-type node`.

Update a node:

```bash
curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-edge.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
```

If a prerelease is available, use `canary` to switch to the most recently published one:

```bash
curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-edge.sh | sudo bash -s -- canary --repo XiaoLong-Taiwan/longshang-openflare
```

### 3. Deploy OpenFlare DNS (Optional SmartDNS)

To route visitors across your edge cluster with SmartDNS, install `OpenFlare DNS` on one or more Linux (`amd64` or `arm64`) hosts with inbound ports `53/udp` and `53/tcp` open. You can also copy a prefilled command from **DNS → SmartDNS → Authoritative Instances**:

```bash
curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/install-openflare-dns.sh -o install-openflare-dns.sh && \
  sudo bash install-openflare-dns.sh \
    --repo XiaoLong-Taiwan/longshang-openflare \
    --controller-url https://openflare.example.com \
    --discovery-token '<DISCOVERY_TOKEN>' \
    --public-addr '<PUBLIC_IP>' \
    --listen 0.0.0.0:53
```

The SmartDNS console can upgrade online Linux systemd instances individually or in batches when remote updates are enabled. If an existing instance was registered with a different update repository, see [Upgrades & maintenance](./docs/en/deployment/upgrade.md) before updating. For NS delegation and Docker instructions, see the [SmartDNS Guide](./docs/en/guide/smartdns.md) and [OpenFlare DNS Deployment](./docs/en/deployment/openflare-dns.md).

---

## 📚 Documentation

* [Quick Start](./docs/en/guide/quick-start.md)
* [SmartDNS Guide](./docs/en/guide/smartdns.md)
* [Deployment Guide](./docs/en/deployment/deployment.md)
* [OpenFlare DNS Deployment](./docs/en/deployment/openflare-dns.md)
* [Configuration Reference](./docs/en/reference/configuration.md)
* [System Design](./docs/en/design/index.md)
* [Changelog](./docs/en/changelog/index.md)

[Upstream OpenFlare documentation site](https://openflare.cc/)

<details>
<summary><b>🔍 Minimum & Recommended Hardware Specifications</b></summary>

| Component | Minimum Requirements | Recommended Requirements | Note |
| :--- | :--- | :--- | :--- |
| **Server Control Plane** | 1 CPU / 2 GB RAM / 20 GB Disk | 2 CPU / 4 GB RAM / 50 GB+ Disk | Scale disk based on access log retention |
| **Agent Data Plane** | 1 CPU / 512 MB RAM / 2 GB Disk | 2 CPU / 2 GB RAM / 10 GB+ Disk | Scale based on concurrent connections and WAF load |
| **OpenFlare DNS (SmartDNS)** | 1 CPU / 256 MB RAM / 1 GB Disk | 2 CPU / 512 MB RAM / 5 GB Disk | Authoritative DNS node with local snapshot failover |
| **Compute** | Depends on the Wasm workload | Size for application concurrency and memory limits | See [Compute deployment](./docs/deployment/openflare-compute.md) |
| **OpenFlared Client** | 1 CPU / 256 MB RAM / 1 GB Disk | 1 CPU / 512 MB RAM / 5 GB Disk | Low memory footprint |

</details>

---

## 💬 Community

* Report bugs and request features for this distribution in [longshang-openflare Issues](https://github.com/XiaoLong-Taiwan/longshang-openflare/issues).
* For upstream OpenFlare, see the [upstream Telegram group](https://t.me/OpenFlareCDN) and [Rain-kl/OpenFlare Issues](https://github.com/Rain-kl/OpenFlare/issues).

---

## 📄 License

This distribution is licensed under the [GNU Affero General Public License v3.0 only (AGPL-3.0-only)](./LICENSE). See [NOTICE](./NOTICE) for upstream attribution and the modification notice.

Personal and commercial use, modification, and network deployment are permitted under the terms of the AGPL-3.0; if you modify OpenFlare and make it accessible to users over a computer network, you must provide the complete corresponding source code of your modified version under the same license.

## ⭐ Star History

The chart shows the star history of upstream Rain-kl/OpenFlare.

<a href="https://www.star-history.com/?repos=Rain-kl%2FOpenFlare&amp;type=date&amp;legend=bottom-right">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=Rain-kl%2FOpenFlare&amp;type=date&amp;theme=dark&amp;legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=Rain-kl%2FOpenFlare&amp;type=date&amp;legend=top-left" />
   <img alt="Upstream OpenFlare Star History" src="https://api.star-history.com/chart?repos=Rain-kl%2FOpenFlare&amp;type=date&amp;legend=top-left" />
 </picture>
</a>
