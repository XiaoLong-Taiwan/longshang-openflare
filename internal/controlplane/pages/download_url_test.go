// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package pages

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDownloadPagesPackageFromURLValidation(t *testing.T) {
	for _, test := range []struct {
		url, policy, message string
	}{
		{message: errPagesPackageURLRequired},
		{url: "ftp://artifact.example/site.zip", message: errPagesPackageURLInvalid},
		{url: "https://artifact.example/site.zip", policy: "invalid", message: errPagesSourceNetworkPolicy},
	} {
		candidate, err := downloadPagesPackageFromURL(t.Context(), UploadFromURLInput{
			URL:                 test.url,
			RemoteNetworkPolicy: test.policy,
		}, 1024)
		require.Nil(t, candidate)
		require.EqualError(t, err, test.message)
	}
}

func TestDownloadPagesPackageFromURLTrustedInternalKeepsTLSVerification(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	packageBytes := makeRemoteSourceZIP(t)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, remoteSourceUserAgent, r.UserAgent())
		_, _ = w.Write(packageBytes)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)

	input := UploadFromURLInput{URL: server.URL + "/pkg.zip", RemoteNetworkPolicy: RemoteNetworkPolicyTrustedInternal}
	candidate, err := downloadPagesPackageFromURL(t.Context(), input, 1024)
	require.ErrorIs(t, err, errRemoteProviderDownloadFailed)
	require.Nil(t, candidate)

	input.AllowInsecure = true
	candidate, err = downloadPagesPackageFromURL(t.Context(), input, 1024)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, candidate.Cleanup()) })
	assert.Equal(t, "pkg.zip", candidate.SafeLabel)
	assert.EqualValues(t, len(packageBytes), candidate.PackageSize)
}

func TestUploadDeploymentFromURLTrustedInternal(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Cleanup(setupPagesTestDB(t))
	_, disableStorage := setupPagesStorageMock(t)
	defer disableStorage()
	ctx := t.Context()

	server := newPagesArchiveServer(t, http.StatusOK, makeRemoteSourceZIP(t), nil)
	project, err := CreateProject(ctx, Input{Name: "URL Site", Slug: "url-site", Enabled: true})
	require.NoError(t, err)

	input := UploadFromURLInput{URL: server.URL + "/from-url.zip"}
	deployment, err := UploadDeploymentFromURL(ctx, project.ID, input, "root")
	require.ErrorIs(t, err, errRemoteSourcePublicTarget)
	require.Nil(t, deployment)

	input.RemoteNetworkPolicy = RemoteNetworkPolicyTrustedInternal
	deployment, err = UploadDeploymentFromURL(ctx, project.ID, input, "root")
	require.NoError(t, err)
	assert.NotZero(t, deployment.ID)
	assert.Equal(t, 1, deployment.FileCount)
}
