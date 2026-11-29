// Copyright 2026 Arctel.net
// SPDX-License-Identifier: Apache-2.0

package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Rain-kl/Wavelet/internal/integration/githubrelease"
	"github.com/Rain-kl/Wavelet/internal/model"
	"github.com/Rain-kl/Wavelet/internal/openflare/protocol"
	"github.com/Rain-kl/Wavelet/internal/repository"
	"github.com/Rain-kl/Wavelet/pkg/httppool"
	"github.com/Rain-kl/Wavelet/pkg/logger"
)

const (
	defaultTunnelUpdateRepo        = "XiaoLong-Taiwan/longshang-openflare"
	tunnelReleasePrefix            = "tunnel-"
	tunnelReleasePageSize          = 100
	maxTunnelReleaseMetadataBytes  = 16 << 20
	tunnelReleaseHTTPTimeout       = 15 * time.Second
	channelStable                  = "stable"
	channelPreview                 = "preview"
	defaultTunnelHeartbeatMS       = 5000
	defaultTunnelLeaseTTLSeconds   = 30
	defaultTunnelHARelays          = 2
	githubReleasesEndpointTemplate = "https://api.github.com/repos/%s/releases?per_page=%d"
)

var (
	githubRepoPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+$`)
	releaseHTTPClientFn = func() *http.Client { return httppool.NewClient(tunnelReleaseHTTPTimeout) }
)

// TunnelReleaseInfo 描述最新可用的 Tunnel 執行檔版本。
//
//nolint:revive // keeps explicit Tunnel prefix to distinguish from Relay and RelayPool types/handlers and preserve Swagger schema
type TunnelReleaseInfo struct {
	Channel     string `json:"channel"`
	Repository  string `json:"repository"`
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

// BinaryUpdateInput requests an immediate binary update on a relay or tunnel connector group.
type BinaryUpdateInput struct {
	Channel string `json:"channel"`
	Tag     string `json:"tag"`
}

type githubReleaseEntry struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
	Draft       bool   `json:"draft"`
	Assets      []struct {
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"assets"`
}

const (
	relayReleaseRole     = "openflare-relay"
	connectorReleaseRole = "openflared"
)

func (entry *githubReleaseEntry) hasTunnelAsset(role string) bool {
	if strings.HasPrefix(entry.TagName, tunnelReleasePrefix) {
		return true
	}
	for _, asset := range entry.Assets {
		if asset.State != "uploaded" {
			continue
		}
		for _, arch := range [...]string{"amd64", "arm64"} {
			suffix := "_" + entry.TagName + "_linux_" + arch + ".tar.gz"
			if asset.Name == "openflare-tunnel"+suffix ||
				(role != "" && asset.Name == role+suffix) ||
				(role == "" && (asset.Name == relayReleaseRole+suffix || asset.Name == connectorReleaseRole+suffix)) {
				return true
			}
		}
	}
	return false
}

func resolveTunnelUpdateRepo(ctx context.Context) string {
	sc, err := repository.GetSystemConfigByKey(ctx, model.ConfigKeyTunnelUpdateRepo)
	if err == nil {
		repo := strings.TrimSpace(sc.Value)
		if githubRepoPattern.MatchString(repo) {
			return repo
		}
	}
	return defaultTunnelUpdateRepo
}

func resolveTunnelHeartbeatMS(ctx context.Context) int {
	val, err := repository.GetIntByKey(ctx, model.ConfigKeyTunnelHeartbeatInterval)
	if err == nil && val > 0 {
		return val
	}
	return defaultTunnelHeartbeatMS
}

func resolveTunnelLeaseTTLSeconds(ctx context.Context) int {
	val, err := repository.GetIntByKey(ctx, model.ConfigKeyTunnelLeaseTTLSeconds)
	if err == nil && val > 0 {
		return val
	}
	return defaultTunnelLeaseTTLSeconds
}

func resolveDefaultHARelays(ctx context.Context) int {
	val, err := repository.GetIntByKey(ctx, model.ConfigKeyTunnelDefaultHARelays)
	if err == nil && val > 0 {
		return val
	}
	return defaultTunnelHARelays
}

func normalizeUpdateChannel(channel string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "", channelStable:
		return channelStable, nil
	case channelPreview:
		return channelPreview, nil
	default:
		return "", newValidationError(errInvalidUpdateChannel)
	}
}

