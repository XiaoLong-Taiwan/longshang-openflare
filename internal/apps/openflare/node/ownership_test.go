// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package node

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Rain-kl/OpenFlare/internal/apps/admin"
	"github.com/Rain-kl/OpenFlare/internal/apps/oauth"
	"github.com/Rain-kl/OpenFlare/internal/controlplane/identity"
	cpnode "github.com/Rain-kl/OpenFlare/internal/controlplane/node"
	"github.com/Rain-kl/OpenFlare/internal/testhelper"
	"github.com/Rain-kl/OpenFlare/internal/testhelper/testdb"
	"github.com/Rain-kl/OpenFlare/internal/testhelper/testdb/fixtures"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRepairNodeOwners(t *testing.T) {
	testdb.ForEachMigratedDB(t, func(t *testing.T, _ string, conn *gorm.DB) {
		ctx := t.Context()
		now := time.Now().UTC()
		nodes := []fixtures.OpenFlareNode{
			{NodeID: "edge", Name: "Edge", AccessToken: "test-edge", OFCPeerPort: 19943, TunnelIngressPort: 19944, LastSeenAt: &now},
			{NodeID: "offline", Name: "Offline", AccessToken: "test-compute", NodeType: cpnode.ComputeNodeType},
			{NodeID: "owned", Name: "Owned", AccessToken: "test-owned", OwnerUserID: 42},
		}
		require.NoError(t, conn.Create(&nodes).Error)
		require.NoError(t, conn.Model(&fixtures.User{}).Where("username = ?", "system").Update("is_admin", true).Error)
		require.NoError(t, conn.Model(&fixtures.User{}).Where("username = ?", "admin").Update("is_active", false).Error)
		require.NoError(t, RepairNodeOwners(ctx))
		edge, err := cpnode.GetNodeByAccessToken(ctx, nodes[0].AccessToken)
		require.NoError(t, err)
		require.Zero(t, edge.OwnerUserID)

		owner := fixtures.User{ID: 73, Username: "operator", IsAdmin: true, IsActive: true}
		require.NoError(t, conn.Create(&owner).Error)
		require.NoError(t, RepairNodeOwners(ctx))
		require.NoError(t, RepairNodeOwners(ctx))
		for i, expected := range []uint64{owner.ID, owner.ID, 42} {
			got, err := cpnode.GetNodeByAccessToken(ctx, nodes[i].AccessToken)
			require.NoError(t, err)
			require.Equal(t, nodes[i].ID, got.ID)
			require.Equal(t, nodes[i].NodeID, got.NodeID)
			require.Equal(t, expected, got.OwnerUserID)
			require.Equal(t, nodes[i].TunnelIngressPort, got.TunnelIngressPort)
		}
		peers, err := cpnode.ListMeshNodes(ctx, cpnode.OFCScope{OwnerUserID: owner.ID}, now.Add(-time.Minute), 10)
		require.NoError(t, err)
		require.Len(t, peers, 1)
		require.Equal(t, edge.NodeID, peers[0].NodeID)
	})
}

