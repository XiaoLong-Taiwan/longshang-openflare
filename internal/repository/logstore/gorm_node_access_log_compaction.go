// Copyright 2026 Arctel.net
// SPDX-License-Identifier: Apache-2.0

package logstore

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Rain-kl/Wavelet/internal/model"
	analyticsmodel "github.com/Rain-kl/Wavelet/internal/model/analytics"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	nodeAccessDetailRetention     = 7 * dayDuration
	nodeAccessCompactionBatchSize = 1000
	compactionProjection          = "logged_at, node_id, remote_addr, host, status_code, region, cache_status, bytes_sent, request_length"
	dailySummaryKeyColumns        = "day_start, node_id, remote_addr, host, status_code, region, cache_status"
	nodeAccessDeleteNodeFilter    = " AND node_id = ?"
	dailySummaryBytesSent         = "bytes_sent"
	dailySummaryRequestLength     = "request_length"
)

// compactNodeAccessLogs moves retained ordinary requests older than seven days. Each
// batch is committed independently, so a subsequent run can resume without a cursor.
func (s *gormLogStore) compactNodeAccessLogs(ctx context.Context, now, expiry time.Time) (int64, error) {
	before := now.Add(-nodeAccessDetailRetention)
	if !expiry.Before(before) {
		return 0, nil
	}

	var compacted int64
	for {
		n, err := s.compactNodeAccessLogBatch(ctx, expiry, before, nodeAccessCompactionBatchSize)
		if err != nil {
			return compacted, err
		}
		compacted += n
		if n < nodeAccessCompactionBatchSize {
			return compacted, nil
		}
	}
}

func (s *gormLogStore) compactNodeAccessLogBatch(ctx context.Context, since, before time.Time, limit int) (int64, error) {
	if err := s.ensureWritable(ctx); err != nil {
		return 0, err
	}
	var removed []compactionRow
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if isPostgresDialect(tx) {
			// Serialize batches with the switch task's UPDATE of this seeded marker.
			// SQLite obtains its write lock with DELETE, the first statement in its transaction.
			var marker model.SystemConfig
			err := tx.Select("value").Clauses(clause.Locking{Strength: "UPDATE"}).Where("key = ?", logMigrationKey).Take(&marker).Error
			if err != nil {
				return fmt.Errorf("lock log database migration marker: %w", err)
			}
			if marker.Value == "migrating" {
				return ErrMigrating
			}
		}

		deleteSQL, args := nodeAccessCompactionDelete(tx, since.UTC(), before.UTC(), limit)
		// RETURNING supplies exactly the deleted rows, including the timestamp in the
		// PostgreSQL composite key. A failed upsert rolls the deletion back as well.
		if err := tx.Raw(deleteSQL, args...).Scan(&removed).Error; err != nil {
			return fmt.Errorf("take node access detail batch: %w", err)
		}
		if len(removed) == 0 {
			return nil
		}
		groups, err := summarizeNodeAccessLogBatch(removed)
		if err != nil {
			return err
		}
		return upsertNodeAccessLogDailySummaries(tx, groups)
	})
	if err != nil {
		return 0, err
	}
	return int64(len(removed)), nil
}

func nodeAccessCompactionDelete(tx *gorm.DB, since, before time.Time, limit int) (string, []any) {
	table := analyticsmodel.NodeAccessLog{}.TableName()
	configs := model.SystemConfig{}.TableName()
	lower, args := rawAccessLogTimeBound(tx, ">=", since)
	upper, upperArgs := rawAccessLogTimeBound(tx, "<", before)
	filter := lower + " AND " + upper + ` AND waf_action = '' AND waf_audit = ''
		AND NOT EXISTS (SELECT 1 FROM ` + configs + `
			WHERE (key = ? AND value = 'migrating') OR (key = ? AND value = 'clickhouse'))`
	args = append(append(args, upperArgs...), logMigrationKey, logDatabaseKey, limit)
	order := " ORDER BY logged_at, id LIMIT ?"
	if isPostgresDialect(tx) {
		// The outer time bounds also enable pruning on the partitioned DELETE target.
		return `WITH picked AS (SELECT id AS picked_id, logged_at AS picked_at FROM ` + table + ` WHERE ` + filter + order + ` FOR UPDATE)
			DELETE FROM ` + table + ` AS raw USING picked
			WHERE raw.id = picked_id AND raw.logged_at = picked_at AND raw.logged_at >= ? AND raw.logged_at < ?
			RETURNING ` + compactionProjection, append(args, since, before)
	}
	return `DELETE FROM ` + table + ` WHERE id IN (SELECT id FROM ` + table + ` WHERE ` + filter + order + `)
		RETURNING ` + compactionProjection, args
}

type compactionRow struct {
	LoggedAt      time.Time
	NodeID        string
	RemoteAddr    string
	Host          string
	StatusCode    int32
	Region        string
	CacheStatus   string
	BytesSent     int64
	RequestLength int64
}

