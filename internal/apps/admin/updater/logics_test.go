// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	db "github.com/Rain-kl/OpenFlare/internal/infra/persistence"
	"github.com/Rain-kl/OpenFlare/internal/infra/settings"
	"github.com/Rain-kl/OpenFlare/internal/infra/sqlite"
	"github.com/Rain-kl/OpenFlare/internal/model"
	"github.com/Rain-kl/OpenFlare/internal/platform/buildinfo"
	"github.com/Rain-kl/OpenFlare/internal/shared/response"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) Do(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestParseRepository(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "short form", input: "Rain-kl/OpenFlare", want: "Rain-kl/OpenFlare"},
		{name: "GitHub URL", input: "https://github.com/Rain-kl/OpenFlare.git", want: "Rain-kl/OpenFlare"},
		{name: "unsupported host", input: "https://example.com/Rain-kl/OpenFlare", wantErr: true},
		{name: "missing owner", input: "OpenFlare", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRepository(tt.input)
			if gotErr := err != nil; gotErr != tt.wantErr {
				t.Errorf("parseRepository(%q) error = %v, want error presence = %t", tt.input, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("parseRepository(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestSelectLatestRelease(t *testing.T) {
	assetNameV1 := expectedAssetName("v1.0.0")
	assetNameV2 := expectedAssetName("v2.0.0")
	releases := []githubRelease{
		{
			TagName:   "v1.0.0",
			Published: time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC),
			Assets: []releaseAsset{{
				Name:               assetNameV1,
				BrowserDownloadURL: "https://example.com/v1",
				State:              "uploaded",
			}},
		},
		{
			TagName:   "v2.0.0",
			Published: time.Date(2026, time.June, 2, 0, 0, 0, 0, time.UTC),
			Assets: []releaseAsset{{
				Name:               assetNameV2,
				BrowserDownloadURL: "https://example.com/v2",
				State:              "uploaded",
			}},
		},
		{
			TagName: "v3.0.0",
			Assets: []releaseAsset{{
				Name:               "wavelet_v3.0.0_other_platform.tar.gz",
				BrowserDownloadURL: "https://example.com/v3",
				State:              "uploaded",
			}},
		},
	}

	release, asset, err := selectLatestRelease("Rain-kl/OpenFlare", releases, false)
	if err != nil {
		t.Fatalf("selectLatestRelease() error = %v", err)
	}
	if release.TagName != "v2.0.0" {
		t.Errorf("selectLatestRelease() tag = %q, want %q", release.TagName, "v2.0.0")
	}
	if asset.Name != assetNameV2 {
		t.Errorf("selectLatestRelease() asset = %q, want %q", asset.Name, assetNameV2)
	}
}

func TestSelectLatestReleaseWithCustomRepo(t *testing.T) {
	extension := archiveExtension()
	releases := []githubRelease{
		{
			TagName:   "v1.0.0",
			Published: time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC),
			Assets: []releaseAsset{{
				Name:               "wavelet_v1.0.0_" + runtime.GOOS + "_" + runtime.GOARCH + "." + extension,
				BrowserDownloadURL: "https://example.com/v1",
				State:              "uploaded",
			}},
		},
		{
			TagName:   "v2.0.0",
			Published: time.Date(2026, time.June, 2, 0, 0, 0, 0, time.UTC),
			Assets: []releaseAsset{{
				Name:               "PixezSync_v2.0.0_" + runtime.GOOS + "_" + runtime.GOARCH + "." + extension,
				BrowserDownloadURL: "https://example.com/v2",
				State:              "uploaded",
			}},
		},
	}

	release, asset, err := selectLatestRelease("Rain-kl/PixezSync", releases, false)
	if err != nil {
		t.Fatalf("selectLatestRelease() error = %v", err)
	}
	if release.TagName != "v2.0.0" {
		t.Errorf("selectLatestRelease() tag = %q, want %q", release.TagName, "v2.0.0")
	}
	expectedName := "PixezSync_v2.0.0_" + runtime.GOOS + "_" + runtime.GOARCH + "." + extension
	if asset.Name != expectedName {
		t.Errorf("selectLatestRelease() asset = %q, want %q", asset.Name, expectedName)
	}
}

func TestExtractTarGzAndZip(t *testing.T) {
	dir := t.TempDir()
	binaryPayload := []byte("#!/bin/sh\necho ok\n")

	tarPath := filepath.Join(dir, "release.tar.gz")
	createTestTarGz(t, tarPath, map[string]struct {
		body []byte
		mode int64
	}{
		"README.md":        {body: []byte("docs"), mode: 0o644},
		"bin/openflare":    {body: binaryPayload, mode: 0o755},
		"bin/helper-tools": {body: []byte("helper"), mode: 0o755},
	})
	stagedTar, err := extractTarGz(context.Background(), tarPath, dir, "openflare-staged", []string{"openflare"})
	if err != nil {
		t.Fatalf("extractTarGz() error = %v", err)
	}
	got, err := os.ReadFile(stagedTar) //nolint:gosec // test temp dir path
	if err != nil || !bytes.Equal(got, binaryPayload) {
		t.Fatalf("extracted tar binary = %q (err=%v), want %q", got, err, binaryPayload)
	}

	zipPath := filepath.Join(dir, "release.zip")
	createTestZip(t, zipPath, map[string]struct {
		body []byte
		mode os.FileMode
	}{
		"LICENSE":     {body: []byte("apache"), mode: 0o644},
		"bin/wavelet": {body: binaryPayload, mode: 0o755},
	})
	stagedZip, err := extractZip(context.Background(), zipPath, dir, "wavelet-staged", []string{"wavelet"})
	if err != nil {
		t.Fatalf("extractZip() error = %v", err)
	}
	gotZip, err := os.ReadFile(stagedZip) //nolint:gosec // test temp dir path
	if err != nil || !bytes.Equal(gotZip, binaryPayload) {
		t.Fatalf("extracted zip binary = %q (err=%v), want %q", gotZip, err, binaryPayload)
	}
}

func TestExtractForkServerWithBundledNetIntel(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("Unix release archive")
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "release.tar.gz")
	createTestTarGz(t, archive, map[string]struct {
		body []byte
		mode int64
	}{
		"openflare-server_v4.2.2.3_linux_amd64/openflare-server":  {[]byte("server executable"), 0o755},
		"openflare-server_v4.2.2.3_linux_amd64/data/netintel/ASN": {[]byte("bundled data"), 0o644},
	})
	staged, err := extractArchiveBinary(context.Background(), "release.tar.gz", archive, dir, "wavelet", "XiaoLong-Taiwan/longshang-openflare")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(staged)
	if err != nil || string(got) != "server executable" {
		t.Fatalf("staged executable = %q, error = %v", got, err)
	}
}

func TestSafeArchivePathRejectsTraversal(t *testing.T) {
	dst := t.TempDir()
	for _, bad := range []string{"../escape", "/etc/passwd", ".", ".."} {
		if _, err := safeArchivePath(dst, bad); err == nil {
			t.Errorf("safeArchivePath(%q, %q) expected error", dst, bad)
		}
	}
}

func TestPrepareUpgradeConcurrencyConflict(t *testing.T) {
	setupUpdaterDB(t, "Rain-kl/OpenFlare")
	origVersion := buildinfo.Version
	origManager := defaultManager
	t.Cleanup(func() {
		buildinfo.Version = origVersion
		defaultManager = origManager
	})
	buildinfo.Version = "v1.0.0"

	started := make(chan struct{})
	releaseRequest := make(chan struct{})
	mgr := &manager{
		client: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			close(started)
			<-releaseRequest
			return nil, errors.New("upstream unreachable")
		}),
	}

	firstDone := make(chan error, 1)
	go func() {
		err := mgr.startUpgrade(context.Background(), false)
		firstDone <- err
	}()

	<-started
	secondErr := mgr.startUpgrade(context.Background(), false)
	var apiErr *apiError
	if !errors.As(secondErr, &apiErr) || apiErr.status != http.StatusConflict {
		close(releaseRequest)
		t.Fatalf("concurrent prepareUpgrade err = %v, want 409 Conflict", secondErr)
	}

	close(releaseRequest)
	firstErr := <-firstDone
	if firstErr == nil {
		t.Fatal("expected first prepareUpgrade failure")
	}

	// Lock must be released after failed preparation.
	mgr.mu.Lock()
	upgrading := mgr.upgrading
	mgr.mu.Unlock()
	if upgrading {
		t.Fatal("upgrading flag remained true after failed prepareUpgrade")
	}
}

