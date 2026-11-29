# Upgrades & maintenance

Back up the primary relational database and verify site configuration sync before upgrading components.

When switching from upstream to longshang-openflare, check release availability and the [deployment access requirements](./index.md). For container deployments, update the image reference in Compose or your container configuration as shown in the component guide before pulling. To have version checks follow this distribution, review `update_upstream_repository`, `agent_update_repo`, `smartdns_update_repo`, and `tunnel_update_repo` in the [configuration reference](../reference/configuration.md).

## Migrating to unified version tags

Install `jq` on Linux hosts first. The updated installers and updaters use it to select a GitHub Release tag and match an asset by its exact component, version, and architecture. Use `--version v4.2.2.1` to pin a unified version. To install or roll back to a legacy version whose matching asset is still available, pass the actual `edge-v*`, `dns-v*`, or `tunnel-v*` tag instead.

- Do not rely on built-in updaters in older Edge, Relay, or OpenFlared versions to switch to unified tags. Upgrade once using the corresponding named updater from `main` below (optionally add `--version v4.2.2.1`), or recreate the container with the new versioned image and keep its existing volume and settings. For older Server versions, pull the new image with Docker Compose or manually replace the executable from the GitHub Release. The console recognizes four-part versions after this upgrade.
- On SmartDNS hosts with a systemd updater already installed, follow [Enable remote console updates](./openflare-dns.md#enable-remote-console-updates) even if `--repo` is already correct. Download the new `update-openflare-dns.sh`, run `sudo bash update-openflare-dns.sh --enable-remote --repo XiaoLong-Taiwan/longshang-openflare`, and verify that `/opt/openflare-dns/update-openflare-dns.sh` and the `ExecStart` in `openflare-dns-update.service` use the new script before updating from the console. This step does not update the DNS binary.

## Migrating from v3.6.x to v4.0.0

v4.0.0 replaces the legacy OpenResty runtime with the Pingora-based `openflare-edge` gateway. Record each node's dedicated token beforehand and reconfigure legacy performance settings under **Performance policies**.

1. Upgrade OpenFlare Server to v4.0.0+ and wait for automatic migrations and snapshot compilation.
2. Stop legacy services on each edge host and install `openflare-edge` following [Deploy OpenFlare Edge](./openflare-edge.md) using the original node token (preserving node ID, metrics, and domain bindings):

   ```bash
   sudo systemctl stop openflare-agent openresty 2>/dev/null || true
   sudo systemctl disable openflare-agent openresty 2>/dev/null || true
   ```

3. Verify HTTP/HTTPS traffic on each migrated node before moving to the next host.

## Upgrading to configuration contract v4 (in-memory TLS keys)

Contract v4 (`tls-memory-keys-v1`) removes TLS private keys from edge disk snapshots:

1. Upgrade Server and all `openflare-edge` nodes together to versions supporting `POST /api/v1/agent/tls/keys`.
2. Migration `202611230002_scrub_config_version_private_keys.sql` automatically strips legacy private keys from stored snapshots and triggers recompilation.
3. During control-plane outages, cold-restarted edge nodes recover HTTP routes immediately from `snapshot.json` and hydrate HTTPS keys into memory automatically once connectivity returns, with no restart needed.

## OpenFlare Server upgrades

### Back up the database

```bash
# PostgreSQL
docker compose exec postgres pg_dump -U openflare openflare > openflare_backup_$(date +%Y%m%d).sql

# SQLite
cp ./openflare-data/openflare.db ./openflare-data/openflare_backup_$(date +%Y%m%d).db
```

### Update the service

```bash
# Docker Compose
docker compose pull && docker compose up -d

# Source build
git fetch --tags && git checkout <TARGET_VERSION_TAG>
make build-embedded && ./bin/openflare-server all
```

On startup, the Server applies pending goose migrations and recompiles site snapshots.

## OpenFlare Edge updates

- **Console remote update**: Open **Nodes** > node details and click **Update Edge Node** for a stable or Canary tag, or enable **Auto-update Node** (checks stable tags every 6 hours).
- **Host script update**: Preserves tokens, snapshots, and GeoIP databases, and adds `CAP_NET_RAW` if missing:

  ```bash
  curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-edge.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
  # Append canary for prereleases; use --version v4.2.2.1 to pin (legacy edge-v* tags also work)
  ```

- **Docker update**: Pull `:latest` (or `:canary`) and recreate the container while keeping the `openflare-edge-data` volume.

## OpenFlare DNS updates

- **Console remote update**: Linux systemd hosts with `openflare-dns-update.path` enabled support single or batch updates (with automatic rollback on failed readiness) under **DNS** > **SmartDNS** > **Authoritative Instances**. `openflare-dns-update.service` keeps the `--repo` value from installation or registration. Changing `smartdns_update_repo` on the control plane does not update this unit. If the unit still points upstream, re-register it with this repository's updater. See [Enable remote console updates](./openflare-dns.md#enable-remote-console-updates).
- **Host script update**: Preserves `identity.json`, `last-snapshot.bin`, and GeoIP files:

  ```bash
  curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-dns.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
  # Append canary for prereleases; use --version v4.2.2.1 to pin (legacy dns-v* tags also work)
  ```

- **Docker update**: Pull `:latest` (or `:canary`) and recreate the container keeping the `openflare_dns_data` volume.

## OpenFlare Relay and OpenFlared updates

- **Console remote update**: On non-root Linux systemd hosts, trigger staged updates or enable 6-hour stable checks (`next -> trial -> active`) from Relay or Tunnel details under **Tunnels**.
- **Host script update**:

  ```bash
  curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflare-relay.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
  curl -fsSL https://raw.githubusercontent.com/XiaoLong-Taiwan/longshang-openflare/main/scripts/update-openflared.sh | sudo bash -s -- --repo XiaoLong-Taiwan/longshang-openflare
  # Append canary for prereleases; use --version v4.2.2.1 to pin (legacy tunnel-v* tags also work)
  ```

- **Docker update**: Pull the latest image and recreate the container with the existing volume and environment variables.

## Rollbacks and troubleshooting

If a component fails to start after an update, inspect service logs:

```bash
sudo journalctl -u openflare-edge -n 100 --no-pager
sudo journalctl -u openflare-dns -n 100 --no-pager
sudo journalctl -u openflare-relay -n 100 --no-pager
sudo journalctl -u openflared -n 100 --no-pager
```

Each updater preserves existing healthy state or restores the previous binary automatically on startup failure. To pin or roll back manually, rerun the component updater with `--version <TAG>`; existing tokens and state directories stay intact.
