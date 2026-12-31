use crate::{EDGE_VERSION, edge_user_agent};
use anyhow::{Context, Result, bail, ensure};
use flate2::read::GzDecoder;
use reqwest::Client;
use semver::{Prerelease, Version};
use serde::Deserialize;
use sha2::{Digest, Sha256};
use std::cmp::Ordering;
use std::io::{self, Read, Seek, Write};
use std::os::unix::fs::PermissionsExt;
use std::path::Path;
use std::time::Duration;
use tempfile::NamedTempFile;
use url::Url;

use super::UpdatePlan;

const MAX_RELEASE_LIST: usize = 16 * 1024 * 1024;
const RELEASE_PAGE_SIZE: usize = 100;
const MAX_PACKAGE: usize = 128 * 1024 * 1024;
const MAX_EXPANDED_PACKAGE: u64 = 256 * 1024 * 1024;
const MAX_MANIFEST: u64 = 4096;

#[derive(Deserialize)]
struct Release {
    tag_name: String,
    draft: bool,
    prerelease: bool,
    assets: Vec<Asset>,
}

#[derive(Clone, Deserialize)]
struct Asset {
    name: String,
    digest: Option<String>,
}

struct ReleasePackage {
    tag: String,
    bare_version: String,
    asset: Asset,
}

impl ReleasePackage {
    fn new(tag: &str, version: &ReleaseVersion<'_>, asset: &Asset) -> Self {
        Self {
            tag: tag.to_owned(),
            bare_version: version.bare.to_owned(),
            asset: asset.clone(),
        }
    }

    fn download_url(&self, repo: &str) -> String {
        format!(
            "https://github.com/{repo}/releases/download/{}/{}",
            self.tag, self.asset.name
        )
    }
}

pub(super) fn client() -> Result<Client> {
    Ok(Client::builder()
        .user_agent(edge_user_agent())
        .https_only(true)
        .connect_timeout(Duration::from_secs(10))
        .timeout(Duration::from_secs(180))
        .redirect(reqwest::redirect::Policy::custom(|attempt| {
            let allowed = matches!(
                attempt.url().host_str(),
                Some(
                    "api.github.com"
                        | "github.com"
                        | "release-assets.githubusercontent.com"
                        | "objects.githubusercontent.com"
                )
            );
            if allowed && attempt.url().scheme() == "https" && attempt.previous().len() < 5 {
                attempt.follow()
            } else {
                attempt.error("unexpected GitHub release redirect")
            }
        }))
        .build()?)
}

pub(super) async fn download(
    client: &Client,
    state_dir: &Path,
    plan: &UpdatePlan,
) -> Result<Option<NamedTempFile>> {
    let repo = validate_repo(&plan.repo)?;
    let mut url = Url::parse(&format!("https://api.github.com/repos/{repo}/releases"))?;
    let selection = if let Some(tag) = &plan.tag {
        let version = parse_tag(tag).context("invalid requested Edge tag")?;
        if !is_newer(&version, EDGE_VERSION) {
            return Ok(None);
        }
        url.path_segments_mut().unwrap().extend(["tags", tag]);
        let release: Release = metadata(client, url).await?;
        ensure!(
            !release.draft && release.tag_name == *tag,
            "unexpected Edge release tag"
        );
        let asset = asset_for(&release, std::env::consts::ARCH)
            .context("Edge release package is unavailable for this architecture")?;
        Some(ReleasePackage::new(tag, &version, asset))
    } else {
        find_update(client, url, plan.preview()).await?
    };
    let Some(release_package) = selection else {
        return Ok(None);
    };
    let digest = release_package
        .asset
        .digest
        .as_deref()
        .and_then(|digest| digest.strip_prefix("sha256:"))
        .filter(|digest| is_sha256(digest))
        .context("Edge release package has no SHA-256 digest")?;
    let mut response = client
        .get(release_package.download_url(repo))
        .send()
        .await
        .and_then(reqwest::Response::error_for_status)
        .map_err(reqwest::Error::without_url)
        .context("could not download Edge release package")?;
    let mut package = tempfile::tempfile_in(state_dir)?;
    let mut hasher = Sha256::new();
    let mut size = 0;
    while let Some(chunk) = response
        .chunk()
        .await
        .map_err(reqwest::Error::without_url)?
    {
        size += chunk.len();
        ensure!(
            size <= MAX_PACKAGE,
            "Edge release package exceeds the download limit"
        );
        hasher.update(&chunk);
        package.write_all(&chunk)?;
    }
    ensure!(
        digest.eq_ignore_ascii_case(&format!("{:x}", hasher.finalize())),
        "Edge release package checksum mismatch"
    );

    let state_dir = state_dir.to_owned();
    let asset_name = release_package.asset.name;
    let candidate = tokio::task::spawn_blocking(move || {
        package.rewind()?;
        extract(package, &state_dir, &asset_name)
    })
    .await??;
    validate_executable(candidate.path(), &release_package.bare_version).await?;
    Ok(Some(candidate))
}

