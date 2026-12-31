// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package logstore

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Rain-kl/OpenFlare/internal/model"
	analyticsmodel "github.com/Rain-kl/OpenFlare/internal/model/analytics"
)

func (s *clickhouseLogStore) NodePerformanceBuckets(ctx context.Context, query model.OpenFlareAccessLogQuery, bucketSeconds int64) ([]analyticsmodel.NodeAccessLogPerformanceBucket, error) {
	if bucketSeconds <= 0 {
		return nil, fmt.Errorf("bucketSeconds must be positive")
	}
	conn, err := chConn()
	if err != nil {
		return nil, err
	}
	clause, args := buildCHNodeAccessLogFilterClause(toNodeAccessLogFilter(query))
	bucketExpr := chNodeAccessLogBucketEpochExpr(bucketSeconds)
	sql := fmt.Sprintf(`
SELECT
	node_id,
	%s AS bucket_epoch,
	count() AS request_count,
	countIf(status_code >= 400 AND status_code < 500) AS status_4xx_count,
	countIf(status_code >= 500) AS status_5xx_count,
	sumIf(toFloat64(request_time_ms), request_time_ms > 0) AS latency_sum_ms,
	countIf(request_time_ms > 0) AS latency_count,
	sumIf(toFloat64(tcp_rtt_us), tcp_rtt_us > 0) AS tcp_rtt_us_sum,
	countIf(tcp_rtt_us > 0) AS tcp_rtt_count,
	sumIf(toFloat64(origin_tcp_rtt_us), origin_tcp_rtt_us > 0) AS origin_tcp_rtt_us_sum,
	countIf(origin_tcp_rtt_us > 0) AS origin_tcp_rtt_count
FROM %s
WHERE %s AND node_id != ''
GROUP BY node_id, bucket_epoch
ORDER BY bucket_epoch ASC, node_id ASC`, bucketExpr, analyticsmodel.NodeAccessLog{}.TableName(), clause)
	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("node performance buckets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []analyticsmodel.NodeAccessLogPerformanceBucket
	for rows.Next() {
		var (
			nodeID                                                                                     string
			bucketEpoch                                                                                int64
			requestCount, status4xxCount, status5xxCount, latencyCount, tcpRTTCount, originTCPRTTCount uint64
			latencySumMs, tcpRTTUsSum, originTCPRTTUsSum                                               float64
		)
		if err := rows.Scan(&nodeID, &bucketEpoch, &requestCount, &status4xxCount, &status5xxCount, &latencySumMs, &latencyCount, &tcpRTTUsSum, &tcpRTTCount, &originTCPRTTUsSum, &originTCPRTTCount); err != nil {
			return nil, fmt.Errorf("scan node performance bucket: %w", err)
		}
		out = append(out, analyticsmodel.NodeAccessLogPerformanceBucket{
			NodeID:            nodeID,
			BucketEpoch:       bucketEpoch,
			RequestCount:      safeInt64Count(requestCount),
			Status4xxCount:    safeInt64Count(status4xxCount),
			Status5xxCount:    safeInt64Count(status5xxCount),
			LatencySumMs:      latencySumMs,
			LatencyCount:      safeInt64Count(latencyCount),
			TCPRTTUsSum:       tcpRTTUsSum,
			TCPRTTCount:       safeInt64Count(tcpRTTCount),
			OriginTCPRTTUsSum: originTCPRTTUsSum,
			OriginTCPRTTCount: safeInt64Count(originTCPRTTCount),
		})
	}
	return out, rows.Err()
}

func (s *clickhouseLogStore) LatencyQuantiles(ctx context.Context, query model.OpenFlareAccessLogQuery, bucketSeconds int64) (analyticsmodel.NodeAccessLogLatencyQuantiles, error) {
	result := newLatencyQuantiles()
	if bucketSeconds <= 0 {
		return result, fmt.Errorf("bucketSeconds must be positive")
	}
	conn, err := chConn()
	if err != nil {
		return result, err
	}
	clause, args := buildCHNodeAccessLogFilterClause(toNodeAccessLogFilter(query))
	sql := fmt.Sprintf(`
SELECT node_id, %s AS bucket_epoch, grouping(node_id), grouping(bucket_epoch),
       countIf(request_time_ms > 0), quantileTDigestIf(0.95)(toFloat64(request_time_ms), request_time_ms > 0),
       countIf(tcp_rtt_us > 0), quantileTDigestIf(0.95)(toFloat64(tcp_rtt_us), tcp_rtt_us > 0),
       countIf(origin_tcp_rtt_us > 0), quantileTDigestIf(0.95)(toFloat64(origin_tcp_rtt_us), origin_tcp_rtt_us > 0)
FROM %s
WHERE %s AND node_id != '' AND (request_time_ms > 0 OR tcp_rtt_us > 0 OR origin_tcp_rtt_us > 0)
GROUP BY GROUPING SETS ((), (bucket_epoch), (node_id))
SETTINGS group_by_use_nulls = 0`, chNodeAccessLogBucketEpochExpr(bucketSeconds), analyticsmodel.NodeAccessLog{}.TableName(), clause)
	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		return result, fmt.Errorf("query node latency quantiles: %w", err)
	}
	defer func() { _ = rows.Close() }()

	metrics := [...]struct {
		count    uint64
		value    float64
		scale    float64
		overall  **float64
		byBucket map[int64]float64
		byNode   map[string]float64
	}{
		{scale: 1, overall: &result.Overall, byBucket: result.ByBucket, byNode: result.ByNode},
		{scale: microsecondsPerMilli, overall: &result.EdgeRTTOverall, byBucket: result.EdgeRTTByBucket, byNode: result.EdgeRTTByNode},
		{scale: microsecondsPerMilli, overall: &result.OriginRTTOverall, byBucket: result.OriginRTTByBucket, byNode: result.OriginRTTByNode},
	}
	for rows.Next() {
		var nodeID string
		var bucketEpoch int64
		var noNode, noBucket uint64
		if err := rows.Scan(&nodeID, &bucketEpoch, &noNode, &noBucket,
			&metrics[0].count, &metrics[0].value,
			&metrics[1].count, &metrics[1].value,
			&metrics[2].count, &metrics[2].value,
		); err != nil {
			return result, fmt.Errorf("scan node latency quantiles: %w", err)
		}
		for _, metric := range metrics {
			if metric.count == 0 || math.IsNaN(metric.value) || math.IsInf(metric.value, 0) {
				continue
			}
			value := metric.value / metric.scale
			switch {
			case noNode == 0:
				metric.byNode[nodeID] = value
			case noBucket == 0:
				metric.byBucket[bucketEpoch] = value
			default:
				*metric.overall = &value
			}
		}
	}
	return result, rows.Err()
}

