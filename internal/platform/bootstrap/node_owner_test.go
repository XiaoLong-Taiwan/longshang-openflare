// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package bootstrap

import (
	"context"
	"testing"

	"github.com/Rain-kl/OpenFlare/internal/controlplane/identity"
	cpnode "github.com/Rain-kl/OpenFlare/internal/controlplane/node"
	"github.com/Rain-kl/OpenFlare/internal/testhelper"
	"github.com/Rain-kl/OpenFlare/internal/testhelper/testdb"
	"github.com/Rain-kl/OpenFlare/internal/testhelper/testdb/fixtures"
	"github.com/stretchr/testify/require"
)

func TestAPIStartupRepairsUnownedNode(t *testing.T) {
	ResetInitRuntimeOnceForTest()
	t.Cleanup(ResetInitRuntimeOnceForTest)
	_, _, cleanup := testhelper.SetupTestEnvironment(t)
	t.Cleanup(cleanup)
	conn := testdb.OpenMigratedSQLite(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer func() {
		cancel()
		Stop(context.Background())
	}()

	owner, err := identity.SingleActiveAdminID(ctx)
	require.NoError(t, err)
	require.NotZero(t, owner)
	edge := fixtures.OpenFlareNode{NodeID: "legacy-edge", Name: "edge", AccessToken: "existing-token", TunnelIngressPort: cpnode.DefaultTunnelIngressPort}
	require.NoError(t, conn.Create(&edge).Error)
	RegisterPushDomainEvents()
	Init(ctx, Options{API: true})

	got, err := cpnode.GetNodeByAccessToken(ctx, edge.AccessToken)
	require.NoError(t, err)
	require.Equal(t, edge.ID, got.ID)
	require.Equal(t, edge.NodeID, got.NodeID)
	require.Equal(t, owner, got.OwnerUserID)
}
