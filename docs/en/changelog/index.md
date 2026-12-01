# Changelog

The [Simplified Chinese changelog](../../changelog/index.md) retains the release history from upstream [Rain-kl/OpenFlare](https://github.com/Rain-kl/OpenFlare).

## [Unreleased]

## [v4.2.2.5] - 2026-12-01

- Daily maintenance compacts ordinary PostgreSQL and SQLite node access logs older than seven days into daily summaries shown in the access log overview. WAF and audit details keep their existing retention.
- Daily maintenance reclaims unused pages on SQLite primary databases configured for incremental vacuum.

## [v4.2.2.4] - 2026-12-01

- Fixed Server upgrades interrupted by browser request timeouts. The console shows background progress and verifies the running version after restart.
- The About tab checks for updates when opened and every five minutes while open.
- Native installs can opt in with `APP_AUTO_UPDATE=true` to install newer stable releases. Checks run at startup and every five minutes.

## [v4.2.2.3] - 2026-12-01

- In Proxy Routes → Origin Timeouts, set TCP connect, total connect, read, write, and connection pool idle timeouts per site. Blank fields inherit the Edge node settings. The new settings require Edge v4.2.2.3 or later.

## [v4.2.2.2] - 2026-11-29

- Integrated the last upstream updates before the Elastic License 2.0 switch and retained Apache-2.0.
- Pages release synchronization no longer blocks other Edge configuration updates, and deployment downloads support conditional range requests.
- Improved error reporting for nodes, Tunnel, and network tools, and fixed release checks that incorrectly reported annotated tags as changed.

## [v4.2.2.1] - 2026-11-29

- Native archives are available in one GitHub Release, and all five container images can be deployed with the same version tag. `latest` advances only after a newer stable release succeeds in full.
- Edge, SmartDNS, Relay, and OpenFlared install and update scripts use `jq` to select the release tag and exact archive. They still accept legacy component tags. Follow [Upgrades & maintenance](../deployment/upgrade.md) to migrate existing nodes; SmartDNS hosts with remote updates already enabled must re-register the updater.

## [v4.2.2] - 2026-11-29

- Renamed the Relay and OpenFlared container images to `longshang-openflare-relay` and `longshang-openflared` to avoid existing package names in the account. Deployment commands in the console now use those images.

## [v4.2.1] - 2026-11-29

- The default update repository is now `XiaoLong-Taiwan/longshang-openflare`, and deployment examples use `ghcr.io/xiaolong-taiwan`. Existing SmartDNS systemd installations can switch their registered update repository by following [Upgrades & maintenance](../deployment/upgrade.md).
- Fixed an issue that prevented Linux Edge nodes from running scheduled latency checks and active network probes after a self-update.
- Reduced the memory used by NetIntel's CAIDA and BGP data, including during refreshes.
- Standardized table and list action buttons and removed a redundant description from the site overview.