func matchesTunnelUpdateTag(tag, applied string) bool {
	return githubrelease.MatchesComponentTag(strings.TrimSpace(tag), strings.TrimSpace(applied), tunnelReleasePrefix)
}

func resolveTunnelUpdateTag(ctx context.Context, channel, tag, role string) (string, error) {
	if tag == "" {
		release, err := getLatestTunnelRelease(ctx, resolveTunnelUpdateRepo(ctx), channel, role)
		if err != nil {
			return "", err
		}
		return release.TagName, nil
	}
	version, ok := githubrelease.ParseComponentTag(tag, tunnelReleasePrefix)
	if !ok {
		return "", newValidationError(errRelayUpdateTagRequired)
	}
	if strings.HasPrefix(tag, tunnelReleasePrefix) {
		return tag, nil
	}
	endpoint := fmt.Sprintf("https://api.github.com/repos/%s/releases/tags/%s", resolveTunnelUpdateRepo(ctx), url.PathEscape(tag))
	var entry githubReleaseEntry
	if err := fetchTunnelReleaseMetadata(ctx, endpoint, &entry); err != nil {
		return "", err
	}
	if entry.TagName != tag || entry.Draft || !entry.hasTunnelAsset(role) ||
		(channel == channelStable && (entry.Prerelease || version.IsPrerelease())) {
		return "", newValidationError(errRelayReleaseNotFound)
	}
	return tag, nil
}

func fetchTunnelReleaseMetadata(ctx context.Context, endpoint string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "OpenFlare-ControlPlane")

	resp, err := releaseHTTPClientFn().Do(req)
	if err != nil {
		logger.WarnF(ctx, "fetch tunnel release metadata failed: %v", err)
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github releases API returned status %d", resp.StatusCode)
	}
	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, maxTunnelReleaseMetadataBytes))
	if err != nil {
		return err
	}
	return json.Unmarshal(rawBody, result)
}

// GetLatestTunnelRelease 查詢同一 channel 中最新可用的 Tunnel Release。
func GetLatestTunnelRelease(ctx context.Context, rawChannel string) (*TunnelReleaseInfo, error) {
	channel, err := normalizeUpdateChannel(rawChannel)
	if err != nil {
		return nil, err
	}
	return getLatestTunnelRelease(ctx, resolveTunnelUpdateRepo(ctx), channel, "")
}

func getLatestTunnelRelease(ctx context.Context, repo, channel, role string) (*TunnelReleaseInfo, error) {
	endpoint := fmt.Sprintf(githubReleasesEndpointTemplate, repo, tunnelReleasePageSize)
	var releases []githubReleaseEntry
	if err := fetchTunnelReleaseMetadata(ctx, endpoint, &releases); err != nil {
		return nil, err
	}

	var best *githubReleaseEntry
	var bestVersion githubrelease.Version
	for i := range releases {
		entry := &releases[i]
		if entry.Draft {
			continue
		}
		ver, ok := githubrelease.ParseComponentTag(entry.TagName, tunnelReleasePrefix)
		if !ok || !entry.hasTunnelAsset(role) {
			continue
		}
		if channel == channelStable && (entry.Prerelease || ver.IsPrerelease()) {
			continue
		}
		if best == nil || ver.Compare(bestVersion) > 0 {
			best = entry
			bestVersion = ver
		}
	}
	if best == nil {
		return nil, newValidationError(errRelayReleaseNotFound)
	}
	return &TunnelReleaseInfo{
		Channel:     channel,
		Repository:  repo,
		TagName:     best.TagName,
		Name:        best.Name,
		Body:        best.Body,
		HTMLURL:     best.HTMLURL,
		PublishedAt: best.PublishedAt,
		Prerelease:  best.Prerelease || bestVersion.IsPrerelease(),
	}, nil
}

func buildTunnelUpdateSettings(ctx context.Context, autoUpdate, requested bool, channel, tag string) *protocol.TunnelUpdateSettings {
	repo := resolveTunnelUpdateRepo(ctx)
	normalizedChannel, err := normalizeUpdateChannel(channel)
	if err != nil {
		normalizedChannel = channelStable
	}
	trimmedTag := strings.TrimSpace(tag)
	if !autoUpdate && !requested && trimmedTag == "" {
		return nil
	}
	return &protocol.TunnelUpdateSettings{
		Repo:       repo,
		AutoUpdate: autoUpdate,
		Channel:    normalizedChannel,
		Tag:        trimmedTag,
	}
}
