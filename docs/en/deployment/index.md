# Deployment overview

OpenFlare splits its control plane and data plane across five components that can be deployed incrementally.

These guides use [GitHub Releases](https://github.com/XiaoLong-Taiwan/longshang-openflare/releases) and scripts from the `main` branch of `XiaoLong-Taiwan/longshang-openflare`, and images under `ghcr.io/xiaolong-taiwan`. Check that the release or image tag you need has been published. The `curl` examples and installers use unauthenticated downloads and require public access to their files and Release assets. If the repository is private, obtain source files and assets with an authorized GitHub account. For private images, authenticate Docker to `ghcr.io` with pull access.

## Versions and releases

[Build Release](https://github.com/XiaoLong-Taiwan/longshang-openflare/actions/workflows/build-release.yml) (`.github/workflows/build-release.yml`) handles new releases. Push one four-part `vX.Y.Z.N` tag per distribution release, for example `v4.3.2.0`.

- One GitHub Release contains native archives for Server and CLI (Linux and macOS on `amd64` and `arm64`, plus Windows on `amd64`), as well as Edge, DNS, Compute, and OpenFlared (Linux `amd64` and `arm64`).
- Five images under `ghcr.io/xiaolong-taiwan/` use the same version tag: `longshang-openflare`, `openflare-edge`, `openflare-dns`, `openflare-compute`, and `longshang-openflared`. Only a newer stable version whose full release succeeds advances `latest`. Manual backfills leave `latest` unchanged.

Run these commands from the commit you want to release. Replace the version and tag message. If you use a remote name such as `longshang` instead of the URL, verify that it points to your release repository.

```bash
git tag -a v4.3.2.0 -m "Release v4.3.2.0"
git push https://github.com/XiaoLong-Taiwan/longshang-openflare.git v4.3.2.0
```

The existing `v4.2.2` tag will be backfilled from its original commit SHA without retagging. In **Build Release**, select **Run workflow** and set `version` to `v4.2.2`. `v4.2.2.1` is a compatibility and release workflow revision.

## Components

| Component | Role | Responsibilities | Ports and dependencies | Guide |
| --- | --- | --- | --- | --- |
| OpenFlare Server | Control plane | Web console, Admin APIs, node protocols, config compilation, job scheduling, and metric aggregation | `:3000` by default; requires Redis; SQLite or PostgreSQL; optional ClickHouse | [Server deployment](./server.md) |
| OpenFlare Edge | Data plane gateway | TLS termination, WAF, caching, Pages hosting, active probing, and reverse proxying | `80/tcp`, `443/tcp` (`8080`/`8443` in container); `19944/tcp` tunnel ingress; outbound HTTPS to Server | [Deploy OpenFlare Edge](./openflare-edge.md) |
| OpenFlare Compute | Wasm application executor | Prepares assigned deployment versions, runs WASI HTTP applications in Wasmtime, and reports execution metrics | Same-host Unix socket; on other hosts it dials an Edge node outbound | [Deploy OpenFlare Compute](./openflare-compute.md) |
| OpenFlare DNS | Authoritative DNS (SmartDNS) | Quality- and ECS-aware authoritative DNS resolution with offline snapshot failover | `53/udp`, `53/tcp` (`5353` in container); outbound HTTPS to Server | [Deploy OpenFlare DNS](./openflare-dns.md) |
| OpenFlare Compute | Wasm application executor | Runs WASI HTTP applications in Wasmtime and reports execution metrics | Local Unix socket or outbound Edge connection | [Deploy OpenFlare Compute (Chinese)](https://github.com/XiaoLong-Taiwan/longshang-openflare/blob/main/docs/deployment/openflare-compute.md) |
| OpenFlared | Tunnel connector (`openflared`) | Connects to Edge from a private host and forwards traffic locally | No inbound ports. Requires outbound access to Server and Edge. | [Deploy OpenFlared](./openflared.md) |

## Deployment path and order

```mermaid
flowchart TD
    Start["Assess workload"] --> Mode{"Public proxy or private tunnel"}
    Mode -->|"Public reverse proxy / CDN / WAF"| DeployServer["1. Deploy OpenFlare Server"]
    Mode -->|"Private host without public IP"| DeployTunnel["Deploy tunnel infrastructure"]

    DeployServer --> ServerDB{"Database scale"}
    ServerDB -->|"Evaluation / single host"| ServerLite["SQLite + Redis"]
    ServerDB -->|"Standard production"| ServerProd["PostgreSQL + Redis"]
    ServerDB -->|"High-volume logs and traces"| ServerCluster["PostgreSQL + Redis + ClickHouse + Jaeger"]

    ServerLite --> DeployEdge["2. Deploy OpenFlare Edge"]
    ServerProd --> DeployEdge
    ServerCluster --> DeployEdge

    DeployTunnel --> EnableIngress["Enable tunnel ingress on Edge"]
    EnableIngress --> DeployClient["Deploy OpenFlared (private host)"]
    DeployClient --> Finish["Verify traffic and node status"]
    DeployEdge --> Finish
```

1. **Control plane**: Deploy OpenFlare Server following [Server deployment](./server.md) (SQLite for evaluation; PostgreSQL and Redis for production).
2. **Edge gateways**: Deploy edge nodes following [Deploy OpenFlare Edge](./openflare-edge.md) and assign performance policies in the console.
3. **Authoritative DNS (optional)**: Deploy standalone DNS nodes following [Deploy OpenFlare DNS](./openflare-dns.md) and delegate an NS subdomain.
4. **Tunnels (optional)**: Enable tunnel ingress in the Edge node details and deploy [OpenFlared](./openflared.md) on private hosts. If you have standalone relays, follow the [migration guide](./relay.md).
5. **Planning and lifecycle**: See [Deployment planning & baselines](./deployment.md) for ports and sizing, and [Upgrades & maintenance](./upgrade.md) for updates and rollbacks.
