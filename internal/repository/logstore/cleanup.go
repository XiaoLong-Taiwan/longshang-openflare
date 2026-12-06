// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package logstore

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	db "github.com/Rain-kl/OpenFlare/internal/infra/persistence"
	"github.com/Rain-kl/OpenFlare/internal/model"
	analyticsmodel "github.com/Rain-kl/OpenFlare/internal/model/analytics"
	"github.com/Rain-kl/OpenFlare/pkg/logger"
)

// CleanupSummary 汇总本次清理结果。
type CleanupSummary struct {
	ActiveDatabase string `json:"active_database"`
	// RetentionDays 节点访问日志保留天数，按日志库读取。
	RetentionDays int `json:"retention_days"`
	// MetricRetentionDays 性能指标（CPU/内存/磁盘/网络）保留天数，三库共用短留存。
	MetricRetentionDays int   `json:"metric_retention_days"`
	Deleted             int64 `json:"deleted"`
	Compacted           int64 `json:"compacted,omitempty"` // 已转为摘要的明细行数，不计入 Deleted。
	// Tables 记录本次清理的物理表简写名（去掉 of_ 前缀，如 node_access_logs 对应
	// of_node_access_logs；CH 侧物理表名相同，简写仅便于状态展示）。
	Tables []string `json:"tables"`
}

// defaultLogRetentionDays 默认日志保留天数（配置缺失/非法时回退）。
const defaultLogRetentionDays = 90

// defaultMetricRetentionDays 默认性能指标保留天数（配置缺失/非法时回退）。
// 性能数据价值衰减快，默认短留存（3 天）。
const defaultMetricRetentionDays = 3

// partitionLeadMonths 清理时确保「当前月 + 未来 2 个月」分区持续存在。
const partitionLeadMonths = 2

// accessLogPartitionTables 按月分区的访问日志表（分区预建/空分区清理共用）。
var accessLogPartitionTables = []string{
	analyticsmodel.NodeAccessLog{}.TableName(),
	analyticsmodel.UserAccessLog{}.TableName(),
}

func readPositiveDaysConfig(ctx context.Context, key string, defaultDays int, label string) int {
	v, err := getConfig(ctx, key)
	if err != nil {
		if !errors.Is(err, errConfigReaderNotWired) {
			logger.ErrorF(ctx, "Failed to read %s retention configuration (key=%s); using default of %d days: %v", label, key, defaultDays, err)
		}
		return defaultDays
	}
	days, perr := strconv.Atoi(v)
	if perr != nil || days <= 0 {
		logger.ErrorF(ctx, "Invalid %s retention configuration (key=%s, value=%q); using default of %d days", label, key, v, defaultDays)
		return defaultDays
	}
	return days
}

// retentionDaysForDatabase 按给定日志库读取保留天数（默认 90）。
func retentionDaysForDatabase(ctx context.Context, dbName string) int {
	key := model.ConfigKeyLogRetentionDaysPostgres
	switch dbName {
	case dbNameSQLite:
		key = model.ConfigKeyLogRetentionDaysSQLite
	case dbNameClickHouse:
		key = model.ConfigKeyLogRetentionDaysClickHouse
	}
	return readPositiveDaysConfig(ctx, key, defaultLogRetentionDays, "log")
}

// metricRetentionDays 读取性能指标保留天数（三库共用，默认 3 天）。
func metricRetentionDays(ctx context.Context) int {
	return readPositiveDaysConfig(ctx, model.ConfigKeyMetricRetentionDays, defaultMetricRetentionDays, "metric")
}

// CleanupExpired 由 system_cleanup 每日调用。节点访问日志按 log_retention_days_* 清理，
// PG/SQLite 将保留期内超过 7 天的普通请求归档。性能指标按 metric_retention_days 清理。
func CleanupExpired(ctx context.Context) (*CleanupSummary, error) {
	var summary *CleanupSummary
	now := time.Now()
	if err := WriteActive(ctx, func(ctx context.Context, s *Store) error {
		var err error
		summary, err = cleanupActiveStore(ctx, s, now)
		return err
	}); err != nil {
		return nil, err
	}
	if summary.ActiveDatabase != dbNameClickHouse {
		cutoff := now.AddDate(0, 0, -summary.RetentionDays)
		var err error
		summary.Compacted, err = compactActiveNodeAccessLogs(ctx, now, cutoff)
		if err != nil {
			return summary, fmt.Errorf("compact node access logs after %d requests: %w", summary.Compacted, err)
		}
	}
	return summary, nil
}

