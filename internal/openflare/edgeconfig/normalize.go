// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package edgeconfig

import (
	"encoding/json"
	"errors"
	"strings"
)

// Upstream and tunnel target protocol values shared between control-plane storage and compiled snapshots.
const (
	UpstreamTypeDirect  = "direct"
	UpstreamTypeTunnel  = "tunnel"
	UpstreamTypePages   = "pages"
	UpstreamTypeCompute = "compute"

	TunnelTargetProtocolHTTP  = "http"
	TunnelTargetProtocolHTTPS = "https"
	TunnelTargetProtocolTCP   = "tcp"
)

// NormalizeUpstreamType maps raw upstream types to supported route modes.
func NormalizeUpstreamType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case UpstreamTypeTunnel:
		return UpstreamTypeTunnel
	case UpstreamTypePages:
		return UpstreamTypePages
	case UpstreamTypeCompute:
		return UpstreamTypeCompute
	default:
		return UpstreamTypeDirect
	}
}

// NormalizeTunnelTargetProtocol maps raw tunnel target protocol values to http, https, or tcp.
func NormalizeTunnelTargetProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case TunnelTargetProtocolHTTPS:
		return TunnelTargetProtocolHTTPS
	case TunnelTargetProtocolTCP:
		return TunnelTargetProtocolTCP
	default:
		return TunnelTargetProtocolHTTP
	}
}

var (
	ErrOriginTimeoutRange = errors.New("origin timeout is outside the allowed range")
	ErrOriginTimeoutOrder = errors.New("total connect timeout is less than connect timeout")
)

// Validate 檢查已設定的回源逾時值及兩個連線逾時值的順序。
func (t *OriginTimeouts) Validate() error {
	if t == nil {
		return nil
	}
	const maxSeconds = 86400
	for _, seconds := range []*int{t.ConnectSeconds, t.TotalConnectSeconds, t.ReadSeconds, t.WriteSeconds, t.IdleSeconds} {
		if seconds != nil && (*seconds < 1 || *seconds > maxSeconds) {
			return ErrOriginTimeoutRange
		}
	}
	if t.ConnectSeconds != nil && t.TotalConnectSeconds != nil && *t.TotalConnectSeconds < *t.ConnectSeconds {
		return ErrOriginTimeoutOrder
	}
	return nil
}

// DecodeStoredOriginTimeouts 解碼已儲存的覆寫值；未設定時回傳 nil。
func DecodeStoredOriginTimeouts(raw string) (*OriginTimeouts, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var timeouts OriginTimeouts
	if err := json.Unmarshal([]byte(raw), &timeouts); err != nil {
		return nil, errors.New("invalid stored origin timeouts")
	}
	if timeouts == (OriginTimeouts{}) {
		return nil, nil
	}
	if err := timeouts.Validate(); err != nil {
		return nil, err
	}
	return &timeouts, nil
}

// DecodeStoredCacheRules parses persisted JSON cache rules, trimming blanks and discarding empty entries.
func DecodeStoredCacheRules(raw string) ([]string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return []string{}, nil
	}
	var rules []string
	if err := json.Unmarshal([]byte(text), &rules); err != nil {
		return nil, errors.New("cache_rules payload is invalid")
	}
	normalized := make([]string, 0, len(rules))
	for _, rule := range rules {
		item := strings.TrimSpace(rule)
		if item == "" {
			continue
		}
		normalized = append(normalized, item)
	}
	return normalized, nil
}

// DecodeStoredUpstreams parses persisted upstream JSON arrays and falls back to fallbackOriginURL when empty.
func DecodeStoredUpstreams(raw, fallbackOriginURL string) ([]string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return DedupeUpstreams(fallbackOriginURL, nil)
	}
	var upstreams []string
	if err := json.Unmarshal([]byte(text), &upstreams); err != nil {
		return nil, errors.New("upstreams payload is invalid")
	}
	return DedupeUpstreams(fallbackOriginURL, upstreams)
}

// DedupeUpstreams trims, deduplicates, and preserves order for persisted route upstream lists.
func DedupeUpstreams(fallbackOriginURL string, upstreams []string) ([]string, error) {
	candidates := upstreams
	if len(candidates) == 0 {
		candidates = []string{fallbackOriginURL}
	}
	normalized := make([]string, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, item := range candidates {
		value := strings.TrimSpace(item)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	if len(normalized) == 0 {
		return nil, errors.New("upstream is required")
	}
	return normalized, nil
}

// DecodeStoredCustomHeaders parses persisted custom header JSON arrays.
func DecodeStoredCustomHeaders(raw string) ([]CustomHeader, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return []CustomHeader{}, nil
	}
	var headers []CustomHeader
	if err := json.Unmarshal([]byte(text), &headers); err != nil {
		return nil, errors.New("custom_headers payload is invalid")
	}
	return headers, nil
}
