// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"slices"

	db "github.com/Rain-kl/OpenFlare/internal/infra/persistence"
	"gorm.io/gorm/clause"
)

// InsertDiscoveredEdge persists the initial identity and heartbeat facts.
func InsertDiscoveredEdge(ctx context.Context, ownerID uint64, nodeID, accessToken string, runtime RuntimeState, retryable bool) (uint, bool, error) {
	conn := db.DB(ctx)
	if conn == nil {
		return 0, false, db.ErrDatabaseNotInitialized
	}
	record := openFlareNodeRow{
		OwnerUserID: ownerID, NodeID: nodeID, AccessToken: accessToken, NodeType: OpenFlareEdgeNodeType,
		Name: runtime.Name, IP: runtime.IP, ASN: runtime.ASN, ASNOrg: runtime.ASNOrg,
		GeoName: runtime.GeoName, GeoSource: runtime.GeoSource, GeoLatitude: runtime.GeoLatitude, GeoLongitude: runtime.GeoLongitude,
		Engine: runtime.Engine, Version: runtime.Version, ExtVersion: runtime.ExtVersion,
		ContractVersion: runtime.ContractVersion, CapabilitiesJSON: runtime.CapabilitiesJSON,
		HostFingerprint: runtime.HostFingerprint, ComputeInvokeSocket: runtime.ComputeInvokeSocket,
		OFCPeerPort: runtime.OFCPeerPort, OFCPeerCertificate: runtime.OFCPeerCertificate,
		OFCPeerLinksJSON: runtime.OFCPeerLinksJSON, OFCPeerLinksAt: runtime.OFCPeerLinksAt,
		TunnelIngressLivePort: runtime.TunnelIngressLivePort,
		Status:                runtime.Status, EdgeStatus: runtime.EdgeStatus, EdgeMessage: runtime.EdgeMessage,
		EdgeConnections: runtime.EdgeConnections, CurrentVersion: runtime.CurrentVersion,
		LastError: runtime.LastError, LastSeenAt: runtime.LastSeenAt,
		UpdateRequested: runtime.UpdateRequested, UpdateChannel: runtime.UpdateChannel, UpdateTag: runtime.UpdateTag,
		RestartEdgeRequested: runtime.RestartEdgeRequested,
		ComputeCapacityJSON:  runtime.ComputeCapacityJSON, ComputeCapacityAt: runtime.ComputeCapacityAt,
	}
	if retryable {
		conn = conn.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: columnNodeID}}, DoNothing: true})
	}
	result := conn.Create(&record)
	return record.ID, result.RowsAffected != 0, result.Error
}

// SetDefaultTunnelIngress records the port after the caller checked service reservations.
func SetDefaultTunnelIngress(ctx context.Context, id uint) error {
	return db.DB(ctx).Model(&openFlareNodeRow{}).Where("id = ?", id).
		UpdateColumn("tunnel_ingress_port", DefaultTunnelIngressPort).Error
}

// ListUnownedNodes reads only the identity and listener fields needed for ownership checks.
func ListUnownedNodes(ctx context.Context) ([]OpenFlareNode, error) {
	conn := db.DB(ctx)
	if conn == nil {
		return nil, db.ErrDatabaseNotInitialized
	}
	var nodes []OpenFlareNode
	err := conn.Model(&openFlareNodeRow{}).
		Select("id, node_id, node_type, tunnel_ingress_port, ofc_peer_listen_port").
		Where("owner_user_id = 0").Order("id").Find(&nodes).Error
	return nodes, err
}

// AssignUnownedNodes updates only nodes that are still unassigned at write time.
func AssignUnownedNodes(ctx context.Context, ownerID uint64, ids []uint) (int64, error) {
	conn := db.DB(ctx)
	if conn == nil {
		return 0, db.ErrDatabaseNotInitialized
	}
	const batchSize = 500
	var count int64
	for batch := range slices.Chunk(ids, batchSize) {
		result := conn.Model(&openFlareNodeRow{}).
			Where("id IN ? AND owner_user_id = 0", batch).
			UpdateColumn("owner_user_id", ownerID)
		if result.Error != nil {
			return 0, result.Error
		}
		count += result.RowsAffected
	}
	return count, nil
}
