# 升级与维护

升级前先备份主关系数据库，并确认在线边缘节点已同步当前站点配置。

从上游切换到 longshang-openflare 时，先确认所需版本与[访问条件](./index.md)。若使用镜像部署，请按对应组件指南修改 Compose 或容器中的镜像引用，再拉取新镜像。若版本检查仍指向上游，并且希望跟踪本发行版，请核对[配置项参考](../reference/configuration.md)中的 `update_upstream_repository`、`agent_update_repo`、`smartdns_update_repo` 与 `tunnel_update_repo`。

## 切換至統一版本標籤

在 Linux 主機上先安裝 `jq`。新版安裝與更新腳本用它從 GitHub Release 選取標籤，並依元件、版本及架構精確比對附件名稱。`--version v4.2.2.1` 可指定統一版本；如需安裝或回退至仍有對應附件的歷史版本，仍可傳入 `edge-v*`、`dns-v*` 或 `tunnel-v*` 的實際標籤。

- 舊版 Edge、Relay 與 OpenFlared 不要依賴內建更新器跨到統一標籤。先用下方對應的 `main` 分支具名更新腳本升級一次（可加 `--version v4.2.2.1`），或改用同版新映像重建容器並保留原資料卷與設定。舊版 Server 請用 Docker Compose 拉取新映像，或從 GitHub Release 手動更換執行檔。完成這次升級後，控制台才能辨識四段版本。
- 已有 SmartDNS systemd 更新器的主機，即使 `--repo` 已正確，也須依[啟用控制台遠端更新](./openflare-dns.md#启用控制台远程更新)遷移：先下載新版 `update-openflare-dns.sh`，以 root 執行 `sudo bash update-openflare-dns.sh --enable-remote --repo XiaoLong-Taiwan/longshang-openflare` 重新註冊，再確認 `/opt/openflare-dns/update-openflare-dns.sh` 與 `openflare-dns-update.service` 的 `ExecStart` 使用新版腳本，最後才從控制台更新。此步驟不更新 DNS 執行檔。

## 从 v3.6.x 迁移至 v4.0.0

v4.0.0 起使用基于 Pingora 的 `openflare-edge` 替代原 OpenResty 运行时；升级前记录原节点专属令牌，原 OpenResty 性能参数须在 **性能策略** 中重新配置。

1. 升级 OpenFlare Server 至 v4.0.0+，等待内置迁移自动完成并生成站点快照。
2. 逐台停用旧版服务并按 [部署 OpenFlare Edge](./openflare-edge.md) 使用原节点令牌安装新网关（可保留节点 ID、历史统计与域名绑定）：

   ```bash
   sudo systemctl stop openflare-agent openresty 2>/dev/null || true
   sudo systemctl disable openflare-agent openresty 2>/dev/null || true
   ```

3. 确认节点上线并正常响应 HTTP/HTTPS 后，再推进下一台节点。

## 升级至配置契约 v4（TLS 私钥内存态）

配置契约 v4（`tls-memory-keys-v1`）不再将 TLS 私钥写入快照文件：

1. 将 Server 与所有 `openflare-edge` 同步升级至支持 `POST /api/v1/agent/tls/keys` 的兼容版本。
2. 迁移 `202611230002_scrub_config_version_private_keys.sql` 会自动清除历史快照中残留的私钥字段并触发重编。
3. 离线冷重启期间，节点立即从本地快照恢复 HTTP 服务，待控制端恢复连通后自动拉取内存私钥恢复 HTTPS，无需重启。

## OpenFlare Server 升级

### 备份数据库

```bash
# PostgreSQL
docker compose exec postgres pg_dump -U openflare openflare > openflare_backup_$(date +%Y%m%d).sql

# SQLite
cp ./openflare-data/openflare.db ./openflare-data/openflare_backup_$(date +%Y%m%d).db
```

### 更新服务

```bash
# Docker Compose
docker compose pull && docker compose up -d

# 源码部署
git fetch --tags && git checkout <TARGET_VERSION_TAG>
make build-embedded && ./bin/openflare-server all
```

Server 启动时自动执行未运行的 goose 迁移并重编站点快照。

## OpenFlare Edge 更新

- **控制台远程更新**：在 **节点管理** 节点详情点击 **更新边缘节点** 选择稳定版或 Canary 标签，或开启 **自动更新节点**（每 6 小时自动检测稳定版）。
- **主机脚本更新**：自动保留令牌、快照与 GeoIP 库，并在缺失时补充 `CAP_NET_RAW` 能力：

  ```bash
  curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-edge.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
  # 預覽版附加 canary；指定新版用 --version v4.2.2.1，舊版可用 edge-v*
  ```

- **Docker 更新**：保留 `openflare-edge-data` 数据卷，拉取 `:latest`（或 `:canary`）并重建容器。

## OpenFlare DNS 更新

- **控制台远程更新**：已启用 `openflare-dns-update.path` 的 systemd 主机可在 **DNS 管理** > **SmartDNS** > **权威实例** 执行单台或批量更新（启动失败时自动回滚）。`openflare-dns-update.service` 会沿用安装或注册时写入的 `--repo`，修改控制面的 `smartdns_update_repo` 不会更新该单元。若仍指向上游，请用本仓库的更新脚本重新注册。见[启用控制台远程更新](./openflare-dns.md#启用控制台远程更新)。
- **主机脚本更新**：保留 `identity.json`、`last-snapshot.bin` 与 GeoIP 库：

  ```bash
  curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-dns.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
  # 預覽版附加 canary；指定新版用 --version v4.2.2.1，舊版可用 dns-v*
  ```

- **Docker 更新**：保留 `openflare_dns_data` 数据卷，拉取 `:latest`（或 `:canary`）并重建容器。

## OpenFlare Relay 与 OpenFlared 更新

- **控制台远程更新**：非 root 的 systemd 主机可在 **内网穿透** 中继或隧道详情页触发更新或开启每 6 小时的稳定版自动检查（双槽位 `next -> trial -> active` 试运行切换）。
- **主机脚本更新**：

  ```bash
  curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-relay.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
  curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflared.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
  # 預覽版附加 canary；指定新版用 --version v4.2.2.1，舊版可用 tunnel-v*
  ```

- **Docker 更新**：保留原数据卷与环境变量，拉取最新镜像重建容器。

## 回滚与排障

升级后若服务未就绪，先检查日志：

```bash
sudo journalctl -u openflare-edge -n 100 --no-pager
sudo journalctl -u openflare-dns -n 100 --no-pager
sudo journalctl -u openflare-relay -n 100 --no-pager
sudo journalctl -u openflared -n 100 --no-pager
```

各组件在启动失败时均会保留既有健康配置或自动回退上一版本；如需手动回滚至历史标签，使用对应更新脚本传入 `--version <TAG>` 即可，无需重设令牌或状态目录。