func cleanupActiveStore(ctx context.Context, s *Store, now time.Time) (*CleanupSummary, error) {
	dbName, err := s.Status.ActiveDatabase(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolve active database: %w", err)
	}
	days := retentionDaysForDatabase(ctx, dbName)
	metricDays := metricRetentionDays(ctx)
	cutoff := now.AddDate(0, 0, -days)
	metricCutoff := now.AddDate(0, 0, -metricDays)
	summary := &CleanupSummary{ActiveDatabase: dbName, RetentionDays: days, MetricRetentionDays: metricDays, Tables: []string{}}

	// PG 分区表仅在迁移时预建「当前+2 月」分区，此处确保分区持续存在，
	// 否则跨月后新写入会报 "no partition of relation found"（SQLite/CH 为 no-op）。
	utcNow := now.UTC()
	if err := s.AccessLogs.EnsurePartitions(ctx, utcNow, utcNow.AddDate(0, partitionLeadMonths, 0)); err != nil {
		return nil, fmt.Errorf("ensure partitions: %w", err)
	}

	// 先直接删除完全过期的整月分区（比逐行 DELETE 快几个数量级、无 MVCC/WAL 负担），
	// 再对边界月份执行 DeleteBefore（边界月仍可能含未过期数据，不可整表删）。
	if err := s.AccessLogs.DropExpiredPartitions(ctx, cutoff); err != nil {
		return nil, fmt.Errorf("drop expired partitions: %w", err)
	}

	if err := cleanupTable("node_access_logs", func() (int64, error) {
		return s.AccessLogs.DeleteBefore(ctx, cutoff)
	}, summary); err != nil {
		return nil, err
	}

	if err := cleanupTable("user_access_logs", func() (int64, error) {
		return s.UserAccessLogs.DeleteBefore(ctx, cutoff)
	}, summary); err != nil {
		return nil, err
	}

	// Retained partitions can become empty after compaction. Keep them for late logs and audits.
	if err := s.AccessLogs.DropEmptyPartitions(ctx, cutoff.UTC()); err != nil {
		return nil, fmt.Errorf("drop empty log partitions: %w", err)
	}

	if err := cleanupTable("metric_snapshots", func() (int64, error) {
		return s.Observability.DeleteMetricSnapshotsBefore(ctx, metricCutoff)
	}, summary); err != nil {
		return nil, err
	}
	if err := cleanupTable("ping_records", func() (int64, error) {
		return s.Observability.DeletePingRecordsBefore(ctx, metricCutoff)
	}, summary); err != nil {
		return nil, err
	}
	if err := cleanupTable("network_quality_samples", func() (int64, error) {
		return s.Observability.DeleteNetworkQualitySamplesBefore(ctx, metricCutoff)
	}, summary); err != nil {
		return nil, err
	}
	if err := cleanupTable("dns_metric_snapshots", func() (int64, error) {
		return s.Observability.DeleteDNSMetricSnapshotsBefore(ctx, metricCutoff)
	}, summary); err != nil {
		return nil, err
	}
	if err := cleanupTable("compute_metric_snapshots", func() (int64, error) {
		return s.Observability.DeleteComputeMetricSnapshotsBefore(ctx, metricCutoff)
	}, summary); err != nil {
		return nil, err
	}
	const archive = "node_access_log_daily_summaries"
	if dbName == dbNameClickHouse {
		// Only the local archive stays behind when switching to ClickHouse.
		local := newGormStore(db.DB(ctx))
		local.skipFreeze = true                 // WriteActive already holds the write fence.
		localDB, _ := local.ActiveDatabase(ctx) // Determined by the relational dialect.
		localCutoff := now.AddDate(0, 0, -retentionDaysForDatabase(ctx, localDB))
		if err := cleanupTable(archive, func() (int64, error) {
			return local.deleteNodeAccessArchiveBefore(ctx, nil, localCutoff)
		}, summary); err != nil {
			return nil, err
		}
	} else {
		// DeleteBefore already expired the archive alongside the relational raw logs.
		summary.Tables = append(summary.Tables, archive)
	}
	return summary, nil
}

func cleanupTable(name string, fn func() (int64, error), summary *CleanupSummary) error {
	n, err := fn()
	if err != nil {
		return fmt.Errorf("cleanup %s: %w", name, err)
	}
	summary.Deleted += n
	summary.Tables = append(summary.Tables, name)
	return nil
}

// partitionStatementsRange 生成覆盖 [from, to] 全部月份的两表分区 DDL，
// 幂等 CREATE TABLE IF NOT EXISTS ... PARTITION OF ... FOR VALUES FROM ... TO ...。
// 入参为任意时间点：按各自所在月份生成，含 from 月与 to 月（to 常用 max+1 月兜底）。
func partitionStatementsRange(from, to time.Time) []string {
	var out []string
	start := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(to.Year(), to.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
	for ; start.Before(end); start = start.AddDate(0, 1, 0) {
		monthEnd := start.AddDate(0, 1, 0)
		suffix := start.Format("200601")
		fromDay := start.Format("2006-01-02")
		toDay := monthEnd.Format("2006-01-02")
		for _, table := range accessLogPartitionTables {
			out = append(out, fmt.Sprintf(
				"CREATE TABLE IF NOT EXISTS %s_%s PARTITION OF %s FOR VALUES FROM ('%s') TO ('%s')",
				table, suffix, table, fromDay, toDay))
		}
	}
	return out
}

// partitionNameMonth 解析按月分区表名 <table>_YYYYMM 的所属月份；命名不匹配返回 (零值, false)。
func partitionNameMonth(table, name string) (time.Time, bool) {
	suffix, ok := strings.CutPrefix(name, table+"_")
	if !ok || len(suffix) != 6 {
		return time.Time{}, false
	}
	m, err := time.Parse("200601", suffix)
	if err != nil {
		return time.Time{}, false
	}
	return m, true
}

// dropEligiblePartitionNames 返回 before 月份之前、命名合法的分区表名（是否为空由调用方校验）。
func dropEligiblePartitionNames(table string, names []string, before time.Time) []string {
	beforeMonth := time.Date(before.Year(), before.Month(), 1, 0, 0, 0, 0, time.UTC)
	out := make([]string, 0, len(names))
	for _, name := range names {
		month, ok := partitionNameMonth(table, name)
		if !ok || !month.Before(beforeMonth) {
			continue // 非法命名或当月/未来月分区，必须保留
		}
		out = append(out, name)
	}
	return out
}
