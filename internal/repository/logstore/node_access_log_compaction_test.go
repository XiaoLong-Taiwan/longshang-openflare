// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package logstore

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	db "github.com/Rain-kl/OpenFlare/internal/infra/persistence"
	"github.com/Rain-kl/OpenFlare/internal/model"
	analyticsmodel "github.com/Rain-kl/OpenFlare/internal/model/analytics"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestNodeAccessLogArchive(t *testing.T) {
	for _, dialect := range []string{dbNameSQLite, dbNamePostgres} {
		t.Run(dialect, func(t *testing.T) {
			ctx := t.Context()
			s := newArchiveTestStore(t, dialect)
			now := time.Date(2026, time.December, 9, 0, 0, 0, 500000000, time.UTC)
			cutoff := now.Add(-nodeAccessDetailRetention)
			expiry := now.AddDate(0, 0, -30)
			day := time.Date(2026, time.November, 30, 0, 0, 0, 0, time.UTC)
			logged := day.Add(23*time.Hour + 30*time.Minute)
			base := analyticsmodel.NodeAccessLog{
				ID: 1, LoggedAt: logged, NodeID: "n1", Host: "a.example", RemoteAddr: "192.0.2.1",
				Region: "GB", CacheStatus: "HIT", StatusCode: 200, BytesSent: 12, RequestLength: 5,
			}
			rows := make([]analyticsmodel.NodeAccessLog, 13)
			for i := range rows {
				rows[i] = base
				rows[i].ID = uint64(i + 1)
			}
			rows[1].Path, rows[1].UserAgent = "/other-path", "other-agent"
			rows[2].LoggedAt = logged.Add(time.Minute)
			rows[3].StatusCode = 404
			rows[4].CacheStatus = "MISS"
			rows[5].Region = "US"
			rows[6].NodeID = "n2"
			rows[7].Host = "excluded.example"
			rows[8].LoggedAt = day.Add(dayDuration)
			rows[9].LoggedAt, rows[9].WAFAction = day.Add(dayDuration), "blocked"
			rows[10].WAFAudit = `{"rule":"audit-only"}`
			rows[11].LoggedAt = cutoff
			rows[12].LoggedAt = expiry.Add(-time.Second)
			rows[12].WAFAudit = `{"rule":"expired-audit"}`
			if dialect == dbNamePostgres {
				rows[9].ID = base.ID // Partitioned raw keys also include logged_at.
			}
			if dialect == dbNameSQLite {
				// Insert a pre-upgrade offset timestamp that belongs on the preceding UTC date.
				rows[2].LoggedAt = rows[2].LoggedAt.In(time.FixedZone("UTC+8", 8*3600))
				rows[11].LoggedAt = rows[11].LoggedAt.In(time.FixedZone("UTC-5", -5*3600))
			}
			require.NoError(t, s.db.CreateInBatches(rows, insertBatchSize).Error)

			moved, err := compactArchiveTestBatch(t, expiry, cutoff, 2)
			require.NoError(t, err)
			require.EqualValues(t, 2, moved)
			moved, err = compactActiveNodeAccessLogs(ctx, now, expiry)
			require.NoError(t, err)
			require.EqualValues(t, 7, moved)
			moved, err = compactActiveNodeAccessLogs(ctx, now, expiry)
			require.NoError(t, err)
			require.Zero(t, moved, "a committed batch cannot be applied twice")

			var groups []analyticsmodel.NodeAccessLogDailySummary
			require.NoError(t, s.db.Find(&groups).Error)
			require.Len(t, groups, 7)
			var merged analyticsmodel.NodeAccessLogDailySummary
			require.NoError(t, s.db.Where("day_start = ? AND node_id = ? AND host = ? AND status_code = ? AND region = ? AND cache_status = ?",
				day.Unix(), base.NodeID, base.Host, base.StatusCode, base.Region, base.CacheStatus).Take(&merged).Error)
			require.EqualValues(t, 3, merged.RequestCount)
			require.Equal(t, logged.Add(time.Minute), merged.LastLoggedAt.UTC())

			query := model.OpenFlareAccessLogQuery{Since: day.Add(-time.Hour), Until: day.Add(dayDuration + time.Hour), NodeID: "n1", Hosts: []string{"*.example"}}
			days, err := s.ArchiveDays(ctx, query)
			require.NoError(t, err)
			require.Equal(t, []analyticsmodel.NodeAccessLogArchiveDay{{DayStart: day, RequestCount: 7, UniqueIPCount: 1, BytesSent: 84, RequestLength: 35}}, days)
			query.WAFAction = "all"
			days, err = s.ArchiveDays(ctx, query)
			require.NoError(t, err)
			require.Empty(t, days)
			n, _, _, err := s.Count(ctx, query)
			require.NoError(t, err)
			require.EqualValues(t, 1, n)

			var retained []analyticsmodel.NodeAccessLog
			require.NoError(t, s.db.Find(&retained).Error)
			require.Len(t, retained, 4)
			require.Contains(t, []string{retained[0].WAFAudit, retained[1].WAFAudit, retained[2].WAFAudit, retained[3].WAFAudit}, rows[10].WAFAudit)
			deleted, err := s.DeleteBefore(ctx, expiry)
			require.NoError(t, err)
			require.EqualValues(t, 1, deleted, "an already expired request was never archived")
			deleted, err = s.deleteNodeAccessArchiveBefore(ctx, nil, logged)
			require.NoError(t, err)
			require.Zero(t, deleted, "retain a group at its expiry boundary")
			deleted, err = s.deleteNodeAccessArchiveBefore(ctx, nil, logged.Add(time.Second))
			require.NoError(t, err)
			require.EqualValues(t, 5, deleted)
			deleted, err = s.deleteNodeAccessArchiveBefore(ctx, nil, day.Add(2*dayDuration))
			require.NoError(t, err)
			require.EqualValues(t, 2, deleted)
		})
	}
}