func TestUpdateHandlersStatusMappingAndErrorSanitization(t *testing.T) {
	setupUpdaterDB(t, "Rain-kl/OpenFlare")
	origVersion := buildinfo.Version
	origManager := defaultManager
	t.Cleanup(func() {
		buildinfo.Version = origVersion
		defaultManager = origManager
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(response.ErrorHandlerMiddleware())
	r.GET("/api/v1/admin/update", GetUpdateStatus)
	r.POST("/api/v1/admin/update/apply", ApplyUpdate)

	// Always inject mock transport so tests never hit live GitHub.
	defaultManager = &manager{
		client: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       io.NopCloser(strings.NewReader("internal-upstream-body")),
			}, nil
		}),
	}

	// Invalid upstream repository configuration maps to 400 (must go via repository helper so cache invalidates).
	if err := settings.SaveOrUpdateSystemConfig(context.Background(), model.ConfigKeyUpdateUpstreamRepository, "bad-repo"); err != nil {
		t.Fatalf("update repo config: %v", err)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/update", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid repo status = %d, want 400; body=%s", w.Code, w.Body.String())
	}

	// Valid repo + upstream HTTP failure returns 500 without leaking raw transport details.
	const forkRepo = "XiaoLong-Taiwan/longshang-openflare"
	if err := settings.SaveOrUpdateSystemConfig(context.Background(), model.ConfigKeyUpdateUpstreamRepository, forkRepo); err != nil {
		t.Fatalf("restore repo config: %v", err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/update", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("upstream 502 status = %d, want 500; body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "internal-upstream-body") {
		t.Fatalf("error body leaked upstream response: %s", w.Body.String())
	}

	// 第四段以數值比較，回應及附件名稱保留原始 tag。
	buildinfo.Version = "v2.0.0.9"
	const tag = "v2.0.0.10"
	assetName := "openflare-server_" + tag + "_" + runtime.GOOS + "_" + runtime.GOARCH + "." + archiveExtension()
	payload, _ := json.Marshal([]githubRelease{{
		TagName:   tag,
		Name:      "Release " + tag,
		Published: time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC),
		Assets: []releaseAsset{{
			Name:               assetName,
			BrowserDownloadURL: "https://github.com/" + forkRepo + "/releases/download/" + tag + "/" + assetName,
			Size:               128,
			State:              "uploaded",
		}},
	}})
	defaultManager = &manager{
		client: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if want := "https://api.github.com/repos/" + forkRepo + "/releases?per_page=30"; req.URL.String() != want {
				t.Errorf("release request URL = %q, want %q", req.URL.String(), want)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(payload)),
			}, nil
		}),
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/update", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("valid status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	var statusResp struct {
		Data Status `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("decode update status: %v", err)
	}
	if !statusResp.Data.UpdateAvailable || statusResp.Data.LatestVersion != tag {
		t.Fatalf("unexpected status data: %+v", statusResp.Data)
	}
	if statusResp.Data.AssetName != assetName || statusResp.Data.UpstreamRepository != forkRepo {
		t.Fatalf("unexpected upstream repository or asset: %+v", statusResp.Data)
	}

	// Development build on ApplyUpdate rejects with 400.
	buildinfo.Version = "dev"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/admin/update/apply", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("dev apply status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
}

func TestApplyUpdateContinuesAfterRequestCancellation(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("Unix in-place upgrade")
	}
	const repo = "XiaoLong-Taiwan/longshang-openflare"
	const tag = "v4.2.2.3"
	setupUpdaterDB(t, repo)
	originalVersion, originalManager := buildinfo.Version, defaultManager
	t.Cleanup(func() { buildinfo.Version, defaultManager = originalVersion, originalManager })
	buildinfo.Version = "v4.2.2.2"
	assetName := "openflare-server_" + tag + "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	payload, err := json.Marshal([]githubRelease{{TagName: tag, Assets: []releaseAsset{{
		Name: assetName, BrowserDownloadURL: "https://github.com/" + repo + "/releases/download/" + tag + "/" + assetName,
		State: "uploaded", Size: 128,
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	requestCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	downloadContext := make(chan error, 1)
	defaultManager = &manager{client: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "api.github.com" {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload))}, nil
		}
		// Wait until the client has received the acknowledgement and disconnected.
		<-requestCtx.Done()
		downloadContext <- req.Context().Err()
		return nil, errors.New("private transport error")
	})}
	r := gin.New()
	r.Use(response.ErrorHandlerMiddleware())
	r.POST("/apply", ApplyUpdate)
	r.GET("/status", GetUpdateStatus)
	post := func(ctx context.Context) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/apply", nil).WithContext(ctx))
		return w
	}
	accepted := make(chan *httptest.ResponseRecorder, 1)
	go func() { accepted <- post(requestCtx) }()
	select {
	case w := <-accepted:
		if w.Code != http.StatusOK {
			t.Fatalf("apply response = %d: %s", w.Code, w.Body)
		}
	case <-time.After(time.Second):
		cancel()
		<-accepted
		t.Fatal("apply blocked on the download")
	}
	if w := post(context.Background()); w.Code != http.StatusConflict {
		t.Fatalf("second apply = %d, want 409", w.Code)
	}
	cancel()
	select {
	case err := <-downloadContext:
		if err != nil {
			t.Fatalf("download inherited request cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("background download did not run")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/status", nil))
		if strings.Contains(w.Body.String(), `"upgrade_error":"failed to prepare application update"`) &&
			strings.Contains(w.Body.String(), `"upgrade_in_progress":false`) && !strings.Contains(w.Body.String(), "private transport error") {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("status did not expose the sanitized background failure")
}

func TestAutoUpdaterChecksImmediatelyAndOnTick(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("Unix in-place upgrade")
	}
	const repo = "XiaoLong-Taiwan/longshang-openflare"
	setupUpdaterDB(t, repo)
	originalVersion := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = originalVersion })
	buildinfo.Version = "v4.2.2.2"
	const stable = "v4.2.2.3"
	assetFor := func(tag string) releaseAsset {
		name := "openflare-server_" + tag + "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
		return releaseAsset{Name: name, BrowserDownloadURL: "https://github.com/" + repo + "/releases/download/" + tag + "/" + name, State: "uploaded", Size: 128}
	}
	const preview = "v4.2.2.4-rc.1"
	checks := make(chan struct{}, 2)
	download := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	ticks := make(chan time.Time)
	checked := 0
	mgr := &manager{client: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "api.github.com" {
			checked++
			checks <- struct{}{}
			tag := "v4.2.2.2"
			if checked == 2 {
				tag = stable
			}
			payload, err := json.Marshal([]githubRelease{
				{TagName: preview, Assets: []releaseAsset{assetFor(preview)}},
				{TagName: tag, Assets: []releaseAsset{assetFor(tag)}},
			})
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload))}, nil
		}
		download <- req.URL.String()
		return nil, errors.New("fixture stops before installing")
	})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		mgr.runAutoUpdates(ctx, ticks)
	}()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-checks:
	case <-time.After(3 * time.Second):
		t.Fatal("no initial release check")
	}
	select {
	case ticks <- time.Time{}:
	case <-time.After(3 * time.Second):
		t.Fatal("updater did not wait for the next tick")
	}
	select {
	case got := <-download:
		if want := assetFor(stable).BrowserDownloadURL; got != want {
			t.Fatalf("automatic download URL = %s, want %s", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("scheduled check did not download the newer stable release")
	}
}

func TestReplaceAndRestartRestoresOriginalOnExecFailure(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("Unix in-place upgrade")
	}
	dir := t.TempDir()
	executable := filepath.Join(dir, "server")
	original := []byte("original server")
	if err := os.WriteFile(executable, original, 0o700); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(t.TempDir(), "server")
	if err := os.WriteFile(staged, []byte("not an executable format"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := replaceAndRestart(context.Background(), executable, staged); err == nil {
		t.Fatal("expected exec to fail")
	}
	got, err := os.ReadFile(executable)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("installed executable = %q, error = %v, want original", got, err)
	}
}

func TestDownloadArchiveRejectsSameSizeDigestMismatch(t *testing.T) {
	asset := releaseAsset{Size: 3, BrowserDownloadURL: "https://github.com/owner/repo/releases/download/v1.0.0/server.tar.gz",
		Digest: "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"} // SHA-256 of abc.
	client := roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("xyz"))}, nil
	})
	err := downloadArchive(context.Background(), client, asset, filepath.Join(t.TempDir(), "server.tar.gz"))
	if err == nil || !strings.Contains(err.Error(), "SHA-256 digest mismatch") {
		t.Fatalf("downloadArchive returned %v; want digest mismatch", err)
	}
}

func setupUpdaterDB(t *testing.T, repo string) {
	t.Helper()
	gormDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gormDB.AutoMigrate(&model.SystemConfig{}); err != nil {
		t.Fatalf("migrate system_config: %v", err)
	}
	db.SetDB(gormDB)
	t.Cleanup(func() { db.SetDB(nil) })
	if err := settings.SaveOrUpdateSystemConfig(context.Background(), model.ConfigKeyUpdateUpstreamRepository, repo); err != nil {
		t.Fatalf("seed upstream repo: %v", err)
	}
}

func createTestTarGz(t *testing.T, archivePath string, entries map[string]struct {
	body []byte
	mode int64
}) {
	t.Helper()
	f, err := os.Create(archivePath) //nolint:gosec // test temp dir path
	if err != nil {
		t.Fatalf("create tar.gz: %v", err)
	}
	defer func() { _ = f.Close() }()

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, entry := range entries {
		hdr := &tar.Header{
			Name:     name,
			Mode:     entry.mode,
			Size:     int64(len(entry.body)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if _, err := tw.Write(entry.body); err != nil {
			t.Fatalf("write tar body: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
}

func createTestZip(t *testing.T, archivePath string, entries map[string]struct {
	body []byte
	mode os.FileMode
}) {
	t.Helper()
	f, err := os.Create(archivePath) //nolint:gosec // test temp dir path
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	defer func() { _ = f.Close() }()

	zw := zip.NewWriter(f)
	for name, entry := range entries {
		hdr := &zip.FileHeader{
			Name:   name,
			Method: zip.Deflate,
		}
		hdr.SetMode(entry.mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create zip entry: %v", err)
		}
		if _, err := w.Write(entry.body); err != nil {
			t.Fatalf("write zip body: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
}
