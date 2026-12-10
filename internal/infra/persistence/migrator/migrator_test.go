// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package migrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Rain-kl/OpenFlare/internal/infra/task"

	"github.com/Rain-kl/OpenFlare/internal/testhelper/testdb/fixtures"

	"github.com/Rain-kl/OpenFlare/internal/controlplane/publication"

	"github.com/Rain-kl/OpenFlare/internal/controlplane/networkquality"
	cpnode "github.com/Rain-kl/OpenFlare/internal/controlplane/node"
	cpperf "github.com/Rain-kl/OpenFlare/internal/controlplane/performance"
	cpsecurity "github.com/Rain-kl/OpenFlare/internal/controlplane/security"
	"github.com/Rain-kl/OpenFlare/internal/infra/config"
	db "github.com/Rain-kl/OpenFlare/internal/infra/persistence"
	infrasettings "github.com/Rain-kl/OpenFlare/internal/infra/settings"
	"github.com/Rain-kl/OpenFlare/internal/model"
	"github.com/Rain-kl/OpenFlare/internal/openflare/edgeconfig"
	"github.com/Rain-kl/OpenFlare/internal/openflare/performance"
	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/pressly/goose/v3"
	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestTrustedProxyCIDRMigrationDefaultsMatchRenderer(t *testing.T) {
	want := edgeconfig.DefaultTrustedProxyCIDRs()
	if len(want) != 22 {
		t.Fatalf("renderer default contains %d proxy ranges, want 22", len(want))
	}
	for _, migrationPath := range []string{
		"goose/postgres/202610070005_add_openresty_trusted_proxy_cidrs.sql",
		"goose/sqlite/202610070005_add_openresty_trusted_proxy_cidrs.sql",
	} {
		migration, err := fs.ReadFile(migrationFS, migrationPath)
		if err != nil {
			t.Fatal(err)
		}
		seed, ok := strings.CutPrefix(string(migration), "-- +goose Up\nINSERT INTO w_system_configs (key, value, type, visibility, description, created_at, updated_at)\nVALUES ('openresty_trusted_proxy_cidrs', '")
		if !ok {
			t.Fatalf("%s does not contain the expected CIDR seed", migrationPath)
		}
		seed, _, ok = strings.Cut(seed, "', 'business'")
		if !ok {
			t.Fatalf("%s CIDR seed value is malformed", migrationPath)
		}
		var got []string
		if err := json.Unmarshal([]byte(seed), &got); err != nil {
			t.Fatalf("decode %s CIDR seed: %v", migrationPath, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s CIDR seed differs from renderer default", migrationPath)
		}
	}
}

func TestGooseMigrationVersionsAreUniquePerDialect(t *testing.T) {
	for _, dir := range []string{"goose/postgres", "goose/sqlite"} {
		files, err := fs.Glob(migrationFS, dir+"/*.sql")
		if err != nil {
			t.Fatalf("glob %s migrations: %v", dir, err)
		}

		versions := make(map[string]string, len(files))
		for _, file := range files {
			name := strings.TrimPrefix(file, dir+"/")
			version, _, ok := strings.Cut(name, "_")
			if !ok {
				t.Errorf("migration %q does not include a version prefix", file)
				continue
			}
			if previous, exists := versions[version]; exists {
				t.Errorf("%s has duplicate migration version %s in %q and %q", dir, version, previous, name)
				continue
			}
			versions[version] = name
		}
	}
}

func TestProxyRouteOriginTimeoutMigration(t *testing.T) {
	const filename = "202612060002_add_proxy_route_origin_timeouts.sql"
	pgSQL, err := fs.ReadFile(migrationFS, "goose/postgres/"+filename)
	require.NoError(t, err)
	sqliteSQL, err := fs.ReadFile(migrationFS, "goose/sqlite/"+filename)
	require.NoError(t, err)
	assert.Equal(t, string(pgSQL), string(sqliteSQL))

	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
	gooseFS, err := fs.Sub(migrationFS, "goose/sqlite")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, sqlDB, gooseFS)
	require.NoError(t, err)
	ctx := context.Background()
	const previous = forkReleaseSources
	const current = forkOriginTimeouts
	_, err = provider.UpTo(ctx, previous)
	require.NoError(t, err)
	require.NoError(t, database.Exec(`INSERT INTO of_proxy_routes (site_name, origin_url, created_at, updated_at) VALUES ('old-route', 'http://example.com', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`).Error)
	_, err = provider.UpTo(ctx, current)
	require.NoError(t, err)
	var route fixtures.ProxyRoute
	require.NoError(t, database.Where("site_name = ?", "old-route").First(&route).Error)
	assert.Equal(t, "{}", route.OriginTimeoutsJSON)
	assert.Error(t, database.Exec(`UPDATE of_proxy_routes SET origin_timeouts_json = NULL WHERE id = ?`, route.ID).Error)
	_, err = provider.DownTo(ctx, previous)
	require.NoError(t, err)
	assert.False(t, database.Migrator().HasColumn(&fixtures.ProxyRoute{}, "origin_timeouts_json"))
}