func TestNodeAccessLogArchiveRollback(t *testing.T) {
	for _, dialect := range []string{dbNameSQLite, dbNamePostgres} {
		t.Run(dialect, func(t *testing.T) {
			ctx := t.Context()
			s := newArchiveTestStore(t, dialect)
			day := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
			raw := analyticsmodel.NodeAccessLog{ID: 1, NodeID: "n1", LoggedAt: day.Add(time.Hour), BytesSent: 1}
			archive := analyticsmodel.NodeAccessLogDailySummary{
				NodeAccessLogDailyKey: analyticsmodel.NodeAccessLogDailyKey{NodeID: raw.NodeID, DayStart: day.Unix()},
				LastLoggedAt:          day, RequestCount: 1, BytesSent: math.MaxInt64,
			}
			require.NoError(t, s.db.Create(&raw).Error)
			require.NoError(t, s.db.Create(&archive).Error)
			moved, err := compactArchiveTestBatch(t, day, day.Add(dayDuration), 1)
			require.ErrorContains(t, err, "upsert daily node access log summaries")
			require.Zero(t, moved)
			count, _, _, err := s.Count(ctx, model.OpenFlareAccessLogQuery{})
			require.NoError(t, err)
			require.EqualValues(t, 1, count, "failed summary write must roll back raw deletion")
			var recorded analyticsmodel.NodeAccessLogDailySummary
			require.NoError(t, s.db.Take(&recorded).Error)
			require.EqualValues(t, 1, recorded.RequestCount)
			require.EqualValues(t, math.MaxInt64, recorded.BytesSent)

			require.NoError(t, s.db.Model(&archive).Update("bytes_sent", 7).Error)
			require.NoError(t, s.db.Model(&model.SystemConfig{}).Where("key = ?", logMigrationKey).Update("value", "migrating").Error)
			moved, err = compactArchiveTestBatch(t, day, day.Add(dayDuration), 1)
			require.ErrorIs(t, err, ErrMigrating)
			require.Zero(t, moved)
			require.NoError(t, s.db.Model(&model.SystemConfig{}).Where("key = ?", logMigrationKey).Update("value", "").Error)
			moved, err = compactArchiveTestBatch(t, day, day.Add(dayDuration), 1)
			require.NoError(t, err)
			require.EqualValues(t, 1, moved)
			days, err := s.ArchiveDays(ctx, model.OpenFlareAccessLogQuery{})
			require.NoError(t, err)
			require.Equal(t, []analyticsmodel.NodeAccessLogArchiveDay{{DayStart: day, RequestCount: 2, BytesSent: 8}}, days)
		})
	}
}

