//go:build embed_frontend

// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package root

import (
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/Rain-kl/OpenFlare/internal/infra/config"
	"github.com/Rain-kl/OpenFlare/internal/shared/response"
	"github.com/gin-gonic/gin"
)

//go:embed all:dist
var frontendFS embed.FS

const frontendRepresentationsFile = "asset-representations.json"

type frontendRepresentation struct {
	Identity string `json:"identity"`
	Brotli   string `json:"br"`
	Gzip     string `json:"gzip"`
}

func frontendEncoding(header string, variants frontendRepresentation) (encoding, suffix, etag string) {
	quality := make(map[string]float64, 4)
	for member := range strings.SplitSeq(header, ",") {
		name, params, _ := strings.Cut(strings.ToLower(member), ";")
		q := 1.0
		for param := range strings.SplitSeq(params, ";") {
			key, value, found := strings.Cut(strings.TrimSpace(param), "=")
			if found && key == "q" {
				parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if err != nil || !(0 <= parsed && parsed <= 1) {
					parsed = 0
				}
				q = parsed
			}
		}
		quality[strings.TrimSpace(name)] = q
	}
	best := quality["identity"]
	etag = variants.Identity
	for _, offer := range [...]struct{ encoding, suffix, tag string }{
		{"br", ".br", variants.Brotli},
		{"gzip", ".gz", variants.Gzip},
	} {
		q, specified := quality[offer.encoding]
		if !specified {
			q = quality["*"]
		}
		if offer.tag != "" && q > 0 && (q > best || (q == best && encoding == "")) {
			encoding, suffix, etag, best = offer.encoding, offer.suffix, offer.tag, q
		}
	}
	return encoding, suffix, etag
}

func serveFileDirect(c *gin.Context, subFS fs.FS, filePath string, variants frontendRepresentation) bool {
	var encoding, suffix string
	etag := variants.Identity
	if variants.Brotli != "" || variants.Gzip != "" {
		if c.GetHeader("Range") == "" {
			encoding, suffix, etag = frontendEncoding(c.GetHeader("Accept-Encoding"), variants)
		}
	}
	file, err := subFS.Open(filePath + suffix)
	if err != nil {
		return false
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil || stat.IsDir() {
		return false
	}
	seeker, ok := file.(io.ReadSeeker)
	if !ok {
		return false
	}

	if strings.HasPrefix(filePath, "_next/static/") {
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		c.Header("Cache-Control", "no-cache")
	}
	if variants.Brotli != "" || variants.Gzip != "" {
		c.Writer.Header().Add("Vary", "Accept-Encoding")
	}
	if etag != "" {
		c.Header("ETag", etag)
	}
	if encoding != "" {
		c.Header("Content-Encoding", encoding)
		if contentType := mime.TypeByExtension(path.Ext(filePath)); contentType != "" {
			c.Header("Content-Type", contentType)
		}
	}

	http.ServeContent(c.Writer, c.Request, filePath, stat.ModTime(), seeker)
	return true
}

func isBackendPath(path string) bool {
	if strings.HasPrefix(path, "/f/") {
		return true
	}
	apiPrefix := strings.TrimRight(config.Config.App.APIPrefix, "/")
	if apiPrefix == "" {
		return strings.HasPrefix(path, "/api/")
	}
	return path == apiPrefix || strings.HasPrefix(path, apiPrefix+"/")
}

func init() {
	RegisterFrontend = func(r *gin.Engine) {
		subFS, err := fs.Sub(frontendFS, "dist")
		if err != nil {
			panic(err)
		}

		representations := make(map[string]frontendRepresentation)
		if raw, err := fs.ReadFile(subFS, frontendRepresentationsFile); err == nil {
			if err := json.Unmarshal(raw, &representations); err != nil {
				panic(err)
			}
		}
		serve := func(c *gin.Context, filePath string) bool {
			return serveFileDirect(c, subFS, filePath, representations[filePath])
		}

		r.NoRoute(func(c *gin.Context) {
			path := c.Request.URL.Path

			// API 接口路由或文件服务路由 -> 直接返回，由 Gin 处理标准 404
			if isBackendPath(path) {
				return
			}

			// 只处理 GET 和 HEAD 请求
			if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
				response.AbortWithError(c, http.StatusMethodNotAllowed, "Method not allowed")
				return
			}

			// 移除开头的斜杠以在嵌入文件系统中查找
			cleanPath := strings.TrimPrefix(path, "/")

			// 1. 根路径 -> 直接输出 index.html
			if cleanPath == "" {
				if serve(c, "index.html") {
					return
				}
			}

			if cleanPath == frontendRepresentationsFile || strings.HasSuffix(cleanPath, ".br") || strings.HasSuffix(cleanPath, ".gz") {
				c.Status(http.StatusNotFound)
				return
			}

			// 2. 精确匹配（如果对应的文件存在，直接输出）
			if serve(c, cleanPath) {
				return
			}

			if strings.HasPrefix(cleanPath, "_next/") {
				c.Status(http.StatusNotFound)
				return
			}

			// 3. 目录同名 .html 及 Next.js Clean URLs 兜底逻辑
			if cleanPath != "" && serve(c, cleanPath+".html") {
				return
			}
			if !strings.Contains(cleanPath, ".") {
				if serve(c, cleanPath+"/index.html") {
					return
				}
			}

			// 4. Next.js static export dynamic route fallback. Runtime IDs cannot be
			// enumerated at build time, so serve the generated route shell instead of
			// falling back to the dashboard index.html.
			if fallbackPath, ok := resolveNextExportDynamicFallback(subFS, cleanPath); ok {
				if serve(c, fallbackPath) {
					return
				}
			}

			// 5. 单页应用（SPA）前端路由兜底：返回 index.html
			if serve(c, "index.html") {
				return
			}
		})
	}
}
