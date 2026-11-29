# Changelog

The [Simplified Chinese changelog](../../changelog/index.md) retains the release history from upstream [Rain-kl/OpenFlare](https://github.com/Rain-kl/OpenFlare).

## [Unreleased]

## [v4.2.1] - 2026-11-29

- The default update repository is now `XiaoLong-Taiwan/longshang-openflare`, and deployment examples use `ghcr.io/xiaolong-taiwan`. Existing SmartDNS systemd installations can switch their registered update repository by following [Upgrades & maintenance](../deployment/upgrade.md).
- Fixed an issue that prevented Linux Edge nodes from running scheduled latency checks and active network probes after a self-update.
- Reduced the memory used by NetIntel's CAIDA and BGP data, including during refreshes.
- Standardized table and list action buttons and removed a redundant description from the site overview.