func TestAdoptForkRelationalMigrationHistory(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		testAdoptForkRelationalMigrationHistory(t, sqlite.Open(":memory:"), goose.DialectSQLite3, "goose/sqlite")
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := strings.TrimSpace(os.Getenv("OPENFLARE_TEST_POSTGRES_DSN"))
		if dsn == "" {
			t.Skip("OPENFLARE_TEST_POSTGRES_DSN is not set")
		}
		testAdoptForkRelationalMigrationHistory(t, postgres.Open(dsn), goose.DialectPostgres, "goose/postgres")
	})
}

func testAdoptForkRelationalMigrationHistory(t *testing.T, dialector gorm.Dialector, dialect goose.Dialect, dir string) {
	t.Helper()
	database, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	conn, err := database.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, conn.Close()) })
	if dialect == goose.DialectPostgres {
		schema := fmt.Sprintf("fork_migration_%d", time.Now().UnixNano())
		require.NoError(t, database.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() { assert.NoError(t, database.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
		require.NoError(t, database.Exec("SET search_path TO "+schema).Error)
	}
	goose.SetBaseFS(migrationFS)
	require.NoError(t, goose.SetDialect(string(dialect)))
	require.NoError(t, goose.UpTo(conn, dir, 202611280004))

	// Install the fork DDL and reproduce the released database's original version IDs.
	files, err := fs.Sub(migrationFS, dir)
	require.NoError(t, err)
	provider, err := goose.NewProvider(dialect, conn, files)
	require.NoError(t, err)
	ctx := t.Context()
	for _, versions := range [][2]int64{
		{forkReleaseSources, legacyForkReleaseSources},
		{forkOriginTimeouts, legacyForkOriginTimeouts},
		{forkLogArchive, legacyForkLogArchive},
	} {
		_, err = provider.ApplyVersion(ctx, versions[0], true)
		require.NoError(t, err)
		require.NoError(t, database.Exec("UPDATE goose_db_version SET version_id = ? WHERE version_id = ?", versions[1], versions[0]).Error)
	}
	const timeout = `{"read_seconds":19}`
	require.NoError(t, database.Exec(`INSERT INTO of_proxy_routes (site_name, origin_url, origin_timeouts_json, created_at, updated_at)
		VALUES ('fork-site', 'http://example.com', ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, timeout).Error)
	require.NoError(t, database.Exec(`INSERT INTO of_node_access_log_daily_summaries
		(day_start, node_id, remote_addr, host, status_code, region, cache_status, last_logged_at, request_count, bytes_sent, request_length)
		VALUES (1, 'node', '', 'example.com', 200, '', '', CURRENT_TIMESTAMP, 7, 20, 30)`).Error)

	// Seed a source from the previous schema with authorization to skip only TLS verification.
	require.NoError(t, database.Exec(`INSERT INTO of_pages_project_sources
		(project_id, source_type, remote_url, allow_insecure) VALUES (77, 'remote_url', 'https://example.com/site.zip', TRUE)`).Error)

	// Simulate a restart after the history was adopted but before the upstream SQL ran.
	pending, err := adoptForkMigrationHistory(database, legacyForkLogArchive)
	require.NoError(t, err)
	require.True(t, pending)
	report, err := runRelationalMigrations(database, string(dialect), string(dialect), dir)
	require.NoError(t, err)
	require.True(t, report.Applied)
	require.True(t, database.Migrator().HasColumn("of_pages_deployments", "ofpd_build_token"))
	var source struct {
		RemoteNetworkPolicy string
		AllowInsecure       bool
	}
	require.NoError(t, database.Table("of_pages_project_sources").Where("project_id = ?", 77).Take(&source).Error)
	assert.Equal(t, "public", source.RemoteNetworkPolicy)
	assert.True(t, source.AllowInsecure)
	migratedVersion := report.Version
	require.True(t, database.Migrator().HasColumn("of_nodes", "host_fingerprint"))
	require.False(t, database.Migrator().HasColumn("of_tunnels", "compute_call_seed"))
	var saved string
	require.NoError(t, database.Raw(`SELECT origin_timeouts_json FROM of_proxy_routes WHERE site_name = 'fork-site'`).Scan(&saved).Error)
	assert.Equal(t, timeout, saved)
	var requests int
	require.NoError(t, database.Raw(`SELECT request_count FROM of_node_access_log_daily_summaries`).Scan(&requests).Error)
	assert.Equal(t, 7, requests)
	report, err = runRelationalMigrations(database, string(dialect), string(dialect), dir)
	require.NoError(t, err)
	require.Equal(t, migratedVersion, report.Version)
	require.False(t, report.Applied)
}

func TestMigrateInitializesSQLiteDatabase(t *testing.T) {
	sqliteDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatalf("gorm.Open(sqlite) error = %v", err)
	}

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run() error = %v", err)
	}
	redisClient := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
		MaintNotificationsConfig: &maintnotifications.Config{
			Mode: maintnotifications.ModeDisabled,
		},
	})

	previousDBEnabled := config.Config.Database.Enabled
	config.Config.Database.Enabled = false
	db.SetDB(sqliteDB)
	t.Cleanup(func() {
		config.Config.Database.Enabled = previousDBEnabled
		db.SetDB(nil)
		_ = redisClient.Close()
		mr.Close()
	})

	Migrate()
	assertScheduleLogDefaults(t)

	ctx := context.Background()
	ofcPolicy, err := infrasettings.GetAdminSystemConfigByKey(ctx, model.ConfigKeyOFCPolicy)
	require.NoError(t, err)
	require.Equal(t, "system", ofcPolicy.Type)
	require.Zero(t, ofcPolicy.Visibility)
	require.JSONEq(t, "{}", ofcPolicy.Value)
	assertWAFWhitelistTriggers(t, ctx)
	policies, _, err := cpperf.ListPolicies(ctx)
	if err != nil || len(policies) != 4 {
		t.Fatalf("performance policy seeds: %v, %v", policies, err)
	}
	for index, policy := range policies[:3] {
		resolved, err := performance.Decode(policy.SettingsJSON)
		if err != nil || policy.IsDefault() || resolved["threads"] != []int{1, 2, 4}[index] {
			t.Fatalf("invalid preset %s: %v", policy.Name, err)
		}
	}
	defaultPolicy := policies[3]
	resolved, err := performance.Decode(defaultPolicy.SettingsJSON)
	if err != nil || !defaultPolicy.IsDefault() || resolved["threads_auto"] != true {
		t.Fatalf("invalid default performance policy: %v, %v", defaultPolicy, err)
	}
	for _, node := range []cpnode.OpenFlareNode{
		{NodeID: "test-pingora", Name: "Pingora", Engine: "pingora"},
		{NodeID: "test-openresty", Name: "OpenResty", Engine: "openresty"},
	} {
		if err := cpnode.CreateNode(ctx, &node); err != nil {
			t.Fatal(err)
		}
	}
	id := policies[0].ID
	if err := cpperf.AssignPolicy(ctx, id, []string{"test-pingora"}); err != nil {
		t.Fatal(err)
	}
	if err := cpperf.AssignPolicy(ctx, id, []string{"test-openresty"}); !errors.Is(err, cpperf.ErrInvalidPerformancePolicyNodes) {
		t.Fatalf("expected invalid node assignment, got %v", err)
	}
	if _, err := cpperf.GetNodePolicy(ctx, "test-pingora"); err != nil {
		t.Fatalf("rejected bulk assignment removed a valid assignment: %v", err)
	}
	if err := cpperf.DeletePolicy(ctx, id); err != nil {
		t.Fatal(err)
	}
	settings, err := cpperf.GetNodePolicy(ctx, "test-pingora")
	if err != nil || settings != defaultPolicy.SettingsJSON {
		t.Fatalf("expected node to inherit the default policy, got %q, %v", settings, err)
	}
	if _, err := cpperf.GetNodePolicy(ctx, "test-openresty"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("non-Pingora node was eligible for a performance policy: %v", err)
	}

	var trustedProxyConfig model.SystemConfig
	if err := sqliteDB.Where("key = ?", model.ConfigKeyEdgeTrustedProxyCIDRs).First(&trustedProxyConfig).Error; err != nil {
		t.Fatalf("Migrate() trusted proxy CIDR config error = %v", err)
	}
	var trustedProxyCIDRs []string
	if err := json.Unmarshal([]byte(trustedProxyConfig.Value), &trustedProxyCIDRs); err != nil {
		t.Fatalf("decode trusted proxy CIDR config: %v", err)
	}
	if !slices.Equal(trustedProxyCIDRs, edgeconfig.DefaultTrustedProxyCIDRs()) {
		t.Errorf("Migrate() trusted proxy CIDRs = %#v, want default Cloudflare ranges", trustedProxyCIDRs)
	}

	var logMigrationConfig model.SystemConfig
	if err := sqliteDB.Where("key = ?", model.ConfigKeyLogDBMigration).First(&logMigrationConfig).Error; err != nil {
		t.Fatalf("Migrate() log migration config error = %v", err)
	}
	if logMigrationConfig.Value != "" || logMigrationConfig.Type != "system" || logMigrationConfig.Visibility != model.ConfigVisibilityHidden {
		t.Errorf("Migrate() log migration config = %+v, want an empty hidden system config", logMigrationConfig)
	}

	var networkQualityConfig model.SystemConfig
	if err := sqliteDB.Where("key = ?", model.ConfigKeyNetworkQualityEnabled).First(&networkQualityConfig).Error; err != nil {
		t.Fatalf("Migrate() network quality config error = %v", err)
	}
	if networkQualityConfig.Value != "false" || networkQualityConfig.Type != "business" || networkQualityConfig.Visibility != model.ConfigVisibilityVisible {
		t.Errorf("Migrate() network quality config = %+v, want default false visible business config", networkQualityConfig)
	}

	var adminCount int64
	if err := sqliteDB.Table("w_users").Where("username = ?", "admin").Count(&adminCount).Error; err != nil {
		t.Fatalf("Migrate() count admin user error = %v", err)
	}
	if adminCount != 1 {
		t.Errorf("Migrate() admin user count = %d, want %d", adminCount, 1)
	}

	var templateCount int64
	if err := sqliteDB.Table("w_templates").Count(&templateCount).Error; err != nil {
		t.Fatalf("Migrate() count templates error = %v", err)
	}
	if templateCount != 2 {
		t.Errorf("Migrate() templates count = %d, want %d", templateCount, 2)
	}

	if !sqliteDB.Migrator().HasTable("of_zones") {
		t.Error("Migrate() did not create of_zones")
	}
	if !sqliteDB.Migrator().HasTable("of_zone_domains") {
		t.Error("Migrate() did not create of_zone_domains")
	}
	for _, table := range []string{
		"of_pow_policies",
		"of_cf_connections",
		"of_cf_pointing_groups",
		"of_cf_pointing_members",
		"of_network_quality_samples",
		"of_network_quality_matrix",
		"of_as_topology_edges",
		"of_traceroute_records",
	} {
		if !sqliteDB.Migrator().HasTable(table) {
			t.Errorf("Migrate() did not create %s", table)
		}
	}
	for _, col := range []string{"geo_source", "owner_user_id", "openresty_connections", "capacity_bandwidth_mbps", "capacity_connections", "capacity_weight", "ofc_peer_port", "ofc_peer_certificate"} {
		if !sqliteDB.Migrator().HasColumn("of_nodes", col) {
			t.Errorf("Migrate() did not create of_nodes.%s", col)
		}
	}
	if sqliteDB.Migrator().HasColumn("of_nodes", "network_group") {
		t.Error("Migrate() should have dropped of_nodes.network_group")
	}
	for _, table := range []string{
		"of_node_tags",
		"of_node_tag_bindings",
		"of_dns_instances",
		"of_dns_policies",
		"of_dns_metric_snapshots",
	} {
		if !sqliteDB.Migrator().HasTable(table) {
			t.Errorf("Migrate() did not create %s", table)
		}
	}
	for _, col := range []string{"smartdns_policy_id", "smartdns_target_host"} {
		if !sqliteDB.Migrator().HasColumn("of_cf_pointing_groups", col) {
			t.Errorf("Migrate() did not create of_cf_pointing_groups.%s", col)
		}
	}
	var seededTagCount int64
	require.NoError(t, sqliteDB.Model(&fixtures.OpenFlareNodeTag{}).Count(&seededTagCount).Error)
	if seededTagCount != 0 {
		t.Errorf("legacy seeded node tag count = %d, want 0 after cleanup", seededTagCount)
	}
	var seededPolicyCount int64
	require.NoError(t, sqliteDB.Table("of_dns_policies").Count(&seededPolicyCount).Error)
	if seededPolicyCount < 2 {
		t.Errorf("seeded smartdns policy count = %d, want >= 2", seededPolicyCount)
	}
	if sqliteDB.Migrator().HasTable("of_node_edge_health") {
		t.Error("Migrate() should have dropped of_node_edge_health")
	}
	for _, col := range []string{
		"client_region", "ip_family", "stats_version", "rtt_hist",
		"prefix_sketch", "distinct_prefix_count", "client_lat", "client_lon",
		"geo_accuracy_km", "geo_source",
	} {
		if !sqliteDB.Migrator().HasColumn("of_network_quality_samples", col) {
			t.Errorf("Migrate() did not create of_network_quality_samples.%s", col)
		}
	}
	for _, col := range []string{
		"client_region", "ip_family", "aggregation_level", "stats_version",
		"probe_rtt_p50_ms", "probe_loss_rate", "probe_sample_count", "probe_proto",
		"rtt_ewma_ms", "distinct_prefix_count", "geo_base_rtt_ms",
		"geo_accuracy_km", "geo_source", "geo_confidence", "measurement_source",
		"last_observed_at",
		"observed_rtt_ms", "short_rtt_p50_ms", "short_rtt_p95_ms", "short_sample_count",
		"quality_state", "consecutive_good_windows", "explore_priority",
	} {
		if !sqliteDB.Migrator().HasColumn("of_network_quality_matrix", col) {
			t.Errorf("Migrate() did not create of_network_quality_matrix.%s", col)
		}
	}
	if !sqliteDB.Migrator().HasIndex(&fixtures.OpenFlareNetworkQualityMatrix{}, "uidx_of_nq_matrix_node_asn_geo_v2") {
		t.Error("Migrate() did not create uidx_of_nq_matrix_node_asn_geo_v2")
	}
	if !sqliteDB.Migrator().HasTable(&fixtures.OpenFlareProbeTarget{}) {
		t.Error("Migrate() did not create of_probe_targets")
	}
	if !sqliteDB.Migrator().HasTable(&fixtures.OpenFlareProbeTargetState{}) {
		t.Error("Migrate() did not create of_probe_target_states")
	}
	if !sqliteDB.Migrator().HasIndex(&fixtures.OpenFlareProbeTarget{}, "uidx_of_probe_targets_ip_proto_port") {
		t.Error("Migrate() did not create uidx_of_probe_targets_ip_proto_port")
	}
	if !sqliteDB.Migrator().HasIndex(&fixtures.OpenFlareProbeTargetState{}, "uidx_of_probe_target_states_node_target") {
		t.Error("Migrate() did not create uidx_of_probe_target_states_node_target")
	}
	var anchorCount int64
	require.NoError(t, sqliteDB.Model(&fixtures.OpenFlareProbeTarget{}).Where("target_type = ? AND anycast_status = ?", networkquality.ProbeTargetTypeAnchor, "confirmed").Count(&anchorCount).Error)
	if anchorCount < 4 {
		t.Errorf("seeded confirmed anchor probe target count = %d, want >= 4", anchorCount)
	}
	if !sqliteDB.Migrator().HasColumn("of_cf_connections", "authorization") {
		t.Error("Migrate() did not create of_cf_connections.authorization")
	}
	if sqliteDB.Migrator().HasTable("of_managed_domains") {
		t.Error("Migrate() should drop of_managed_domains after phase-2 cleanup")
	}
	if sqliteDB.Migrator().HasColumn(&fixtures.ProxyRoute{}, "domain") {
		t.Error("Migrate() should drop of_proxy_routes.domain after phase-2 cleanup")
	}
	if sqliteDB.Migrator().HasColumn(&fixtures.ProxyRoute{}, "domains") {
		t.Error("Migrate() should drop of_proxy_routes.domains after phase-2 cleanup")
	}
	if sqliteDB.Migrator().HasColumn(&fixtures.ProxyRoute{}, "cert_id") {
		t.Error("Migrate() should drop of_proxy_routes.cert_id after phase-2 cleanup")
	}
	if sqliteDB.Migrator().HasColumn(&fixtures.ProxyRoute{}, "cert_ids") {
		t.Error("Migrate() should drop of_proxy_routes.cert_ids after phase-2 cleanup")
	}
	if sqliteDB.Migrator().HasColumn(&fixtures.ProxyRoute{}, "domain_cert_ids") {
		t.Error("Migrate() should drop of_proxy_routes.domain_cert_ids after phase-2 cleanup")
	}

	zone := fixtures.Zone{Domain: "example.com"}
	if err := sqliteDB.Create(&zone).Error; err != nil {
		t.Fatalf("Migrate() create Zone error = %v", err)
	}
	if err := sqliteDB.Create(&fixtures.Zone{Domain: zone.Domain}).Error; err == nil {
		t.Error("Migrate() allowed duplicate of_zones.domain")
	}

	domain := fixtures.ZoneDomain{ZoneID: zone.ID, Domain: "api.example.com"}
	if err := sqliteDB.Create(&domain).Error; err != nil {
		t.Fatalf("Migrate() create ZoneDomain error = %v", err)
	}
	if err := sqliteDB.Create(&fixtures.ZoneDomain{ZoneID: zone.ID, Domain: domain.Domain}).Error; err == nil {
		t.Error("Migrate() allowed duplicate of_zone_domains.domain")
	}

	if err := sqliteDB.Exec(`INSERT INTO of_cf_pointing_members
		(group_id, zone_domain_id, proxied, cf_zone_id, cf_record_id, desired_ip, sync_status, last_error)
		VALUES (?, ?, ?, '', '', '', 'pending', '')`, 1, domain.ID, false).Error; err != nil {
		t.Fatalf("Migrate() insert Cloudflare member error = %v", err)
	}
	if err := sqliteDB.Exec(`INSERT INTO of_cf_pointing_members
		(group_id, zone_domain_id, proxied, cf_zone_id, cf_record_id, desired_ip, sync_status, last_error)
		VALUES (?, ?, ?, '', '', '', 'pending', '')`, 2, domain.ID, false).Error; err == nil {
		t.Error("Migrate() allowed duplicate of_cf_pointing_members.zone_domain_id")
	}
}

func assertScheduleLogDefaults(t *testing.T) {
	t.Helper()
	schedules, err := task.ListSchedules(t.Context())
	require.NoError(t, err)
	var failureOnlyTypes []string
	for _, schedule := range schedules {
		if schedule.HideSuccessLog {
			failureOnlyTypes = append(failureOnlyTypes, schedule.TaskType)
		}
	}
	assert.ElementsMatch(t, []string{
		"of_waf_ip_group_sync",
		"of_uptime_kuma_sync",
		"of_netintel_sync",
		"of_netquality_rollup",
		"of_netquality_probe",
		"of_dns_account_refresh",
		"of_automation_cleanup",
		"of_pages_ofpd_backfill",
	}, failureOnlyTypes)
}

func TestCloudflarePointingPostgresMigrationQuotesAuthorizationColumn(t *testing.T) {
	content, err := migrationFS.ReadFile("goose/postgres/202608040001_create_cloudflare_pointing.sql")
	if err != nil {
		t.Fatalf("read Cloudflare pointing migration: %v", err)
	}
	if !strings.Contains(string(content), `"authorization" TEXT NOT NULL DEFAULT ''`) {
		t.Error("Cloudflare pointing PostgreSQL migration must quote reserved column authorization")
	}
}

func TestReleaseSourceDefaultsMigrationSQLite(t *testing.T) {
	const (
		dir              = "goose/sqlite"
		previousVersion  = upstreamMergeVersion
		migrationVersion = forkReleaseSources
		forkRepo         = "XiaoLong-Taiwan/longshang-openflare"
		customTunnelRepo = "https://github.com/Rain-kl/OpenFlare"
	)
	conn, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := conn.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })

	goose.SetBaseFS(migrationFS)
	require.NoError(t, goose.SetDialect(dialectSqlite))
	require.NoError(t, goose.UpTo(sqlDB, dir, previousVersion))

	ctx := context.Background()
	const updateConfig = "UPDATE w_system_configs SET value = ? WHERE key = ?"
	_, err = sqlDB.ExecContext(ctx, updateConfig, "Rain-kl/Wavelet", model.ConfigKeyUpdateUpstreamRepository)
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, updateConfig, customTunnelRepo, model.ConfigKeyTunnelUpdateRepo)
	require.NoError(t, err)

	assertConfigValues := func() {
		t.Helper()
		for key, want := range map[string]string{
			model.ConfigKeyUpdateUpstreamRepository: forkRepo,
			model.ConfigKeyAgentUpdateRepo:          forkRepo,
			model.ConfigKeyTunnelUpdateRepo:         customTunnelRepo,
			model.ConfigKeySmartDNSUpdateRepo:       forkRepo,
			model.ConfigKeyNetIntelBGPToolsUA:       "OpenFlare-NetIntel/1.0 (+https://github.com/XiaoLong-Taiwan/longshang-openflare)",
		} {
			var got string
			require.NoError(t, sqlDB.QueryRowContext(ctx, "SELECT value FROM w_system_configs WHERE key = ?", key).Scan(&got), "read %s", key)
			assert.Equal(t, want, got, "config %s", key)
		}
	}
	require.NoError(t, goose.UpTo(sqlDB, dir, migrationVersion))
	assertConfigValues()
	require.NoError(t, goose.DownTo(sqlDB, dir, previousVersion))
	assertConfigValues()
}

func TestMigrateClearsStaleSystemConfigCache(t *testing.T) {
	sqliteDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		t.Fatalf("gorm.Open(sqlite) error = %v", err)
	}

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run() error = %v", err)
	}
	redisClient := redis.NewClient(&redis.Options{Addr: mr.Addr()})

	previousDBEnabled := config.Config.Database.Enabled
	previousRedis := db.Redis
	config.Config.Database.Enabled = false
	db.SetDB(sqliteDB)
	db.Redis = redisClient
	t.Cleanup(func() {
		config.Config.Database.Enabled = previousDBEnabled
		db.SetDB(nil)
		db.Redis = previousRedis
		_ = redisClient.Close()
		mr.Close()
	})

	staleConfig := model.SystemConfig{
		Key:   model.ConfigKeyEmailLoginVerificationEnabled,
		Value: "true",
		Type:  "system",
	}
	if err := db.HSetJSON(context.Background(), infrasettings.SystemConfigRedisHashKey, model.ConfigKeyEmailLoginVerificationEnabled, &staleConfig); err != nil {
		t.Fatalf("HSetJSON() error = %v", err)
	}

	Migrate()

	exists, err := db.Redis.Exists(context.Background(), db.PrefixedKey(infrasettings.SystemConfigRedisHashKey)).Result()
	if err != nil {
		t.Fatalf("Redis.Exists() error = %v", err)
	}
	if exists != 0 {
		t.Fatalf("system config cache exists = %d, want 0", exists)
	}

	enabled, err := infrasettings.GetBoolByKey(context.Background(), model.ConfigKeyEmailLoginVerificationEnabled)
	if err != nil {
		t.Fatalf("GetBoolByKey(%s) error = %v", model.ConfigKeyEmailLoginVerificationEnabled, err)
	}
	if enabled {
		t.Fatalf("GetBoolByKey(%s) = true, want false", model.ConfigKeyEmailLoginVerificationEnabled)
	}
}

func TestNodeQuarantineAndCertDeliveryMigrations(t *testing.T) {
	sqliteDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(t, err)
	sqlDB, err := sqliteDB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		db.SetDB(nil)
		_ = sqlDB.Close()
	})

	previousDBEnabled := config.Config.Database.Enabled
	config.Config.Database.Enabled = false
	db.SetDB(sqliteDB)
	t.Cleanup(func() { config.Config.Database.Enabled = previousDBEnabled })

	result := Migrate()
	require.True(t, result.Applied)

	assert.True(t, sqliteDB.Migrator().HasColumn(&fixtures.OpenFlareNode{}, "quarantined_at"))
	assert.True(t, sqliteDB.Migrator().HasColumn(&fixtures.OpenFlareNode{}, "quarantine_reason"))
	assert.True(t, sqliteDB.Migrator().HasIndex(&fixtures.OpenFlareNode{}, "idx_of_nodes_quarantined_at"))
	assert.True(t, sqliteDB.Migrator().HasTable("of_node_cert_deliveries"))
	assert.True(t, sqliteDB.Migrator().HasIndex("of_node_cert_deliveries", "idx_of_node_cert_deliveries_unique"))

	scrubDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(t, err)
	scrubSQLDB, err := scrubDB.DB()
	require.NoError(t, err)
	scrubSQLDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = scrubSQLDB.Close() })

	gooseFS, err := fs.Sub(migrationFS, "goose/sqlite")
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, scrubSQLDB, gooseFS)
	require.NoError(t, err)

	ctx := context.Background()
	_, err = provider.UpTo(ctx, 202611230001)
	require.NoError(t, err)

	var beforeRevision int64
	require.NoError(t, scrubDB.Raw("SELECT source_revision FROM of_edge_snapshot_state WHERE id = 1").Scan(&beforeRevision).Error)

	dirty := fixtures.ConfigVersion{
		Version:          "legacy-v3",
		SnapshotJSON:     `{"snapshot":{}}`,
		SupportFilesJSON: `[{"path":"1.key","content":"-----BEGIN PRIVATE KEY-----\nsecret\n-----END PRIVATE KEY-----\n"}]`,
		Checksum:         "legacy-sum",
		PayloadChecksum:  "legacy-payload-sum",
	}
	require.NoError(t, scrubDB.Create(&dirty).Error)

	_, err = provider.Up(ctx)
	require.NoError(t, err)

	var scrubbed fixtures.ConfigVersion
	require.NoError(t, scrubDB.Where("version = ?", dirty.Version).First(&scrubbed).Error)
	assert.Equal(t, "[]", scrubbed.SupportFilesJSON)
	assert.Empty(t, scrubbed.PayloadChecksum)

	var afterRevision int64
	require.NoError(t, scrubDB.Raw("SELECT source_revision FROM of_edge_snapshot_state WHERE id = 1").Scan(&afterRevision).Error)
	assert.Equal(t, beforeRevision+1, afterRevision)
}

func assertWAFWhitelistTriggers(t *testing.T, ctx context.Context) {
	t.Helper()
	before, _, err := publication.SiteRevisions(ctx)
	require.NoError(t, err)
	entry := &cpsecurity.WAFWhitelistEntry{Domain: "example.test", PathMatch: "prefix", Path: "/public/"}
	require.NoError(t, cpsecurity.SaveWAFWhitelistEntry(ctx, entry))
	entry.Path = "/webhooks/"
	require.NoError(t, cpsecurity.SaveWAFWhitelistEntry(ctx, entry))
	require.NoError(t, cpsecurity.DeleteWAFWhitelistEntry(ctx, entry.ID))
	after, _, err := publication.SiteRevisions(ctx)
	require.NoError(t, err)
	require.Equal(t, before+3, after)
}
