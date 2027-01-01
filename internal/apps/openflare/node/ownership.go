// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package node

import (
	"context"

	ofws "github.com/Rain-kl/OpenFlare/internal/apps/openflare/websocket"
	"github.com/Rain-kl/OpenFlare/internal/controlplane/identity"
	cpnode "github.com/Rain-kl/OpenFlare/internal/controlplane/node"
	cptunnel "github.com/Rain-kl/OpenFlare/internal/controlplane/tunnel"
	db "github.com/Rain-kl/OpenFlare/internal/infra/persistence"
	"github.com/Rain-kl/OpenFlare/pkg/logger"
	"gorm.io/gorm"
)

// RepairNodeOwners retries the original upgrade rule for nodes left unassigned.
func RepairNodeOwners(ctx context.Context) error {
	var ownerID uint64
	var assigned int64
	err := cptunnel.WithTunnelPortLock(func() error {
		return db.WithinTx(ctx, func(ctx context.Context) error {
			var err error
			ownerID, err = identity.SingleActiveAdminID(ctx)
			if err != nil || ownerID == 0 {
				return err
			}
			nodes, err := cpnode.ListUnownedNodes(ctx)
			if err != nil {
				return err
			}
			ids, err := assignableNodeIDs(ctx, ownerID, nodes)
			if err != nil {
				return err
			}
			assigned, err = cpnode.AssignUnownedNodes(ctx, ownerID, ids)
			return err
		})
	})
	if err == nil && assigned > 0 {
		logger.InfoF(ctx, "[Node] assigned %d unowned nodes to administrator %d", assigned, ownerID)
		ofws.NotifyAgentConfigChanged(ctx)
	}
	return err
}

func assignableNodeIDs(ctx context.Context, ownerID uint64, nodes []cpnode.OpenFlareNode) ([]uint, error) {
	// Discovered nodes usually share the same listeners. Read each set of reservations once.
	reservations := make(map[cptunnel.EdgeListener][]cptunnel.OwnerTunnelServicePortScope)
	ids := make([]uint, 0, len(nodes))
nextNode:
	for i := range nodes {
		node := &nodes[i]
		for _, port := range cptunnel.EdgeListeners(node) {
			services, ok := reservations[port]
			if !ok {
				var err error
				services, err = cptunnel.ListEnabledOwnerTunnelServicesByPort(ctx, ownerID, port.Protocol, port.Port, 0)
				if err != nil {
					return nil, err
				}
				reservations[port] = services
			}
			conflict, err := cptunnel.EdgeHasRegionConflictWithServices(ctx, ownerID, node, services)
			if err != nil {
				return nil, err
			}
			if conflict {
				logger.WarnF(ctx, "[Node] skipped ownership assignment for node %d: %s port %d in use", node.ID, port.Protocol, port.Port)
				continue nextNode
			}
		}
		ids = append(ids, node.ID)
	}
	return ids, nil
}

func claimNode(ctx context.Context, ownerID uint64, id uint, expectedUsername string) error {
	err := cptunnel.WithTunnelPortLock(func() error {
		return db.WithinTx(ctx, func(ctx context.Context) error {
			user, err := identity.GetActiveUserByID(ctx, ownerID)
			if err != nil {
				return err
			}
			if !user.IsAdmin || user.Username == "system" {
				return gorm.ErrRecordNotFound
			}
			if user.Username != expectedUsername {
				return newConflictError(errNodeClaimAccountChanged)
			}
			node, err := cpnode.GetNodeByID(ctx, id)
			if err != nil {
				return err
			}
			if node.OwnerUserID != 0 {
				return newConflictError(errNodeAlreadyOwned)
			}
			ids, err := assignableNodeIDs(ctx, ownerID, []cpnode.OpenFlareNode{*node})
			if err != nil {
				return err
			}
			if len(ids) == 0 {
				return newConflictError(errTunnelIngressPortConflict)
			}
			count, err := cpnode.AssignUnownedNodes(ctx, ownerID, ids)
			if err == nil && count == 0 {
				return newConflictError(errNodeAlreadyOwned)
			}
			return err
		})
	})
	if err == nil {
		ofws.NotifyAgentConfigChanged(ctx)
	}
	return err
}
