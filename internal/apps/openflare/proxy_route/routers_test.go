// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package proxy_route

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	db "github.com/Rain-kl/OpenFlare/internal/infra/persistence"
	"github.com/Rain-kl/OpenFlare/internal/openflare/edgeconfig"
	"github.com/Rain-kl/OpenFlare/internal/shared/response"
	"github.com/Rain-kl/OpenFlare/internal/testhelper/testdb/fixtures"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupProxyRouteRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(response.ErrorHandlerMiddleware())
	router.GET("/d/proxy-routes", GetProxyRoutes)
	router.GET("/d/proxy-routes/:id", GetProxyRouteHandler)
	router.POST("/d/proxy-routes", CreateProxyRouteHandler)
	router.POST("/d/proxy-routes/:id/update", UpdateProxyRouteHandler)
	router.POST("/d/proxy-routes/:id/delete", DeleteProxyRouteHandler)
	return router
}

func doProxyRouteJSON(t *testing.T, router *gin.Engine, method, target string, payload any) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var body *bytes.Reader
	if payload == nil {
		body = bytes.NewReader(nil)
	} else {
		raw, err := json.Marshal(payload)
		require.NoError(t, err)
		body = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var envelope struct {
		ErrorMsg string `json:"error_msg"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	return rec, envelope.ErrorMsg
}

func TestProxyRouteOriginTimeoutValidation(t *testing.T) {
	router := setupProxyRouteRouter()
	for _, tc := range []struct{ name, raw, message string }{
		{"not an object", `[]`, errProxyRouteOriginTimeoutFormat},
		{"string", `{"connect_seconds":"private-value"}`, errProxyRouteOriginTimeoutFormat},
		{"fraction", `{"total_connect_seconds":1.5}`, errProxyRouteOriginTimeoutFormat},
		{"zero", `{"connect_seconds":0}`, errProxyRouteOriginTimeoutRange},
		{"negative", `{"read_seconds":-1}`, errProxyRouteOriginTimeoutRange},
		{"write above max", `{"write_seconds":86401}`, errProxyRouteOriginTimeoutRange},
		{"idle above max", `{"idle_seconds":86401}`, errProxyRouteOriginTimeoutRange},
		{"total above max", `{"total_connect_seconds":86401}`, errProxyRouteOriginTimeoutRange},
		{"total below connect", `{"connect_seconds":10,"total_connect_seconds":9}`, errProxyRouteOriginTimeoutOrder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, msg := doProxyRouteJSON(t, router, http.MethodPost, "/d/proxy-routes", map[string]any{"origin_timeouts": json.RawMessage(tc.raw)})
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Equal(t, tc.message, msg)
			assert.NotContains(t, rec.Body.String(), "private-value")
		})
	}
}

func TestProxyRouteOriginTimeoutCRUD(t *testing.T) {
	t.Cleanup(setupProxyRouteTestDB(t))
	router := setupProxyRouteRouter()
	domain := createZoneDomain(t, context.Background(), "timeouts.example.com", nil)
	body := map[string]any{
		"site_name": "timeouts", "zone_domain_ids": []uint{domain.ID}, "origin_url": "http://origin.example.com:8080",
	}
	request := func(method, path, want string, payload any) uint {
		t.Helper()
		rec, msg := doProxyRouteJSON(t, router, method, path, payload)
		require.Equal(t, http.StatusOK, rec.Code, msg)
		var envelope struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
		assert.NotContains(t, envelope.Data, "origin_timeouts_json")
		assert.NotContains(t, rec.Body.String(), "unknown-private-value")
		if want == "" {
			assert.NotContains(t, envelope.Data, "origin_timeouts")
		} else {
			assert.JSONEq(t, want, string(envelope.Data["origin_timeouts"]))
		}
		var id uint
		require.NoError(t, json.Unmarshal(envelope.Data["id"], &id))
		return id
	}
	const base = "/d/proxy-routes"
	id := request(http.MethodPost, base, "", body)
	path := base + "/" + strconv.FormatUint(uint64(id), 10)
	request(http.MethodGet, path, "", nil)
	const first = `{"connect_seconds":1,"total_connect_seconds":1,"write_seconds":86400}`
	body["origin_timeouts"] = json.RawMessage(`{"connect_seconds":1,"total_connect_seconds":1,"read_seconds":null,"write_seconds":86400,"unknown":"unknown-private-value"}`)
	request(http.MethodPost, path+"/update", first, body)
	delete(body, "origin_timeouts")
	request(http.MethodPost, path+"/update", first, body)
	body["origin_timeouts"] = nil
	request(http.MethodPost, path+"/update", first, body)
	body["origin_timeouts"] = json.RawMessage(`{"idle_seconds":20}`)
	request(http.MethodPost, path+"/update", `{"idle_seconds":20}`, body)
	request(http.MethodGet, path, `{"idle_seconds":20}`, nil)
	body["origin_timeouts"] = json.RawMessage(`{}`)
	request(http.MethodPost, path+"/update", "", body)
	request(http.MethodGet, path, "", nil)
	second := createZoneDomain(t, context.Background(), "create-timeouts.example.com", nil)
	body["site_name"] = "create-timeouts"
	body["zone_domain_ids"] = []uint{second.ID}
	body["origin_timeouts"] = json.RawMessage(`{"total_connect_seconds":1}`)
	id = request(http.MethodPost, base, `{"total_connect_seconds":1}`, body)
	request(http.MethodGet, base+"/"+strconv.FormatUint(uint64(id), 10), `{"total_connect_seconds":1}`, nil)
}

func TestTunnelRevisionFollowsProxyRouteMutations(t *testing.T) {
	cleanup := setupProxyRouteTestDB(t)
	defer cleanup()
	ctx := context.Background()
	require.NoError(t, db.DB(ctx).AutoMigrate(&fixtures.Tunnel{}))

	domain := createZoneDomain(t, ctx, "tunnel.example.com", nil)
	tunnelA := &fixtures.Tunnel{TunnelID: "tun-a", Name: "tunnel-a", Enabled: true}
	tunnelB := &fixtures.Tunnel{TunnelID: "tun-b", Name: "tunnel-b", Enabled: true}
	require.NoError(t, db.DB(ctx).Create(tunnelA).Error)
	require.NoError(t, db.DB(ctx).Create(tunnelB).Error)

	created, err := CreateProxyRoute(ctx, Input{
		SiteName:         "tunnel-site",
		ZoneDomainIDs:    []uint{domain.ID},
		UpstreamType:     edgeconfig.UpstreamTypeTunnel,
		TunnelID:         &tunnelA.ID,
		TunnelTargetAddr: "127.0.0.1:8080",
		Enabled:          true,
	})
	require.NoError(t, err)

	var gotA fixtures.Tunnel
	require.NoError(t, db.DB(ctx).First(&gotA, tunnelA.ID).Error)
	assert.Equal(t, int64(2), gotA.ConfigRevision)

	// Updating a route within the same tunnel must increment its revision only once.
	_, err = UpdateProxyRoute(ctx, created.ID, Input{
		SiteName:         "tunnel-site",
		ZoneDomainIDs:    []uint{domain.ID},
		UpstreamType:     edgeconfig.UpstreamTypeTunnel,
		TunnelID:         &tunnelA.ID,
		TunnelTargetAddr: "127.0.0.1:9090",
		Enabled:          true,
	})
	require.NoError(t, err)
	require.NoError(t, db.DB(ctx).First(&gotA, tunnelA.ID).Error)
	assert.Equal(t, int64(3), gotA.ConfigRevision)

	// Moving to another tunnel notifies both previous and next tunnels once each.
	_, err = UpdateProxyRoute(ctx, created.ID, Input{
		SiteName:         "tunnel-site",
		ZoneDomainIDs:    []uint{domain.ID},
		UpstreamType:     edgeconfig.UpstreamTypeTunnel,
		TunnelID:         &tunnelB.ID,
		TunnelTargetAddr: "127.0.0.1:9090",
		Enabled:          true,
	})
	require.NoError(t, err)
	require.NoError(t, db.DB(ctx).First(&gotA, tunnelA.ID).Error)
	var gotB fixtures.Tunnel
	require.NoError(t, db.DB(ctx).First(&gotB, tunnelB.ID).Error)
	assert.Equal(t, int64(4), gotA.ConfigRevision)
	assert.Equal(t, int64(2), gotB.ConfigRevision)
	require.NoError(t, DeleteProxyRoute(ctx, created.ID))
	require.NoError(t, db.DB(ctx).First(&gotB, tunnelB.ID).Error)
	assert.Equal(t, int64(3), gotB.ConfigRevision)
}

func TestProxyRouteHandlersErrorMappingAndDirectSiteClassification(t *testing.T) {
	cleanup := setupProxyRouteTestDB(t)
	defer cleanup()
	ctx := context.Background()
	router := setupProxyRouteRouter()

	domainA := createZoneDomain(t, ctx, "a.example.com", nil)
	domainB := createZoneDomain(t, ctx, "b.example.com", nil)

	rec, msg := doProxyRouteJSON(t, router, http.MethodPost, "/d/proxy-routes", Input{
		SiteName:      "site-a",
		ZoneDomainIDs: []uint{domainA.ID},
		OriginURL:     "http://origin.example.com:8080",
	})
	require.Equal(t, http.StatusOK, rec.Code)

	rec, msg = doProxyRouteJSON(t, router, http.MethodPost, "/d/proxy-routes", Input{
		SiteName:      "site-a",
		ZoneDomainIDs: []uint{domainB.ID},
		OriginURL:     "http://origin.example.com:8080",
	})
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, errProxyRouteSiteNameExists, msg)

	rec, msg = doProxyRouteJSON(t, router, http.MethodGet, "/d/proxy-routes/99999", nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, errProxyRouteNotFound, msg)

	// Direct site typed error mapping.
	_, err := CreateDirectSite(ctx, Input{SiteName: "site-a", ZoneDomainIDs: []uint{domainB.ID}, Upstreams: []string{"http://127.0.0.1:8080"}})
	assert.ErrorIs(t, err, ErrSiteConflict)

	_, err = CreateDirectSite(ctx, Input{SiteName: "missing-domain", ZoneDomainIDs: []uint{99999}, Upstreams: []string{"http://127.0.0.1:8080"}})
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	_, err = CreateDirectSite(ctx, Input{SiteName: "", ZoneDomainIDs: []uint{domainB.ID}, Upstreams: []string{"http://127.0.0.1:8080"}})
	assert.ErrorIs(t, err, ErrInvalidDirectSite)

	sqlDB, closeErr := db.DB(ctx).DB()
	require.NoError(t, closeErr)
	require.NoError(t, sqlDB.Close())

	rec, msg = doProxyRouteJSON(t, router, http.MethodGet, "/d/proxy-routes", nil)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, errProxyRouteOperationFailed, msg)

	_, err = CreateDirectSite(ctx, Input{SiteName: "closed-db", ZoneDomainIDs: []uint{domainB.ID}, Upstreams: []string{"http://127.0.0.1:8080"}})
	require.Error(t, err)
	assert.False(t, errors.Is(err, ErrSiteConflict))
	assert.False(t, errors.Is(err, ErrInvalidDirectSite))
}
