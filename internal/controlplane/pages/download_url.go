// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package pages

import (
	"context"
	"errors"
	"strings"
)

// downloadPagesPackageFromURL adapts the deprecated one-shot import to the shared downloader.
func downloadPagesPackageFromURL(ctx context.Context, input UploadFromURLInput, maxPackageBytes int64) (*SourceCandidate, error) {
	if strings.TrimSpace(input.URL) == "" {
		return nil, newValidationError(errPagesPackageURLRequired)
	}
	candidate, err := FetchRemoteSource(ctx, RemoteSourceRequest{
		URL:             input.URL,
		NetworkPolicy:   input.RemoteNetworkPolicy,
		AllowInsecure:   input.AllowInsecure,
		MaxPackageBytes: maxPackageBytes,
	})
	if errors.Is(err, errRemoteSourceURLInvalid) {
		return nil, newValidationError(errPagesPackageURLInvalid)
	}
	return candidate, err
}
