// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package logstore

import (
	"context"
	"fmt"
	"strings"

	"github.com/Rain-kl/OpenFlare/internal/model"
	analyticsmodel "github.com/Rain-kl/OpenFlare/internal/model/analytics"
)

type overviewRank struct {
	Dimension string
	Value     string
	Count     int64
}

var overviewDimensions = [...]string{
	nodeAccessLogColumnPath,
	nodeAccessLogColumnHost,
	nodeAccessLogColumnRemoteAddr,
	nodeAccessLogColumnStatusCode,
	nodeAccessLogColumnUserAgent,
}

// Materialize SQLite's filtered projection once. Engines with grouping sets
// aggregate the same projection without copying the raw rows to a temp table.
const overviewRankGroups = `
SELECT
    CASE
        WHEN GROUPING(path) = 0 THEN 'path'
        WHEN GROUPING(host) = 0 THEN 'host'
        WHEN GROUPING(remote_addr) = 0 THEN 'remote_addr'
        WHEN GROUPING(status_code) = 0 THEN 'status_code'
        ELSE 'user_agent'
    END AS dimension,
    CASE
        WHEN GROUPING(path) = 0 THEN path
        WHEN GROUPING(host) = 0 THEN host
        WHEN GROUPING(remote_addr) = 0 THEN remote_addr
        WHEN GROUPING(status_code) = 0 THEN status_code
        ELSE user_agent
    END AS value,
    COUNT(*) AS count
FROM filtered
GROUP BY GROUPING SETS ((path), (host), (remote_addr), (status_code), (user_agent))
`

const overviewRankSelect = `
SELECT dimension, value, count
FROM (
    SELECT dimension, value, count,
           row_number() OVER (PARTITION BY dimension ORDER BY count DESC, value ASC) AS pos
    FROM ranks
    %s
) AS ranked
WHERE pos <= CASE WHEN dimension = 'user_agent' THEN ? ELSE ? END
ORDER BY dimension, pos`

func (s *gormLogStore) OverviewValueCounts(ctx context.Context, query model.OpenFlareAccessLogQuery, topLimit, uaLimit int) (map[string][]analyticsmodel.OpenFlareAccessLogValueCount, error) {
	raw := applyNodeAccessLogFilter(s.db.WithContext(ctx).Model(&analyticsmodel.NodeAccessLog{}), toNodeAccessLogFilter(query)).
		Select("path, host, remote_addr, CAST(status_code AS TEXT) AS status_code, user_agent")
	var rows []overviewRank
	if s.db.Name() == "sqlite" {
		parts := make([]string, 0, len(overviewDimensions))
		args := make([]any, 0, len(overviewDimensions)+1)
		args = append(args, raw)
		for _, dimension := range overviewDimensions {
			// The dimension names are fixed above, never user input.
			parts = append(parts, fmt.Sprintf(
				"SELECT * FROM (SELECT '%s' AS dimension, %s AS value, COUNT(*) AS count FROM filtered GROUP BY %s ORDER BY count DESC, value ASC LIMIT ?) AS ranked_%s",
				dimension, dimension, dimension, dimension,
			))
			limit := topLimit
			if dimension == nodeAccessLogColumnUserAgent {
				limit = uaLimit
			}
			args = append(args, limit)
		}
		if err := s.db.WithContext(ctx).Raw("WITH filtered AS MATERIALIZED (?) "+strings.Join(parts, " UNION ALL "), args...).Scan(&rows).Error; err != nil {
			return nil, fmt.Errorf("read SQLite access log rankings: %w", err)
		}
	} else {
		sql := "WITH filtered AS (?), ranks AS (" + overviewRankGroups + ") " + fmt.Sprintf(overviewRankSelect, "")
		if err := s.db.WithContext(ctx).Raw(sql, raw, uaLimit, topLimit).Scan(&rows).Error; err != nil {
			return nil, fmt.Errorf("read PostgreSQL access log rankings: %w", err)
		}
	}
	out := make(map[string][]analyticsmodel.OpenFlareAccessLogValueCount, len(overviewDimensions))
	for _, row := range rows {
		out[row.Dimension] = append(out[row.Dimension], analyticsmodel.OpenFlareAccessLogValueCount{Value: row.Value, Count: row.Count})
	}
	return out, nil
}

func (s *clickhouseLogStore) OverviewValueCounts(ctx context.Context, query model.OpenFlareAccessLogQuery, topLimit, uaLimit int) (map[string][]analyticsmodel.OpenFlareAccessLogValueCount, error) {
	conn, err := chConn()
	if err != nil {
		return nil, err
	}
	clause, args := buildCHNodeAccessLogFilterClause(toNodeAccessLogFilter(query))
	fields := make([]string, 0, len(overviewDimensions))
	for _, dimension := range overviewDimensions {
		expr, _ := chNodeAccessLogValueCountExpr(dimension)
		fields = append(fields, expr+" AS "+dimension)
	}
	sql := fmt.Sprintf("WITH filtered AS (SELECT %s FROM (SELECT path, host, remote_addr, status_code, user_agent FROM %s WHERE %s)), ranks AS (%s) %s SETTINGS group_by_use_nulls = 0",
		strings.Join(fields, ", "), analyticsmodel.NodeAccessLog{}.TableName(), clause,
		overviewRankGroups, fmt.Sprintf(overviewRankSelect, "WHERE value != ''"))
	rows, err := conn.Query(ctx, sql, append(args, uaLimit, topLimit)...)
	if err != nil {
		return nil, fmt.Errorf("read ClickHouse access log rankings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string][]analyticsmodel.OpenFlareAccessLogValueCount, len(overviewDimensions))
	for rows.Next() {
		var dimension, value string
		var count uint64
		if err := rows.Scan(&dimension, &value, &count); err != nil {
			return nil, fmt.Errorf("scan access log ranking: %w", err)
		}
		out[dimension] = append(out[dimension], analyticsmodel.OpenFlareAccessLogValueCount{Value: value, Count: safeInt64Count(count)})
	}
	return out, rows.Err()
}