async fn find_update(
    client: &Client,
    mut base: Url,
    preview: bool,
) -> Result<Option<ReleasePackage>> {
    base.query_pairs_mut()
        .append_pair("per_page", &RELEASE_PAGE_SIZE.to_string());
    for page in 1_u64.. {
        let mut url = base.clone();
        if page > 1 {
            url.query_pairs_mut().append_pair("page", &page.to_string());
        }
        let releases: Vec<Release> = metadata(client, url).await?;
        if let Some((tag, version, asset)) =
            latest_release(&releases, std::env::consts::ARCH, preview)
        {
            return Ok(
                is_newer(&version, EDGE_VERSION).then(|| ReleasePackage::new(tag, &version, asset))
            );
        }
        if releases.len() < RELEASE_PAGE_SIZE {
            break;
        }
    }
    Ok(None)
}

async fn metadata<T: serde::de::DeserializeOwned>(client: &Client, url: Url) -> Result<T> {
    let mut response = client
        .get(url)
        .header(reqwest::header::ACCEPT, "application/vnd.github+json")
        .timeout(Duration::from_secs(15))
        .send()
        .await?
        .error_for_status()?;
    let mut body = Vec::new();
    while let Some(chunk) = response.chunk().await? {
        ensure!(
            body.len() + chunk.len() <= MAX_RELEASE_LIST,
            "Edge release metadata exceeds the size limit"
        );
        body.extend_from_slice(&chunk);
    }
    Ok(serde_json::from_slice(&body)?)
}

fn validate_repo(repo: &str) -> Result<&str> {
    let (owner, name) = repo
        .split_once('/')
        .context("invalid Edge release repository")?;
    let component = |value: &str, allow_dot| {
        !value.is_empty()
            && !matches!(value, "." | "..")
            && value.bytes().all(|c| {
                c.is_ascii_alphanumeric() || matches!(c, b'-' | b'_') || allow_dot && c == b'.'
            })
    };
    ensure!(
        component(owner, false) && component(name, true),
        "invalid Edge release repository"
    );
    Ok(repo)
}

struct ReleaseVersion<'a> {
    bare: &'a str,
    core: [u64; 4],
    pre: Prerelease,
}

impl<'a> ReleaseVersion<'a> {
    fn parse(bare: &'a str) -> Option<Self> {
        let (version, revision) = if let Ok(version) = Version::parse(bare) {
            (version, 0)
        } else {
            // 第四段獨立比較，其餘部分沿用 SemVer 的驗證與預發版排序。
            let (core, suffix) = bare.split_at(bare.find(['-', '+']).unwrap_or(bare.len()));
            let (core, revision) = core.rsplit_once('.')?;
            if (revision.len() > 1 && revision.starts_with('0'))
                || !revision.bytes().all(|b| b.is_ascii_digit())
            {
                return None;
            }
            (
                Version::parse(&format!("{core}{suffix}")).ok()?,
                revision.parse().ok()?,
            )
        };
        Some(Self {
            bare,
            core: [version.major, version.minor, version.patch, revision],
            pre: version.pre,
        })
    }

    fn cmp_precedence(&self, other: &ReleaseVersion<'_>) -> Ordering {
        self.core
            .cmp(&other.core)
            .then_with(|| self.pre.cmp(&other.pre))
    }
}

fn parse_tag(tag: &str) -> Option<ReleaseVersion<'_>> {
    if tag.len() > 64 || tag.contains('+') {
        return None;
    }
    ReleaseVersion::parse(
        tag.strip_prefix("edge-v")
            .or_else(|| tag.strip_prefix('v'))?,
    )
}

fn is_newer(target: &ReleaseVersion<'_>, current: &str) -> bool {
    let current = current
        .strip_prefix("edge-v")
        .or_else(|| current.strip_prefix('v'))
        .unwrap_or(current);
    current == "dev"
        || ReleaseVersion::parse(current)
            .is_some_and(|current| target.cmp_precedence(&current).is_gt())
}

fn asset_for<'a>(release: &'a Release, arch: &str) -> Option<&'a Asset> {
    let arch = match arch {
        "x86_64" => "amd64",
        "aarch64" => "arm64",
        _ => return None,
    };
    let expected = format!("openflare-edge_{}_linux_{arch}.tar.gz", release.tag_name);
    release.assets.iter().find(|asset| asset.name == expected)
}

