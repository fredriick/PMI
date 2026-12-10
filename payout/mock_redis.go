package payout

import (
	"github.com/go-redis/redis/v8"
	"proxymesh/internal/models"
	"proxymesh/matchmaker"
	"time"
)

type mockRedisClient struct {
	bandwidth        map[string]models.BandwidthData
	payouts          []map[string]interface{}
	nodes            []string
	bandwidthHistory map[string]map[string]models.BandwidthData
}

func newMockRedisClient() *mockRedisClient {
	return &mockRedisClient{
		bandwidth:        make(map[string]models.BandwidthData),
		payouts:          make([]map[string]interface{}, 0),
		nodes:            []string{"node-1", "node-2", "node-3"},
		bandwidthHistory: make(map[string]map[string]models.BandwidthData),
	}
}

// matchmaker.RedisClientInterface implementation
func (m *mockRedisClient) GetNodeLoad(nodeID string) (int64, error)            { return 0, nil }
func (m *mockRedisClient) GetNode(nodeID string) (*models.Node, error)         { return nil, nil }
func (m *mockRedisClient) GetAllNodes() ([]string, error)                      { return m.nodes, nil }
func (m *mockRedisClient) GetNodeMeta(nodeID string) (*models.NodeMeta, error) { return nil, nil }
func (m *mockRedisClient) GetCooldownEntries() (map[string][]string, error)    { return nil, nil }
func (m *mockRedisClient) Close() error                                        { return nil }
func (m *mockRedisClient) Client() *redis.Client                               { return nil }
func (m *mockRedisClient) UpdateNodeStatus(nodeID string, battery int, cpuUsage float64, isCharging bool) error {
	return nil
}
func (m *mockRedisClient) RemoveNode(nodeID string) error                                { return nil }
func (m *mockRedisClient) GetSessionNode(sessionID string) (string, error)               { return "", nil }
func (m *mockRedisClient) SetSessionNode(sessionID, nodeID string, ttlSeconds int) error { return nil }
func (m *mockRedisClient) GetNodeReputation(nodeID string, country string) (float64, error) {
	return 0, nil
}
func (m *mockRedisClient) UpdateNodeReputation(nodeID string, country string, score float64) error {
	return nil
}
func (m *mockRedisClient) IncrementNodeLoad(nodeID string) error { return nil }
func (m *mockRedisClient) DecrementNodeLoad(nodeID string) error { return nil }
func (m *mockRedisClient) RecordBandwidth(nodeID string, bytesSent, bytesReceived, durationSeconds int64) error {
	return nil
}
func (m *mockRedisClient) GetBandwidth(nodeID string, period time.Time) (*models.BandwidthData, error) {
	if bw, ok := m.bandwidth[nodeID]; ok {
		return &bw, nil
	}
	return &models.BandwidthData{}, nil
}
func (m *mockRedisClient) GetBandwidthHistory(nodeID string) (map[string]models.BandwidthData, error) {
	if history, ok := m.bandwidthHistory[nodeID]; ok {
		return history, nil
	}
	return make(map[string]models.BandwidthData), nil
}
func (m *mockRedisClient) ListSessions() ([]map[string]string, error) { return nil, nil }
func (m *mockRedisClient) DeleteSession(sessionID string) error       { return nil }
func (m *mockRedisClient) StoreBandwidthSnapshot(nodeID string, snapshot interface{}) error {
	return nil
}
func (m *mockRedisClient) GetBandwidthSnapshots(nodeID string, count int64) ([]matchmaker.BandwidthSnapshot, error) {
	return nil, nil
}
func (m *mockRedisClient) RecordPayout(nodeID string, payout interface{}) error {
	if p, ok := payout.(*Payout); ok {
		m.payouts = append(m.payouts, map[string]interface{}{
			"node_id":     p.NodeID,
			"period":      p.Period,
			"amount":      p.Amount,
			"gb_sent":     p.GBSent,
			"gb_received": p.GBReceived,
			"tier":        p.Tier,
		})
	}
	return nil
}
func (m *mockRedisClient) GetPayoutHistory(nodeID string, count int64) ([]map[string]interface{}, error) {
	return m.payouts, nil
}
func (m *mockRedisClient) RecordReferral(referrerCode, newNodeID string) error       { return nil }
func (m *mockRedisClient) GetReferrals(referrerCode string) ([]string, error)        { return nil, nil }
func (m *mockRedisClient) GetReferralCount(referrerCode string) (int64, error)       { return 0, nil }
func (m *mockRedisClient) AddNode(node *models.Node) error                           { return nil }
func (m *mockRedisClient) GetTopNodes(country string, count int64) ([]string, error) { return nil, nil }
func (m *mockRedisClient) GetNodesByCity(country, city string, count int64) ([]string, error) {
	return nil, nil
}
func (m *mockRedisClient) AddToCooldown(target string, nodeID string) error        { return nil }
func (m *mockRedisClient) IsInCooldown(target string, nodeID string) (bool, error) { return false, nil }
func (m *mockRedisClient) AddToCooldownWithTTL(target string, nodeID string, ttl time.Duration) error {
	return nil
}
func (m *mockRedisClient) RemoveFromCooldown(target string, nodeID string) error { return nil }
func (m *mockRedisClient) SetNodeLoad(nodeID string, load int64) error           { return nil }

func (m *mockRedisClient) SetBandwidth(nodeID string, bw models.BandwidthData) {
	m.bandwidth[nodeID] = bw
}

func (m *mockRedisClient) SetNodes(nodes []string) {
	m.nodes = nodes
}

func (m *mockRedisClient) SetBandwidthHistory(nodeID string, history map[string]models.BandwidthData) {
	m.bandwidthHistory[nodeID] = history
}
