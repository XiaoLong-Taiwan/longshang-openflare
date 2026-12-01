// Copyright 2026 Arctel.net
// SPDX-License-Identifier: Apache-2.0

package repository

import (
	"context"
	"testing"

	db "github.com/Rain-kl/Wavelet/internal/infra/persistence"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMaintainPrimaryStorageSkipsSQLiteWithoutIncrementalAutoVacuum(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := database.DB()
	require.NoError(t, err)
	connection.SetMaxOpenConns(1)

	db.SetDB(database)
	t.Cleanup(func() {
		db.SetDB(nil)
		_ = connection.Close()
	})

	stats, err := MaintainPrimaryStorage(context.Background())
	require.NoError(t, err)
	require.True(t, stats.Skipped)
	require.False(t, stats.Supported)
}