fn latest_release<'a>(
    releases: &'a [Release],
    arch: &str,
    preview: bool,
) -> Option<(&'a str, ReleaseVersion<'a>, &'a Asset)> {
    releases
        .iter()
        .filter(|release| !release.draft && release.prerelease == preview)
        .filter_map(|release| {
            let version = parse_tag(&release.tag_name)?;
            if version.pre.is_empty() == preview {
                return None;
            }
            Some((
                release.tag_name.as_str(),
                version,
                asset_for(release, arch)?,
            ))
        })
        .max_by(|(left_tag, left, _), (right_tag, right, _)| {
            left.cmp_precedence(right)
                .then_with(|| left_tag.starts_with('v').cmp(&right_tag.starts_with('v')))
        })
}

fn is_sha256(value: &str) -> bool {
    value.len() == 64 && value.bytes().all(|b| b.is_ascii_hexdigit())
}

fn extract(package: impl Read, state_dir: &Path, asset_name: &str) -> Result<NamedTempFile> {
    let prefix = Path::new(asset_name.trim_end_matches(".tar.gz"));
    let executable = prefix.join("openflare-edge");
    let manifest = prefix.join("SHA256SUMS");
    let mut archive = tar::Archive::new(GzDecoder::new(package).take(MAX_EXPANDED_PACKAGE));
    let mut candidate = NamedTempFile::new_in(state_dir)?;
    let mut seen_executable = false;
    let mut checksum = None;
    let mut hasher = Sha256::new();
    for entry in archive.entries()? {
        let mut entry = entry?;
        let path = entry.path()?;
        if path == executable {
            ensure!(
                !seen_executable && entry.header().entry_type().is_file(),
                "invalid Edge executable entry"
            );
            io::copy(&mut entry, &mut candidate)?;
            candidate.as_file_mut().rewind()?;
            io::copy(candidate.as_file_mut(), &mut hasher)?;
            seen_executable = true;
        } else if path == manifest {
            ensure!(
                checksum.is_none()
                    && entry.header().entry_type().is_file()
                    && entry.size() <= MAX_MANIFEST,
                "invalid Edge checksum manifest"
            );
            let mut contents = String::new();
            entry.read_to_string(&mut contents)?;
            checksum = contents.lines().find_map(|line| {
                let (sum, name) = line.split_once(' ')?;
                (name.trim_start().trim_start_matches('*') == "openflare-edge" && is_sha256(sum))
                    .then(|| sum.to_ascii_lowercase())
            });
            ensure!(checksum.is_some(), "missing Edge executable checksum");
        }
    }
    ensure!(
        seen_executable && checksum.as_deref() == Some(&format!("{:x}", hasher.finalize())),
        "Edge executable checksum mismatch"
    );
    candidate
        .as_file()
        .set_permissions(std::fs::Permissions::from_mode(0o700))?;
    candidate.as_file().sync_all()?;
    // Reopen read-only before execution to avoid ETXTBSY on Linux.
    let (file, path) = candidate.into_parts();
    drop(file);
    let file = std::fs::File::open(&path)?;
    Ok(NamedTempFile::from_parts(file, path))
}

