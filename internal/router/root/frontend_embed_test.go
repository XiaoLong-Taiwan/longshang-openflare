//go:build embed_frontend

// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package root

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestFrontendRepresentationsAndRevalidation(t *testing.T) {
	const asset = "_next/static/chunks/example.js"
	files := fstest.MapFS{
		asset:         {Data: []byte("identity")},
		asset + ".br": {Data: []byte("brotli")},
		asset + ".gz": {Data: []byte("gzip")},
	}
	router := gin.New()
	variants := frontendRepresentation{Identity: `"plain"`, Brotli: `"br"`, Gzip: `"gzip"`}
	router.GET("/asset", func(c *gin.Context) {
		require.True(t, serveFileDirect(c, files, asset, variants))
	})

	get := func(acceptEncoding, etag, byteRange string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/asset", nil)
		req.Header.Set("Accept-Encoding", acceptEncoding)
		req.Header.Set("If-None-Match", etag)
		req.Header.Set("Range", byteRange)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	brotli := get("gzip, br", "", "")
	require.Equal(t, "br", brotli.Header().Get("Content-Encoding"))
	require.Equal(t, "brotli", brotli.Body.String())
	require.Equal(t, "public, max-age=31536000, immutable", brotli.Header().Get("Cache-Control"))
	require.Equal(t, "Accept-Encoding", brotli.Header().Get("Vary"))
	require.Contains(t, brotli.Header().Get("Content-Type"), "javascript")
	require.Equal(t, http.StatusNotModified, get("br", brotli.Header().Get("ETag"), "").Code)
	require.Equal(t, "gzip", get("br;q=0, gzip", `"br"`, "").Body.String())
	partial := get("br", "", "bytes=0-2")
	require.Equal(t, http.StatusPartialContent, partial.Code)
	require.Equal(t, "ide", partial.Body.String())
}
