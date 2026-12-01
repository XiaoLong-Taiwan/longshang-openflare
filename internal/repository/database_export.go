// Copyright 2026 Arctel.net
// SPDX-License-Identifier: Apache-2.0

package repository

import (
	"context"
	"errors"
	"fmt"

	db "github.com/Rain-kl/Wavelet/internal/infra/persistence"
)

const primaryStorageVacuumPageLimit = 1000

// PrimaryStorageMaintenanceStats describes bounded local storage maintenance.
type PrimaryStorageMaintenanceStats struct {
	Supported   bool
	Skipped     bool
	PagesBefore int64
	PagesAfter  int64
	PagesFreed  int64
}

// ExportSQLiteSnapshot 生成包含 WAL 中已提交数据的一致性快照，目标文件须不存在或为空。
func ExportSQLiteSnapshot(ctx context.Context, path string) error {
	database := db.DB(ctx)
	if database == nil {
		return errors.New(errDatabaseNotInitialized)
	}
	return database.Exec("VACUUM INTO ?", path).Error
}

// MaintainPrimaryStorage performs bounded SQLite incremental vacuum when enabled.
// PostgreSQL and SQLite databases without incremental auto-vacuum are intentionally skipped.
func MaintainPrimaryStorage(ctx context.Context) (PrimaryStorageMaintenanceStats, error) {
	database := db.DB(ctx)
	if database == nil {
		return PrimaryStorageMaintenanceStats{}, errors.New(errDatabaseNotInitialized)
	}
	if database.Dialector.Name() != "sqlite" {
		return PrimaryStorageMaintenanceStats{Skipped: true}, nil
	}

	var autoVacuum int64
	if err := database.Raw("PRAGMA auto_vacuum").Scan(&autoVacuum).Error; err != nil {
		return PrimaryStorageMaintenanceStats{}, fmt.Errorf("read SQLite auto-vacuum mode: %w", err)
	}
	if autoVacuum != 2 {
		return PrimaryStorageMaintenanceStats{Skipped: true}, nil
	}

	var before int64
	if err := database.Raw("PRAGMA freelist_count").Scan(&before).Error; err != nil {
		return PrimaryStorageMaintenanceStats{}, fmt.Errorf("read SQLite freelist count: %w", err)
	}
	if before == 0 {
		return PrimaryStorageMaintenanceStats{Supported: true}, nil
	}
	if err := database.Exec(fmt.Sprintf("PRAGMA incremental_vacuum(%d)", primaryStorageVacuumPageLimit)).Error; err != nil {
		return PrimaryStorageMaintenanceStats{}, fmt.Errorf("run SQLite incremental vacuum: %w", err)
	}
	var after int64
	if err := database.Raw("PRAGMA freelist_count").Scan(&after).Error; err != nil {
		return PrimaryStorageMaintenanceStats{}, fmt.Errorf("read SQLite freelist count after vacuum: %w", err)
	}
	freed := before - after
	if freed < 0 {
		freed = 0
	}
	return PrimaryStorageMaintenanceStats{Supported: true, PagesBefore: before, PagesAfter: after, PagesFreed: freed}, nil
}