func summarizeNodeAccessLogBatch(rows []compactionRow) ([]analyticsmodel.NodeAccessLogDailySummary, error) {
	groups := make([]analyticsmodel.NodeAccessLogDailySummary, 0, len(rows))
	indices := make(map[analyticsmodel.NodeAccessLogDailyKey]int, len(rows))
	for _, r := range rows {
		logged := r.LoggedAt.UTC()
		key := analyticsmodel.NodeAccessLogDailyKey{
			DayStart: logged.Truncate(dayDuration).Unix(), NodeID: r.NodeID, RemoteAddr: r.RemoteAddr,
			Host: r.Host, StatusCode: r.StatusCode, Region: r.Region, CacheStatus: r.CacheStatus,
		}
		i, exists := indices[key]
		if !exists {
			i = len(groups)
			indices[key] = i
			groups = append(groups, analyticsmodel.NodeAccessLogDailySummary{NodeAccessLogDailyKey: key})
		}
		g := &groups[i]
		if r.BytesSent < 0 || r.RequestLength < 0 || g.BytesSent > math.MaxInt64-r.BytesSent || g.RequestLength > math.MaxInt64-r.RequestLength {
			return nil, fmt.Errorf("node access log daily byte total out of range for UTC day %s", logged.Format(time.DateOnly))
		}
		g.RequestCount++
		g.BytesSent += r.BytesSent
		g.RequestLength += r.RequestLength
		if logged.After(g.LastLoggedAt) {
			g.LastLoggedAt = logged
		}
	}
	return groups, nil
}

func (s *gormLogStore) deleteNodeAccessBefore(ctx context.Context, nodeID *string, cutoff time.Time) (int64, error) {
	cutoff = cutoff.UTC()
	table := analyticsmodel.NodeAccessLog{}.TableName()
	key := "id"
	targetCondition := ""
	bound, args := rawAccessLogTimeBound(s.db, "<", cutoff)
	if isPostgresDialect(s.db) {
		// Keep the DELETE target eligible for partition pruning as well.
		key = "id, logged_at"
		targetCondition = "logged_at < ? AND "
		args = append([]any{cutoff}, args...)
	}
	query := `DELETE FROM ` + table + ` WHERE ` + targetCondition + `(` + key + `) IN (
		SELECT ` + key + ` FROM ` + table + ` WHERE ` + bound
	if nodeID != nil {
		query += nodeAccessDeleteNodeFilter
		args = append(args, *nodeID)
	}
	query += " ORDER BY logged_at, id LIMIT ?)"
	raw, err := s.deleteNodeAccessBatches(ctx, query, args)
	if err != nil {
		return raw, err
	}
	archived, err := s.deleteNodeAccessArchiveBefore(ctx, nodeID, cutoff)
	return raw + archived, err
}

func (s *gormLogStore) deleteNodeAccessArchiveBefore(ctx context.Context, nodeID *string, cutoff time.Time) (int64, error) {
	cutoff = cutoff.UTC()
	table := analyticsmodel.NodeAccessLogDailySummary{}.TableName()
	// The last event controls expiry: a partial boundary day cannot be split,
	// and we must not discard requests that are still within retention.
	query := `DELETE FROM ` + table + ` WHERE last_logged_at < ? AND (` + dailySummaryKeyColumns + `) IN (
		SELECT ` + dailySummaryKeyColumns + ` FROM ` + table + ` WHERE day_start <= ? AND last_logged_at < ?`
	args := []any{cutoff, cutoff.Truncate(dayDuration).Unix(), cutoff}
	if nodeID != nil {
		query += nodeAccessDeleteNodeFilter
		args = append(args, *nodeID)
	}
	query += " ORDER BY " + dailySummaryKeyColumns + " LIMIT ?)"
	return s.deleteNodeAccessBatches(ctx, query, args)
}

func (s *gormLogStore) deleteNodeAccessBatches(ctx context.Context, query string, args []any) (int64, error) {
	args = append(args, nodeAccessCompactionBatchSize)
	var deleted int64
	for {
		if err := s.ensureWritable(ctx); err != nil {
			return deleted, err
		}
		res := s.db.WithContext(ctx).Exec(query, args...)
		if res.Error != nil {
			return deleted, res.Error
		}
		deleted += res.RowsAffected
		if res.RowsAffected < nodeAccessCompactionBatchSize {
			return deleted, nil
		}
	}
}

func upsertNodeAccessLogDailySummaries(tx *gorm.DB, groups []analyticsmodel.NodeAccessLogDailySummary) error {
	t := analyticsmodel.NodeAccessLogDailySummary{}.TableName()
	err := tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "day_start"}, {Name: "node_id"}, {Name: "remote_addr"}, {Name: "host"},
			{Name: "status_code"}, {Name: "region"}, {Name: "cache_status"}},
		DoUpdates: clause.Assignments(map[string]any{
			"last_logged_at":          gorm.Expr("CASE WHEN excluded.last_logged_at > " + t + ".last_logged_at THEN excluded.last_logged_at ELSE " + t + ".last_logged_at END"),
			"request_count":           gorm.Expr(t + ".request_count + excluded.request_count"),
			dailySummaryBytesSent:     gorm.Expr(t + ".bytes_sent + excluded.bytes_sent"),
			dailySummaryRequestLength: gorm.Expr(t + ".request_length + excluded.request_length"),
		}),
	}).CreateInBatches(groups, insertBatchSize).Error
	if err != nil {
		return fmt.Errorf("upsert daily node access log summaries: %w", err)
	}
	return nil
}
