// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package updater

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Rain-kl/OpenFlare/internal/infra/settings"
	"github.com/Rain-kl/OpenFlare/internal/integration/githubrelease"
	"github.com/Rain-kl/OpenFlare/internal/model"
	"github.com/Rain-kl/OpenFlare/internal/platform/buildinfo"
	"github.com/Rain-kl/OpenFlare/pkg/logger"
	"github.com/Rain-kl/OpenFlare/pkg/util"
	"gorm.io/gorm"
)

const (
	githubAPIBaseURL  = "https://api.github.com"
	maxArchiveSize    = int64(1024 * 1024 * 1024)
	maxReleaseSize    = int64(4 * 1024 * 1024)
	windowsOS         = "windows"
	archiveFileMode   = 0o600
	stagedBinaryMode  = 0o700
	restartDelay      = time.Second
	releaseTimeout    = 8 * time.Second
	upgradeTimeout    = 10 * time.Minute
	autoCheckInterval = 5 * time.Minute
)

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"`
	State              string `json:"state"`
}

type githubRelease struct {
	TagName    string         `json:"tag_name"`
	Name       string         `json:"name"`
	Body       string         `json:"body"`
	HTMLURL    string         `json:"html_url"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Published  time.Time      `json:"published_at"`
	Assets     []releaseAsset `json:"assets"`
}

// Status describes the current build and the newest compatible upstream release.
type Status struct {
	CurrentVersion     string `json:"current_version"`
	BuildTime          string `json:"build_time"`
	LatestVersion      string `json:"latest_version"`
	UpdateAvailable    bool   `json:"update_available"`
	CanUpgrade         bool   `json:"can_upgrade"`
	Prerelease         bool   `json:"prerelease"`
	ReleaseName        string `json:"release_name"`
	ReleaseNotes       string `json:"release_notes"`
	ReleaseURL         string `json:"release_url"`
	PublishedAt        string `json:"published_at"`
	UpstreamRepository string `json:"upstream_repository"`
	AssetName          string `json:"asset_name"`
	Platform           string `json:"platform"`
	UpgradeInProgress  bool   `json:"upgrade_in_progress"`
	UpgradeError       string `json:"upgrade_error"`
}

type releaseClient interface {
	Do(req *http.Request) (*http.Response, error)
}

type manager struct {
	client    releaseClient
	mu        sync.Mutex
	upgrading bool
	active    *Status
	failed    *Status
}

var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)

var defaultManager = &manager{
	client: &http.Client{Timeout: upgradeTimeout, CheckRedirect: checkGitHubRedirect},
}

func checkGitHubRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Port() != "" {
		return errors.New("invalid GitHub redirect")
	}
	host := strings.ToLower(req.URL.Hostname())
	switch via[0].URL.Hostname() {
	case "api.github.com":
		if host == "api.github.com" {
			return nil
		}
	case "github.com":
		if host == "github.com" || host == "release-assets.githubusercontent.com" || host == "objects.githubusercontent.com" {
			return nil
		}
	}
	return errors.New("unexpected GitHub redirect host")
}

func normalizeVersion(version string) (githubrelease.Version, bool) {
	return githubrelease.ParseVersion(version)
}

func parseRepository(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", newBadRequestError(errInvalidRepository)
	}

	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(parsed.Host, "github.com") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return "", newBadRequestError(errInvalidRepository)
		}
		raw = parsed.Path
	}
	repo := strings.TrimSuffix(strings.Trim(raw, "/"), ".git")
	_, name, _ := strings.Cut(repo, "/")
	if !repositoryPattern.MatchString(repo) || name == "." || name == ".." {
		return "", newBadRequestError(errInvalidRepository)
	}
	return repo, nil
}

func archiveExtension() string {
	if runtime.GOOS == windowsOS {
		return "zip"
	}
	return "tar.gz"
}

func expectedAssetName(tag string) string {
	return fmt.Sprintf("wavelet_%s_%s_%s.%s", tag, runtime.GOOS, runtime.GOARCH, archiveExtension())
}

func expectedAssetNames(repo, tag string) []string {
	names := []string{expectedAssetName(tag)}
	if owner, repoName, ok := strings.Cut(repo, "/"); ok && owner != "" && repoName != "" && repoName != "wavelet" {
		suffix := fmt.Sprintf("_%s_%s_%s.%s", tag, runtime.GOOS, runtime.GOARCH, archiveExtension())
		lowerRepo := strings.ToLower(repoName)
		names = append(names, repoName+suffix, lowerRepo+suffix, lowerRepo+"-server"+suffix)
		if strings.EqualFold(repo, "XiaoLong-Taiwan/longshang-openflare") {
			// 此倉庫的 Server 發佈附件沿用固定的 openflare-server 前綴。
			names = append(names, "openflare-server"+suffix)
		}
	}
	return names
}

func selectLatestRelease(repo string, releases []githubRelease, stableOnly bool) (githubRelease, releaseAsset, error) {
	var selected githubRelease
	var selectedAsset releaseAsset
	var selectedVersion githubrelease.Version

	for _, release := range releases {
		version, ok := normalizeVersion(release.TagName)
		if release.Draft || !ok || (stableOnly && (release.Prerelease || version.IsPrerelease())) {
			continue
		}
		expectedNames := expectedAssetNames(repo, release.TagName)
		for _, asset := range release.Assets {
			matched := slices.Contains(expectedNames, asset.Name)
			if !matched || asset.BrowserDownloadURL == "" || asset.State != "uploaded" {
				continue
			}
			if selected.TagName == "" || version.Compare(selectedVersion) > 0 {
				selected = release
				selectedAsset = asset
				selectedVersion = version
			}
		}
	}

	if selected.TagName == "" {
		return githubRelease{}, releaseAsset{}, newBadRequestError(errNoCompatibleRelease)
	}
	return selected, selectedAsset, nil
}

func (m *manager) fetchRelease(ctx context.Context, repo string, stableOnly bool) (githubRelease, releaseAsset, error) {
	ctx, cancel := context.WithTimeout(ctx, releaseTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("%s/repos/%s/releases?per_page=30", githubAPIBaseURL, repo),
		nil,
	)
	if err != nil {
		return githubRelease{}, releaseAsset{}, newInternalError(errReleaseRequestFailed, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "OpenFlare-Updater")
	req.Header.Set("X-Github-Api-Version", "2022-11-28")

	resp, err := m.client.Do(req)
	if err != nil {
		return githubRelease{}, releaseAsset{}, newInternalError(errReleaseRequestFailed, err)
	}
	defer func() {
		// The response body is read-only; close errors cannot affect the parsed result.
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return githubRelease{}, releaseAsset{}, newInternalError(
			errReleaseRequestFailed,
			fmt.Errorf("upstream status HTTP %d", resp.StatusCode),
		)
	}

	var releases []githubRelease
	decoder := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseSize))
	if err := decoder.Decode(&releases); err != nil {
		return githubRelease{}, releaseAsset{}, newInternalError(errReleaseResponseInvalid, err)
	}

	release, asset, err := selectLatestRelease(repo, releases, stableOnly)
	if err != nil {
		return githubRelease{}, releaseAsset{}, err
	}
	assetURL, err := url.Parse(asset.BrowserDownloadURL)
	if err != nil || assetURL.Scheme != "https" || !strings.EqualFold(assetURL.Host, "github.com") ||
		assetURL.User != nil || assetURL.RawQuery != "" || assetURL.ForceQuery || assetURL.Fragment != "" ||
		!strings.EqualFold(assetURL.Path, "/"+repo+"/releases/download/"+release.TagName+"/"+asset.Name) ||
		asset.Size <= 0 || asset.Size > maxArchiveSize {
		return githubRelease{}, releaseAsset{}, newInternalError(errReleaseResponseInvalid, errors.New("invalid release asset metadata"))
	}
	return release, asset, nil
}

func loadRepository(ctx context.Context) (string, error) {
	cfg, err := settings.GetSystemConfigByKey(ctx, model.ConfigKeyUpdateUpstreamRepository)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", newBadRequestError(errInvalidRepository)
		}
		return "", newInternalError(errReleaseRequestFailed, err)
	}
	return parseRepository(cfg.Value)
}

func (m *manager) status(ctx context.Context) (Status, error) {
	m.mu.Lock()
	if m.active != nil {
		status := *m.active
		m.mu.Unlock()
		return status, nil
	}
	m.mu.Unlock()

	status, _, err := m.checkRelease(ctx, false)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil {
		return *m.active, nil
	}
	if err != nil && m.failed != nil {
		// Report the last upgrade failure even if GitHub is temporarily unavailable.
		status = *m.failed
		err = nil
	}
	status.UpgradeInProgress = m.upgrading
	if m.failed != nil {
		status.UpgradeError = m.failed.UpgradeError
	}
	return status, err
}

func (m *manager) checkRelease(ctx context.Context, stableOnly bool) (Status, releaseAsset, error) {
	upstreamRepo, err := loadRepository(ctx)
	if err != nil {
		return Status{}, releaseAsset{}, err
	}
	release, asset, err := m.fetchRelease(ctx, upstreamRepo, stableOnly)
	if err != nil {
		return Status{}, releaseAsset{}, err
	}

	currentVersion, currentValid := normalizeVersion(buildinfo.Version)
	latestVersion, _ := normalizeVersion(release.TagName)
	updateAvailable := currentValid && latestVersion.Compare(currentVersion) > 0

	logger.InfoF(ctx, "[Updater] Check update complete. current: %s, latest: %s, update_available: %t", buildinfo.Version, release.TagName, updateAvailable)

	return Status{
		CurrentVersion:     buildinfo.Version,
		BuildTime:          buildinfo.BuildTime,
		LatestVersion:      release.TagName,
		UpdateAvailable:    updateAvailable,
		CanUpgrade:         updateAvailable && runtime.GOOS != windowsOS,
		Prerelease:         release.Prerelease,
		ReleaseName:        release.Name,
		ReleaseNotes:       release.Body,
		ReleaseURL:         release.HTMLURL,
		PublishedAt:        release.Published.Format(time.RFC3339),
		UpstreamRepository: upstreamRepo,
		AssetName:          asset.Name,
		Platform:           runtime.GOOS + "/" + runtime.GOARCH,
	}, asset, nil
}

func downloadArchive(ctx context.Context, client releaseClient, asset releaseAsset, destination string) error {
	if asset.Size <= 0 || asset.Size > maxArchiveSize {
		return fmt.Errorf("invalid release asset size: %d", asset.Size)
	}
	logger.InfoF(ctx, "[Updater] Downloading release asset: %s", asset.Name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.BrowserDownloadURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create update download request: %w", err)
	}
	req.Header.Set("User-Agent", "OpenFlare-Updater")

	resp, err := client.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			// Redirect URLs may contain temporary GitHub download credentials.
			err = urlErr.Err
		}
		return fmt.Errorf("failed to download update asset: %w", err)
	}
	defer func() {
		// The downloaded body has already been validated by size before use.
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to download update asset: HTTP %d", resp.StatusCode)
	}

	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, archiveFileMode) //nolint:gosec // destination is created inside the verified executable directory.
	if err != nil {
		return fmt.Errorf("failed to create update archive: %w", err)
	}

	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, asset.Size+1))
	if err != nil {
		_ = file.Close()
		return fmt.Errorf("failed to write update archive: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("failed to close update archive: %w", err)
	}
	if written > maxArchiveSize || written != asset.Size {
		return fmt.Errorf("update archive size mismatch: got %d, want %d", written, asset.Size)
	}
	if asset.Digest != "" && !strings.EqualFold(asset.Digest, "sha256:"+hex.EncodeToString(hash.Sum(nil))) {
		return errors.New("update archive SHA-256 digest mismatch")
	}
	logger.InfoF(ctx, "[Updater] Successfully downloaded release asset to %s", destination)
	return nil
}

func safeArchivePath(destination, name string) (string, error) {
	cleanName := filepath.Clean(name)
	if filepath.IsAbs(cleanName) || cleanName == "." || cleanName == ".." || strings.HasPrefix(cleanName, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("archive contains an invalid path: %s", name)
	}
	target := filepath.Join(destination, cleanName)
	relative, err := filepath.Rel(destination, target)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("archive path escapes the destination: %s", name)
	}
	return target, nil
}

func matchBinaryName(name string, candidates []string) bool {
	for _, candidate := range candidates {
		if runtime.GOOS == windowsOS {
			if strings.EqualFold(name, candidate) {
				return true
			}
		} else if name == candidate {
			return true
		}
	}
	return false
}

func getCandidateBinaryNames(executable, repo string) []string {
	names := []string{filepath.Base(executable)}

	addName := func(base string) {
		name := base
		if runtime.GOOS == windowsOS && !strings.HasSuffix(strings.ToLower(name), ".exe") {
			name += ".exe"
		}
		if slices.Contains(names, name) {
			return
		}
		names = append(names, name)
	}

	if _, repoName, ok := strings.Cut(repo, "/"); ok && repoName != "" {
		addName(repoName)
	}
	addName("wavelet")
	addName("openflare-server")

	return names
}

func isLikelyBinary(name string, isDir bool, mode os.FileMode) bool {
	if isDir {
		return false
	}
	base := strings.ToLower(filepath.Base(name))
	for _, excl := range []string{"license", "licence", "copying", "notice", "readme", "changelog"} {
		if strings.HasPrefix(base, excl) {
			return false
		}
	}
	if runtime.GOOS == windowsOS {
		return filepath.Ext(base) == ".exe"
	}
	// On Unix, require either the executable bit set or no file extension.
	return (mode.Perm()&0o111 != 0) || (filepath.Ext(base) == "")
}

func selectBinaryCandidate(binaries, candidates []string) (string, error) {
	if len(binaries) == 1 {
		return binaries[0], nil
	}
	for _, name := range binaries {
		if matchBinaryName(filepath.Base(name), candidates) {
			return name, nil
		}
	}
	return "", newBadRequestError(errNoCompatibleAsset)
}

func writeStagedBinary(destination, targetName string, src io.Reader) (string, error) {
	target, err := safeArchivePath(destination, targetName)
	if err != nil {
		return "", err
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, stagedBinaryMode) //nolint:gosec // target is constrained by safeArchivePath.
	if err != nil {
		return "", err
	}
	written, copyErr := io.Copy(output, io.LimitReader(src, maxArchiveSize+1))
	closeErr := output.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if written > maxArchiveSize {
		return "", errors.New("extracted executable exceeds the size limit")
	}
	return target, nil
}

func findBinaryInTarGz(archivePath string, candidates []string) (string, error) {
	file, err := os.Open(archivePath) //nolint:gosec // archivePath is created by prepareUpgrade in the executable directory.
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()

	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return "", err
	}
	defer func() { _ = gzipReader.Close() }()

	reader := tar.NewReader(gzipReader)
	var binaries []string
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		if header.Typeflag == tar.TypeReg && isLikelyBinary(header.Name, false, header.FileInfo().Mode()) {
			binaries = append(binaries, header.Name)
		}
	}
	return selectBinaryCandidate(binaries, candidates)
}

func extractTarGz(ctx context.Context, archivePath, destination, targetName string, candidates []string) (string, error) {
	binaryPathInArchive, err := findBinaryInTarGz(archivePath, candidates)
	if err != nil {
		return "", err
	}

	logger.InfoF(ctx, "[Updater] Extracting tar.gz archive: %s (extracting: %s)", archivePath, binaryPathInArchive)
	file, err := os.Open(archivePath) //nolint:gosec // archivePath is created by prepareUpgrade in the executable directory.
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()

	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return "", err
	}
	defer func() { _ = gzipReader.Close() }()

	reader := tar.NewReader(gzipReader)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		if header.Typeflag != tar.TypeReg || header.Name != binaryPathInArchive {
			continue
		}
		target, err := writeStagedBinary(destination, targetName, reader)
		if err != nil {
			return "", err
		}
		logger.InfoF(ctx, "[Updater] Successfully extracted binary to %s", target)
		return target, nil
	}
	return "", newBadRequestError(errNoCompatibleAsset)
}

func extractZip(ctx context.Context, archivePath, destination, targetName string, candidates []string) (string, error) {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = reader.Close() }()

	filesByName := make(map[string]*zip.File, len(reader.File))
	var binaries []string
	for _, file := range reader.File {
		if file.Mode().IsRegular() && isLikelyBinary(file.Name, false, file.Mode()) {
			binaries = append(binaries, file.Name)
			filesByName[file.Name] = file
		}
	}

	binaryPathInArchive, err := selectBinaryCandidate(binaries, candidates)
	if err != nil {
		return "", err
	}
	zipFile := filesByName[binaryPathInArchive]
	logger.InfoF(ctx, "[Updater] Extracting zip archive: %s (extracting: %s)", archivePath, binaryPathInArchive)

	input, err := zipFile.Open()
	if err != nil {
		return "", err
	}
	target, writeErr := writeStagedBinary(destination, targetName, input)
	closeErr := input.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	logger.InfoF(ctx, "[Updater] Successfully extracted binary to %s", target)
	return target, nil
}

func (m *manager) tryStartUpgrade() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.upgrading {
		return false
	}
	m.upgrading = true
	return true
}

func (m *manager) finishUpgrade(message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.upgrading = false
	if message != "" && m.active != nil {
		failed := *m.active
		failed.UpgradeInProgress = false
		failed.UpgradeError = message
		m.failed = &failed
	}
	m.active = nil
}

func (m *manager) startUpgrade(ctx context.Context, stableOnly bool) error {
	if runtime.GOOS == windowsOS {
		return newBadRequestError(errAutomaticUpgradeBlocked)
	}
	if _, ok := normalizeVersion(buildinfo.Version); !ok {
		return newBadRequestError(errDevelopmentBuild)
	}
	if !m.tryStartUpgrade() {
		return newConflictError(errUpgradeAlreadyRunning)
	}
	status, asset, err := m.checkRelease(ctx, stableOnly)
	if err != nil || !status.UpdateAvailable {
		m.finishUpgrade("")
		if err != nil {
			return err
		}
		return newBadRequestError(errAlreadyUpToDate)
	}
	status.UpgradeInProgress = true
	m.mu.Lock()
	m.active = &status
	m.failed = nil
	m.mu.Unlock()

	background := ctx
	if !stableOnly {
		background = context.WithoutCancel(ctx)
	}
	util.Go(func() { m.runUpgrade(background, status, asset) })
	return nil
}

func prepareUpgrade(ctx context.Context, client releaseClient, status Status, asset releaseAsset) (string, string, error) {
	logger.InfoF(ctx, "[Updater] Preparing upgrade. current: %s, latest: %s", status.CurrentVersion, status.LatestVersion)

	executable, err := os.Executable()
	if err != nil {
		return "", "", newInternalError(errUpgradePrepareFailed, fmt.Errorf("locate executable: %w", err))
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return "", "", newInternalError(errUpgradePrepareFailed, fmt.Errorf("resolve executable path: %w", err))
	}

	tempDir, err := os.MkdirTemp(filepath.Dir(executable), ".wavelet-update-*")
	if err != nil {
		return "", "", newInternalError(errUpgradePrepareFailed, fmt.Errorf("create update directory: %w", err))
	}

	archivePath := filepath.Join(tempDir, asset.Name)
	if err := downloadArchive(ctx, client, asset, archivePath); err != nil {
		// Cleanup is best effort because the download error is the actionable failure.
		_ = os.RemoveAll(tempDir)
		return "", "", newInternalError(errUpgradePrepareFailed, err)
	}

	stagedBinary, err := extractArchiveBinary(ctx, asset.Name, archivePath, tempDir, filepath.Base(executable), status.UpstreamRepository)
	if err != nil {
		// Cleanup is best effort because the extraction error is the actionable failure.
		_ = os.RemoveAll(tempDir)
		var apiErr *apiError
		if errors.As(err, &apiErr) {
			return "", "", err
		}
		return "", "", newInternalError(errUpgradePrepareFailed, fmt.Errorf("extract update asset: %w", err))
	}

	return executable, stagedBinary, nil
}

func extractArchiveBinary(ctx context.Context, assetName, archivePath, tempDir, targetName, upstreamRepo string) (string, error) {
	candidates := getCandidateBinaryNames(targetName, upstreamRepo)
	if strings.HasSuffix(assetName, ".zip") {
		return extractZip(ctx, archivePath, tempDir, targetName, candidates)
	}
	return extractTarGz(ctx, archivePath, tempDir, targetName, candidates)
}

func (m *manager) runUpgrade(ctx context.Context, status Status, asset releaseAsset) {
	message := errUpgradePrepareFailed
	defer func() { m.finishUpgrade(message) }()
	ctx, cancel := context.WithTimeout(ctx, upgradeTimeout)
	defer cancel()
	executable, stagedBinary, err := prepareUpgrade(ctx, m.client, status, asset)
	if err != nil {
		logger.ErrorF(ctx, "[Updater] %s: %v", message, errors.Join(err, errors.Unwrap(err)))
		return
	}
	// A successful exec does not return, so remove the directory explicitly before exec as well.
	defer func() { _ = os.RemoveAll(filepath.Dir(stagedBinary)) }()
	// Leave time for the acknowledgement to reach the client before replacing the process.
	timer := time.NewTimer(restartDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		logger.ErrorF(ctx, "[Updater] %s: %v", message, ctx.Err())
		return
	case <-timer.C:
	}
	message = errUpgradeRestartFailed
	if err := replaceAndRestart(ctx, executable, stagedBinary); err != nil {
		logger.ErrorF(ctx, "[Updater] %s: %v", message, err)
	}
}

// RunAutoUpdates checks for stable releases until the API service starts shutting down.
func RunAutoUpdates(ctx context.Context) {
	if runtime.GOOS == windowsOS {
		return
	}
	if _, ok := normalizeVersion(buildinfo.Version); !ok {
		return
	}
	ticker := time.NewTicker(autoCheckInterval)
	defer ticker.Stop()
	defaultManager.runAutoUpdates(ctx, ticker.C)
}

func (m *manager) runAutoUpdates(ctx context.Context, ticks <-chan time.Time) {
	for ctx.Err() == nil {
		if err := m.startUpgrade(ctx, true); err != nil {
			if err.Error() != errAlreadyUpToDate && err.Error() != errUpgradeAlreadyRunning && ctx.Err() == nil {
				logger.ErrorF(ctx, "[Updater] automatic check failed: %v", errors.Join(err, errors.Unwrap(err)))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}
	}
}