async fn validate_executable(path: &Path, version: &str) -> Result<()> {
    for (arg, expected) in [
        ("--version", format!("openflare-edge {version}")),
        (
            "config-sync-version",
            crate::control::config_sync::VERSION.to_string(),
        ),
        ("self-update-version", super::VERSION.to_string()),
    ] {
        let output = tokio::time::timeout(
            Duration::from_secs(10),
            tokio::process::Command::new(path)
                .arg(arg)
                .env_remove("NOTIFY_SOCKET")
                .kill_on_drop(true)
                .output(),
        )
        .await
        .context("staged Edge binary compatibility check timed out")?
        .context("could not execute staged Edge binary")?;
        if !output.status.success() || String::from_utf8_lossy(&output.stdout).trim() != expected {
            bail!("Edge executable failed the {arg} compatibility check");
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use flate2::{Compression, write::GzEncoder};

    fn asset(name: impl Into<String>) -> Asset {
        Asset {
            name: name.into(),
            digest: None,
        }
    }

    fn release(tag: &str, prerelease: bool) -> Release {
        Release {
            tag_name: tag.to_owned(),
            draft: false,
            prerelease,
            assets: vec![asset(format!("openflare-edge_{tag}_linux_amd64.tar.gz"))],
        }
    }

    #[test]
    fn compares_release_revisions_before_prereleases() {
        let revision = parse_tag("v4.2.2.10").unwrap();
        assert!(is_newer(&revision, "4.2.2.2"));
        assert!(is_newer(&revision, "edge-v4.2.2"));
        assert!(is_newer(&revision, "v4.2.2.10-rc.1"));
        assert!(!is_newer(&revision, "4.2.2.10"));
        assert!(!is_newer(&revision, "4.2.2.11"));
        assert!(!is_newer(&revision, "4.2.3"));
        let preview = parse_tag("v4.2.2.1-canary.10").unwrap();
        assert!(is_newer(&preview, "4.2.2.1-canary.2"));
        assert!(is_newer(&preview, "4.2.2"));
        assert!(!is_newer(&preview, "4.2.2.1"));
        let legacy = parse_tag("edge-v4.2.2").unwrap();
        assert!(is_newer(&legacy, "dev"));
        assert!(!is_newer(&legacy, "4.2.2.0"));
        assert!(!is_newer(&parse_tag("v4.2.2.0").unwrap(), "4.2.2"));
        for tag in [
            "4.2.2.1",
            "tunnel-v4.2.2",
            "v4.2",
            "v4.2.2.",
            "v4.2.2.1.2",
            "v4.2.2.18446744073709551616",
            "v4.2.2.1+build",
            "v4.2.2.1-canary.01",
            "v4.2.2.1/rc",
        ] {
            assert!(parse_tag(tag).is_none(), "accepted {tag}");
        }
    }

    #[test]
    fn selects_a_stable_edge_release_for_this_architecture() {
        let mut draft = release("v5.0.0", false);
        draft.draft = true;
        let mut other_assets = release("v99.0.0", false);
        other_assets.assets = vec![
            asset("openflare-tunnel_v99.0.0_linux_amd64.tar.gz"),
            asset("openflare-edge_edge-v99.0.0_linux_amd64.tar.gz"),
            asset("openflare-edge_v99.0.0_linux_amd64.tar.gz.sig"),
            asset("openflare-edge_v99.0.0_linux_arm64.tar.gz"),
        ];
        assert!(asset_for(&other_assets, "x86_64").is_none());
        assert!(asset_for(&other_assets, "riscv64").is_none());
        assert_eq!(
            asset_for(&other_assets, "aarch64").unwrap().name,
            "openflare-edge_v99.0.0_linux_arm64.tar.gz"
        );
        let releases = [
            release("edge-v4.2.2", false),
            release("v4.2.2.10", false),
            release("v4.2.2.2", false),
            release("v4.2.3-canary", false),
            release("v4.2.3", true),
            release("v4.2.3.1-canary.9", true),
            release("v4.2.3.1-canary.10", true),
            release("tunnel-v6.0.0", false),
            other_assets,
            draft,
        ];
        let (tag, version, asset) = latest_release(&releases, "x86_64", false).unwrap();
        let package = ReleasePackage::new(tag, &version, asset);
        assert_eq!(package.bare_version, "4.2.2.10");
        assert_eq!(
            package.download_url("owner/repo"),
            "https://github.com/owner/repo/releases/download/v4.2.2.10/openflare-edge_v4.2.2.10_linux_amd64.tar.gz"
        );
        let (tag, version, asset) = latest_release(&releases[..1], "x86_64", false).unwrap();
        let package = ReleasePackage::new(tag, &version, asset);
        assert_eq!(package.tag, "edge-v4.2.2");
        assert_eq!(package.bare_version, "4.2.2");
        let (_, preview, _) = latest_release(&releases, "x86_64", true).unwrap();
        assert_eq!(preview.bare, "4.2.3.1-canary.10");
        assert!(is_newer(&preview, "4.2.3.1-canary.9"));
    }

    #[test]
    fn stages_only_a_binary_matching_the_package_manifest() {
        let asset = "openflare-edge_v4.2.2.1_linux_amd64.tar.gz";
        let dir = tempfile::tempdir().unwrap();
        let binary = b"#!/bin/sh\necho fixture\n";
        let valid_sum = format!("{:x}", Sha256::digest(binary));
        for (sum, valid) in [(valid_sum, true), ("0".repeat(64), false)] {
            let manifest = format!("{sum}  openflare-edge\n");
            let encoder = GzEncoder::new(Vec::new(), Compression::default());
            let mut archive = tar::Builder::new(encoder);
            let prefix = asset.trim_end_matches(".tar.gz");
            for (name, bytes) in [
                ("openflare-edge", binary.as_slice()),
                ("SHA256SUMS", manifest.as_bytes()),
            ] {
                let mut header = tar::Header::new_gnu();
                header.set_size(bytes.len() as u64);
                header.set_mode(0o600);
                archive
                    .append_data(&mut header, format!("{prefix}/{name}"), bytes)
                    .unwrap();
            }
            let archive = archive.into_inner().unwrap().finish().unwrap();
            let result = extract(archive.as_slice(), dir.path(), asset);
            if valid {
                let candidate = result.unwrap();
                assert_eq!(std::fs::read(candidate.path()).unwrap(), binary);
                assert_eq!(
                    candidate.as_file().metadata().unwrap().permissions().mode() & 0o777,
                    0o700
                );
            } else {
                assert!(
                    result
                        .unwrap_err()
                        .to_string()
                        .contains("checksum mismatch")
                );
            }
        }
        assert_eq!(std::fs::read_dir(dir.path()).unwrap().count(), 0);
    }
}