func TestClaimNodeRequiresExplicitAdminAndPreservesOtherNodes(t *testing.T) {
	testdb.ForEachMigratedDB(t, func(t *testing.T, _ string, conn *gorm.DB) {
		ctx := t.Context()
		operator := fixtures.User{ID: 73, Username: "operator", IsAdmin: true, IsActive: true}
		require.NoError(t, conn.Create(&operator).Error)
		nodes := []fixtures.OpenFlareNode{
			{NodeID: "edge", Name: "Edge", AccessToken: "first"},
			{NodeID: "other", Name: "Other", AccessToken: "second"},
		}
		require.NoError(t, conn.Create(&nodes).Error)
		require.NoError(t, RepairNodeOwners(ctx))
		user := &identity.User{ID: operator.ID, IsActive: true}
		router := testhelper.NewTestGinEngine()
		router.POST("/nodes/:id/claim", func(c *gin.Context) {
			oauth.SetToContext(c, oauth.UserObjKey, user)
		}, admin.LoginAdminRequired(), oauth.DisallowTokenAuth(), ClaimNodeHandler)
		path := fmt.Sprintf("/nodes/%d/claim", nodes[0].ID)
		require.Equal(t, http.StatusNotFound, doNodeRequest(router, http.MethodPost, path, nil).Code)
		user.IsAdmin = true
		require.Equal(t, http.StatusBadRequest, doNodeRequest(router, http.MethodPost, "/nodes/0/claim", nil).Code)
		require.Equal(t, http.StatusBadRequest, doNodeRequest(router, http.MethodPost, path, nil).Code)
		body := map[string]string{"expected_username": operator.Username, "owner_user_id": "1"}
		require.Equal(t, http.StatusNotFound, doNodeRequest(router, http.MethodPost, "/nodes/9999/claim", body).Code)
		res := doNodeRequest(router, http.MethodPost, path, claimNodeInput{ExpectedUsername: "admin"})
		require.Equal(t, http.StatusConflict, res.Code)
		require.Contains(t, res.Body.String(), errNodeClaimAccountChanged)
		res = doNodeRequest(router, http.MethodPost, path, body)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		user.ID = 1
		res = doNodeRequest(router, http.MethodPost, path, claimNodeInput{ExpectedUsername: "admin"})
		require.Equal(t, http.StatusConflict, res.Code)
		require.Contains(t, res.Body.String(), errNodeAlreadyOwned)
		// A repair on another API instance may still hold the pre-claim selection.
		count, err := cpnode.AssignUnownedNodes(ctx, user.ID, []uint{nodes[0].ID})
		require.NoError(t, err)
		require.Zero(t, count)
		first, err := cpnode.GetNodeByAccessToken(ctx, nodes[0].AccessToken)
		require.NoError(t, err)
		require.Equal(t, operator.ID, first.OwnerUserID)
		other, err := cpnode.GetNodeByAccessToken(ctx, nodes[1].AccessToken)
		require.NoError(t, err)
		require.Zero(t, other.OwnerUserID)
	})
}

func TestRepairNodeOwnersSkipsOnlyConflictingIngress(t *testing.T) {
	testdb.ForEachMigratedDB(t, func(t *testing.T, _ string, conn *gorm.DB) {
		ctx := t.Context()
		ownerID, err := identity.SingleActiveAdminID(ctx)
		require.NoError(t, err)
		main := uint(0)
		tunnel := fixtures.Tunnel{OwnerUserID: ownerID, RegionID: &main, TunnelID: "main", Enabled: true}
		require.NoError(t, conn.Create(&tunnel).Error)
		services := []fixtures.TunnelService{
			{TunnelID: tunnel.ID, Name: "tcp", ServiceType: "tcp", ListenPort: 19944, Enabled: true},
			{TunnelID: tunnel.ID, Name: "udp", ServiceType: "udp", ListenPort: 19945, Enabled: true},
		}
		require.NoError(t, conn.Create(&services).Error)
		nodes := []fixtures.OpenFlareNode{
			{NodeID: "conflict", TunnelIngressPort: 19944},
			{NodeID: "udp-conflict", OFCPeerListenPort: 19945},
			{NodeID: "free", TunnelIngressPort: 19945, OFCPeerListenPort: 19944},
		}
		require.NoError(t, conn.Create(&nodes).Error)
		require.NoError(t, RepairNodeOwners(ctx))
		for _, node := range nodes[:2] {
			require.ErrorContains(t, claimNode(ctx, ownerID, node.ID, "admin"), errTunnelIngressPortConflict)
			blocked, err := cpnode.GetNodeByID(ctx, node.ID)
			require.NoError(t, err)
			require.Zero(t, blocked.OwnerUserID)
			require.Equal(t, node.TunnelIngressPort, blocked.TunnelIngressPort)
			require.Equal(t, node.OFCPeerListenPort, blocked.OFCPeerListenPort)
		}
		free, err := cpnode.GetNodeByID(ctx, nodes[2].ID)
		require.NoError(t, err)
		require.Equal(t, ownerID, free.OwnerUserID)
	})
}