func TestNodeAccessLogArchiveSurvivesSwitchTargetReset(t *testing.T) {
	ctx := t.Context()
	s := newArchiveTestStore(t, dbNameSQLite)
	day := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, s.db.Create(&analyticsmodel.NodeAccessLogDailySummary{
		NodeAccessLogDailyKey: analyticsmodel.NodeAccessLogDailyKey{DayStart: day.Unix(), NodeID: "n1"},
		LastLoggedAt:          day, RequestCount: 4,
	}).Error)
	require.NoError(t, s.db.Create(&analyticsmodel.NodeAccessLog{ID: 1, LoggedAt: day, WAFAction: "blocked"}).Error)

	target, err := BuildForMigration(ctx, dbNameSQLite)
	require.NoError(t, err)
	deleted, err := target.AccessLogs.DeleteAll(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)
	days, err := s.ArchiveDays(ctx, model.OpenFlareAccessLogQuery{})
	require.NoError(t, err)
	require.Equal(t, []analyticsmodel.NodeAccessLogArchiveDay{{DayStart: day, RequestCount: 4}}, days)

	deleted, err = s.DeleteAll(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, deleted)
	days, err = s.ArchiveDays(ctx, model.OpenFlareAccessLogQuery{})
	require.NoError(t, err)
	require.Empty(t, days)
}

func compactArchiveTestBatch(t *testing.T, since, before time.Time, limit int) (int64, error) {
	t.Helper()
	var moved int64
	err := WriteActive(t.Context(), func(ctx context.Context, s *Store) error {
		var err error
		moved, err = s.AccessLogs.(*gormLogStore).compactNodeAccessLogBatch(ctx, since, before, limit)
		return err
	})
	if err != nil {
		return 0, err
	}
	return moved, nil
}

func newArchiveTestStore(t *testing.T, dialect string) *gormLogStore {
	t.Helper()
	ResetForTest()
	t.Cleanup(ResetForTest)

	var s *gormLogStore
	gooseDialect := goose.DialectSQLite3
	if dialect == dbNamePostgres {
		dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not set")
		}
		gdb, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		require.NoError(t, err)
		conn, err := gdb.DB()
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, conn.Close()) })
		conn.SetMaxOpenConns(1)
		schema := fmt.Sprintf("logstore_archive_%d", time.Now().UnixNano())
		require.NoError(t, gdb.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() { require.NoError(t, gdb.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
		require.NoError(t, gdb.Exec("SET search_path TO "+schema).Error)
		require.NoError(t, gdb.Exec(postgresNodeAccessLogsDDL).Error)
		require.NoError(t, gdb.Exec(postgresUserAccessLogsDDL).Error)
		require.NoError(t, gdb.AutoMigrate(&model.SystemConfig{}))
		require.NoError(t, gdb.Exec(postgresRequestDetailsDDL).Error)
		s = newGormStore(gdb)
		require.NoError(t, s.EnsurePartitions(t.Context(), time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)))
		require.NoError(t, gdb.Exec("SET TIME ZONE 'Asia/Shanghai'").Error)
		gooseDialect = goose.DialectPostgres
	} else {
		s = newTestGormStoreWithModels(t, &analyticsmodel.NodeAccessLog{}, &analyticsmodel.RequestDetail{}, &model.SystemConfig{})
		conn, err := s.db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, conn.Close()) })
	}
	require.NoError(t, s.db.Create([]model.SystemConfig{{Key: logMigrationKey}, {Key: logDatabaseKey, Value: dialect}}).Error)
	db.SetDB(s.db)
	t.Cleanup(func() { db.SetDB(nil) })
	conn, err := s.db.DB()
	require.NoError(t, err)
	provider, err := goose.NewProvider(gooseDialect, conn, os.DirFS("../../infra/persistence/migrator/goose/"+dialect))
	require.NoError(t, err)
	_, err = provider.ApplyVersion(t.Context(), 202612060003, true)
	require.NoError(t, err)
	return s
}

func TestNodeAccessArchivePreservesInvestigationFacts(t *testing.T) {
	s := newArchiveTestStore(t, dbNameSQLite)
	day := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	rows := []analyticsmodel.NodeAccessLog{
		{ID: 1, NodeID: "n1", LoggedAt: day, DetectionCount: 1},
		{ID: 2, NodeID: "n1", LoggedAt: day},
	}
	require.NoError(t, s.db.Create(&rows).Error)
	require.NoError(t, s.db.Create(&analyticsmodel.RequestDetail{AccessLogID: 2, LoggedAt: day, NodeID: "n1"}).Error)
	moved, err := compactArchiveTestBatch(t, day, day.Add(dayDuration), 10)
	require.NoError(t, err)
	require.Zero(t, moved)
	var retained int64
	require.NoError(t, s.db.Model(&analyticsmodel.NodeAccessLog{}).Count(&retained).Error)
	require.EqualValues(t, 2, retained)
}