func (s *clickhouseLogStore) NodeMetricBuckets(ctx context.Context, nodeIDs []string, since, until time.Time, bucketSeconds int64) ([]analyticsmodel.NodeMetricPerformanceBucket, error) {
	if len(nodeIDs) == 0 || bucketSeconds <= 0 {
		return nil, nil
	}
	conn, err := chConn()
	if err != nil {
		return nil, err
	}
	const timeBoundArgsCount = 2
	placeholders := make([]string, len(nodeIDs))
	args := make([]any, 0, len(nodeIDs)+timeBoundArgsCount)
	for i, id := range nodeIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	parts := []string{"node_id IN (" + strings.Join(placeholders, ", ") + ")"}
	if !since.IsZero() {
		parts = append(parts, "captured_at >= ?")
		args = append(args, since.UTC())
	}
	if !until.IsZero() {
		parts = append(parts, "captured_at <= ?")
		args = append(args, until.UTC())
	}
	bucketExpr := fmt.Sprintf("toInt64(intDiv(toUnixTimestamp(captured_at), %d) * %d)", bucketSeconds, bucketSeconds)
	sql := fmt.Sprintf(`
SELECT
	node_id,
	%s AS bucket_epoch,
	count() AS sample_count,
	sum(toFloat64(cpu)) AS cpu_sum,
	count() AS cpu_count,
	sumIf(toFloat64(ram) * 100.0 / toFloat64(ram_total), ram_total > 0) AS memory_ratio_sum,
	countIf(ram_total > 0) AS memory_ratio_count,
	sumIf(toFloat64(disk) * 100.0 / toFloat64(disk_total), disk_total > 0) AS storage_ratio_sum,
	countIf(disk_total > 0) AS storage_ratio_count
FROM %s
WHERE %s
GROUP BY node_id, bucket_epoch
ORDER BY bucket_epoch ASC, node_id ASC`, bucketExpr, analyticsmodel.NodeMetricSnapshot{}.TableName(), strings.Join(parts, " AND "))
	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("node metric buckets: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []analyticsmodel.NodeMetricPerformanceBucket
	for rows.Next() {
		var (
			nodeID                                        string
			bucketEpoch                                   int64
			sampleCount, cpuCount, memCount, storageCount uint64
			cpuSum, memoryRatioSum, storageRatioSum       float64
		)
		if err := rows.Scan(&nodeID, &bucketEpoch, &sampleCount, &cpuSum, &cpuCount, &memoryRatioSum, &memCount, &storageRatioSum, &storageCount); err != nil {
			return nil, fmt.Errorf("scan node metric bucket: %w", err)
		}
		out = append(out, analyticsmodel.NodeMetricPerformanceBucket{
			NodeID:            nodeID,
			BucketEpoch:       bucketEpoch,
			SampleCount:       safeInt64Count(sampleCount),
			CPUSum:            cpuSum,
			CPUCount:          safeInt64Count(cpuCount),
			MemoryRatioSum:    memoryRatioSum,
			MemoryRatioCount:  safeInt64Count(memCount),
			StorageRatioSum:   storageRatioSum,
			StorageRatioCount: safeInt64Count(storageCount),
		})
	}
	return out, rows.Err()
}
