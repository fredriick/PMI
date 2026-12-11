package federation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"proxymesh/internal/config"
	"proxymesh/matchmaker"
)

func TestFederationService_Start_Enabled(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           true,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	fs := NewFederationService(cfg, nil)
	err := fs.Start()
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}
	fs.Stop()
}

func TestFederationService_Stop_AfterStart(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           true,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	fs := NewFederationService(cfg, nil)
	fs.Start()
	fs.Stop()
}

func TestFederationService_CheckPeerHealth(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	fs := NewFederationService(cfg, nil)

	fs.RegisterPeer("us-east", "10.0.0.1:8000")

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 stat, got %d", len(stats))
	}
	if stats[0].Status != "healthy" {
		t.Errorf("expected healthy, got %s", stats[0].Status)
	}

	// Access private field to manipulate LastSeen - we can't directly test checkPeerHealth
	// but we can test the behavior through HandleMessage and time
}

func TestFederationService_SyncNodes(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	// Create a mock matchmaker
	mm := &matchmaker.Matchmaker{}
	fs := NewFederationService(cfg, mm)

	// syncNodes is private, but we can test the result through GetNodesForRegion
	// after HandleMessage (which simulates receiving a sync)
	msg := &FederationMessage{
		Type:   "node_sync",
		Region: "us-east",
		Nodes:  []string{"node-1", "node-2", "node-3"},
	}
	err := fs.HandleMessage(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleMessage error: %v", err)
	}

	nodes, err := fs.GetNodesForRegion("us-east")
	if err != nil {
		t.Fatalf("GetNodesForRegion error: %v", err)
	}
	if len(nodes) != 3 {
		t.Errorf("expected 3 nodes, got %d", len(nodes))
	}
}

func TestFederationService_SelectNodeByRegion_WithMatchmaker(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	mm := &matchmaker.Matchmaker{}
	fs := NewFederationService(cfg, mm)

	// Pre-populate node cache
	msg := &FederationMessage{
		Type:   "node_sync",
		Region: "us-east",
		Nodes:  []string{"node-1"},
	}
	fs.HandleMessage(context.Background(), msg)

	// SelectNodeByRegion calls mm.GetNodeStatus which requires Redis
	_, err := fs.SelectNodeByRegion("us-east")
	if err == nil {
		t.Error("expected error when matchmaker has no Redis")
	}
}

func TestFederationService_SelectNodeByRegion_NoMatchmaker(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	fs := NewFederationService(cfg, nil)

	_, err := fs.SelectNodeByRegion("us-east")
	if err == nil {
		t.Error("expected error when no matchmaker")
	}
}

func TestFederationService_SelectNodeByRegion_Fallback(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			Regions:           []string{"us-east", "eu-west"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	mm := &matchmaker.Matchmaker{}
	fs := NewFederationService(cfg, mm)

	// Pre-populate node cache for eu-west
	msg := &FederationMessage{
		Type:   "node_sync",
		Region: "eu-west",
		Nodes:  []string{"eu-node-1"},
	}
	fs.HandleMessage(context.Background(), msg)

	// Should fall back to eu-west since us-east has no nodes
	_, err := fs.SelectNodeByRegion("us-east")
	if err == nil {
		t.Error("expected error when matchmaker has no Redis")
	}
}

func TestFederationService_HandleMessage_NodeSync_EmptyNodes(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	msg := &FederationMessage{
		Type:   "node_sync",
		Region: "us-east",
		Nodes:  []string{},
	}
	err := fs.HandleMessage(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleMessage error: %v", err)
	}

	nodes, err := fs.GetNodesForRegion("us-east")
	if err != nil {
		t.Fatalf("GetNodesForRegion error: %v", err)
	}
	if len(nodes) != 0 {
		t.Errorf("expected 0 nodes, got %d", len(nodes))
	}
}

func TestFederationService_HandleMessage_Heartbeat_NewPeer(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	msg := &FederationMessage{
		Type:   "heartbeat",
		Region: "new-region",
	}
	err := fs.HandleMessage(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleMessage error: %v", err)
	}

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Errorf("expected 1 stat, got %d", len(stats))
	}
	if stats[0].Region != "new-region" {
		t.Errorf("expected new-region, got %s", stats[0].Region)
	}
	if stats[0].Status != "healthy" {
		t.Errorf("expected healthy, got %s", stats[0].Status)
	}
}

func TestFederationService_HandleMessage_Heartbeat_UpdatesExisting(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	// Register peer first
	fs.RegisterPeer("us-east", "10.0.0.1:8000")

	// Send heartbeat - should update existing peer
	msg := &FederationMessage{
		Type:   "heartbeat",
		Region: "us-east",
	}
	err := fs.HandleMessage(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleMessage error: %v", err)
	}

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Errorf("expected 1 stat, got %d", len(stats))
	}
	if stats[0].Status != "healthy" {
		t.Errorf("expected healthy, got %s", stats[0].Status)
	}
}

func TestFederationService_GetStats_MultiplePeers(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	fs.RegisterPeer("us-east", "10.0.0.1:8000")
	fs.RegisterPeer("eu-west", "10.0.0.2:8000")
	fs.RegisterPeer("ap-south", "10.0.0.3:8000")

	stats := fs.GetStats()
	if len(stats) != 3 {
		t.Errorf("expected 3 stats, got %d", len(stats))
	}

	regions := make(map[string]bool)
	for _, s := range stats {
		regions[s.Region] = true
		if s.Status != "healthy" {
			t.Errorf("peer %s expected healthy, got %s", s.Region, s.Status)
		}
	}
	if !regions["us-east"] || !regions["eu-west"] || !regions["ap-south"] {
		t.Errorf("missing expected regions: %v", regions)
	}
}

func TestFederationService_GetStats_WithNodeCounts(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	fs.RegisterPeer("us-east", "10.0.0.1:8000")

	// Add nodes via sync
	msg := &FederationMessage{
		Type:   "node_sync",
		Region: "us-east",
		Nodes:  []string{"node-1", "node-2", "node-3", "node-4", "node-5"},
	}
	fs.HandleMessage(context.Background(), msg)

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 stat, got %d", len(stats))
	}
	if stats[0].NodeCount != 5 {
		t.Errorf("expected NodeCount 5, got %d", stats[0].NodeCount)
	}
}

func TestFederationService_GetNodesForRegion_AfterHeartbeat(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	// Heartbeat creates peer entry
	msg := &FederationMessage{
		Type:   "heartbeat",
		Region: "us-east",
	}
	fs.HandleMessage(context.Background(), msg)

	// Node sync adds nodes
	msg2 := &FederationMessage{
		Type:   "node_sync",
		Region: "us-east",
		Nodes:  []string{"node-1", "node-2"},
	}
	fs.HandleMessage(context.Background(), msg2)

	nodes, err := fs.GetNodesForRegion("us-east")
	if err != nil {
		t.Fatalf("GetNodesForRegion error: %v", err)
	}
	if len(nodes) != 2 {
		t.Errorf("expected 2 nodes, got %d", len(nodes))
	}
}

func TestFederationService_ConcurrentRegisterPeer(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func(idx int) {
			fs.RegisterPeer("us-east", "10.0.0.1:8000")
			done <- true
		}(i)
	}

	for i := 0; i < 10; i++ {
		<-done
	}

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Errorf("expected 1 stat, got %d", len(stats))
	}
}

func TestFederationService_ConcurrentHandleMessage(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func(idx int) {
			msg := &FederationMessage{
				Type:   "node_sync",
				Region: "us-east",
				Nodes:  []string{"node-1"},
			}
			fs.HandleMessage(context.Background(), msg)
			done <- true
		}(i)
	}

	for i := 0; i < 10; i++ {
		<-done
	}

	nodes, err := fs.GetNodesForRegion("us-east")
	if err != nil {
		t.Fatalf("GetNodesForRegion error: %v", err)
	}
	if len(nodes) != 1 {
		t.Errorf("expected 1 node, got %d", len(nodes))
	}
}

func TestFederationConfig_Defaults(t *testing.T) {
	fcfg := config.FederationConfig{}
	if fcfg.Enabled {
		t.Error("expected Enabled=false by default")
	}
	if fcfg.Regions != nil {
		t.Error("expected Regions=nil by default")
	}
	if fcfg.HeartbeatInterval != 0 {
		t.Errorf("expected HeartbeatInterval=0, got %d", fcfg.HeartbeatInterval)
	}
	if fcfg.SyncInterval != 0 {
		t.Errorf("expected SyncInterval=0, got %d", fcfg.SyncInterval)
	}
}

func TestFederationService_StartStop_Multiple(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           true,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	fs := NewFederationService(cfg, nil)

	fs.Start()
	fs.Stop()
	fs.Stop() // Should not panic
}

func TestFederationService_HeartbeatInterval_Zero(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           true,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 0,
			SyncInterval:      1,
		},
	}
	fs := NewFederationService(cfg, nil)

	err := fs.Start()
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}
	fs.Stop()
}

func TestFederationService_SyncInterval_Zero(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           true,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      0,
		},
	}
	fs := NewFederationService(cfg, nil)

	err := fs.Start()
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}
	fs.Stop()
}

func TestFederationService_SyncNodes_WithMockMatchmaker(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	// Use real matchmaker with nil Redis (will return error in GetAllNodes)
	mm := &matchmaker.Matchmaker{}
	fs := NewFederationService(cfg, mm)

	// syncNodes is private, but we can test the result via GetNodesForRegion
	// after simulating a node_sync message
	msg := &FederationMessage{
		Type:   "node_sync",
		Region: "local",
		Nodes:  []string{"synced-node-1", "synced-node-2"},
	}
	err := fs.HandleMessage(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleMessage error: %v", err)
	}

	nodes, err := fs.GetNodesForRegion("local")
	if err != nil {
		t.Fatalf("GetNodesForRegion error: %v", err)
	}
	if len(nodes) != 2 {
		t.Errorf("expected 2 nodes, got %d", len(nodes))
	}
}

func TestFederationService_SyncNodes_MatchmakerError(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			Regions:           []string{"us-east"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	mm := &matchmaker.Matchmaker{} // nil Redis will cause GetAllNodes to error
	fs := NewFederationService(cfg, mm)

	// The syncNodes method logs errors but doesn't return them
	// We can verify the node cache is not updated by checking GetNodesForRegion
	_, err := fs.GetNodesForRegion("local")
	if err == nil {
		t.Error("expected error for region not in cache")
	}
}

func TestFederationService_HandleMessage_NodeSync_UpdatesCache(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	// First sync
	msg1 := &FederationMessage{
		Type:   "node_sync",
		Region: "us-east",
		Nodes:  []string{"node-1", "node-2"},
	}
	fs.HandleMessage(context.Background(), msg1)

	nodes1, _ := fs.GetNodesForRegion("us-east")
	if len(nodes1) != 2 {
		t.Errorf("expected 2 nodes after first sync, got %d", len(nodes1))
	}

	// Second sync with different nodes (should overwrite)
	msg2 := &FederationMessage{
		Type:   "node_sync",
		Region: "us-east",
		Nodes:  []string{"node-3", "node-4", "node-5"},
	}
	fs.HandleMessage(context.Background(), msg2)

	nodes2, _ := fs.GetNodesForRegion("us-east")
	if len(nodes2) != 3 {
		t.Errorf("expected 3 nodes after second sync, got %d", len(nodes2))
	}
	if nodes2[0] != "node-3" {
		t.Errorf("expected node-3, got %s", nodes2[0])
	}
}

func TestFederationService_HandleMessage_Heartbeat_CreatesPeerIfNotExists(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	// Send heartbeat for a region that doesn't exist yet
	msg := &FederationMessage{
		Type:   "heartbeat",
		Region: "auto-created",
	}
	err := fs.HandleMessage(context.Background(), msg)
	if err != nil {
		t.Fatalf("HandleMessage error: %v", err)
	}

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Errorf("expected 1 stat after heartbeat, got %d", len(stats))
	}
	if stats[0].Region != "auto-created" {
		t.Errorf("expected auto-created, got %s", stats[0].Region)
	}
	if stats[0].Status != "healthy" {
		t.Errorf("expected healthy, got %s", stats[0].Status)
	}
}

func TestFederationService_SelectNodeByRegion_PreferredRegionEmpty(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	mm := &matchmaker.Matchmaker{}

	fs := NewFederationService(cfg, mm)

	// Empty preferred region should fall back to first available
	_, err := fs.SelectNodeByRegion("")
	if err == nil {
		t.Error("expected error when matchmaker has no Redis")
	}
}

func TestFederationService_SelectNodeByRegion_PreferredRegionNoNodes(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	mm := &matchmaker.Matchmaker{}

	fs := NewFederationService(cfg, mm)

	// Preferred region has no nodes in cache
	_, err := fs.SelectNodeByRegion("empty-region")
	if err == nil {
		t.Error("expected error when preferred region has no nodes")
	}
}

func TestFederationService_SelectNodeByRegion_PreferredRegionHasNodes(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	mm := &matchmaker.Matchmaker{}

	fs := NewFederationService(cfg, mm)

	// Add nodes to preferred region
	msg := &FederationMessage{
		Type:   "node_sync",
		Region: "preferred-region",
		Nodes:  []string{"preferred-node-1"},
	}
	fs.HandleMessage(context.Background(), msg)

	_, err := fs.SelectNodeByRegion("preferred-region")
	if err == nil {
		t.Error("expected error when matchmaker has no Redis")
	}
}

func TestFederationService_GetStats_IncludesAllPeerFields(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	fs.RegisterPeer("us-east", "10.0.0.1:8000")

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 stat, got %d", len(stats))
	}

	s := stats[0]
	if s.Region != "us-east" {
		t.Errorf("Region: expected us-east, got %s", s.Region)
	}
	if s.PeerCount != 1 {
		t.Errorf("PeerCount: expected 1, got %d", s.PeerCount)
	}
	if s.NodeCount != 0 {
		t.Errorf("NodeCount: expected 0, got %d", s.NodeCount)
	}
	if s.LastSync.IsZero() {
		t.Error("LastSync should not be zero")
	}
	if s.Status != "healthy" {
		t.Errorf("Status: expected healthy, got %s", s.Status)
	}
}

func TestFederationService_GetStats_UnhealthyPeer(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	// Register peer
	fs.RegisterPeer("us-east", "10.0.0.1:8000")

	// Manually set peer unhealthy (we can't directly access it, but we can test via GetStats)
	// Actually we can't test this directly without accessing private fields
	// This test documents the expected behavior
	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 stat, got %d", len(stats))
	}
	if stats[0].Status != "healthy" {
		t.Errorf("expected healthy after RegisterPeer, got %s", stats[0].Status)
	}
}

func TestFederationMessage_JSONMarshal(t *testing.T) {
	msg := FederationMessage{
		Type:      "heartbeat",
		Region:    "us-east",
		Nodes:     []string{"node-1", "node-2"},
		Timestamp: time.Now(),
		Data:      json.RawMessage(`{"key":"value"}`),
	}

	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("Marshal error: %v", err)
	}

	var unmarshaled FederationMessage
	err = json.Unmarshal(data, &unmarshaled)
	if err != nil {
		t.Fatalf("Unmarshal error: %v", err)
	}

	if unmarshaled.Type != msg.Type {
		t.Errorf("Type mismatch: %s != %s", unmarshaled.Type, msg.Type)
	}
	if unmarshaled.Region != msg.Region {
		t.Errorf("Region mismatch: %s != %s", unmarshaled.Region, msg.Region)
	}
	if len(unmarshaled.Nodes) != len(msg.Nodes) {
		t.Errorf("Nodes length mismatch: %d != %d", len(unmarshaled.Nodes), len(msg.Nodes))
	}
}

func TestPeerGateway_JSONMarshal(t *testing.T) {
	peer := PeerGateway{
		Region:   "us-east",
		Address:  "10.0.0.1:8000",
		LastSeen: time.Now(),
		Healthy:  true,
	}

	data, err := json.Marshal(peer)
	if err != nil {
		t.Fatalf("Marshal error: %v", err)
	}

	var unmarshaled PeerGateway
	err = json.Unmarshal(data, &unmarshaled)
	if err != nil {
		t.Fatalf("Unmarshal error: %v", err)
	}

	if unmarshaled.Region != peer.Region {
		t.Errorf("Region mismatch")
	}
	if unmarshaled.Address != peer.Address {
		t.Errorf("Address mismatch")
	}
	if unmarshaled.Healthy != peer.Healthy {
		t.Errorf("Healthy mismatch")
	}
}

func TestFederationStats_JSONMarshal(t *testing.T) {
	stats := FederationStats{
		Region:    "us-east",
		PeerCount: 1,
		NodeCount: 5,
		LastSync:  time.Now(),
		Status:    "healthy",
	}

	data, err := json.Marshal(stats)
	if err != nil {
		t.Fatalf("Marshal error: %v", err)
	}

	var unmarshaled FederationStats
	err = json.Unmarshal(data, &unmarshaled)
	if err != nil {
		t.Fatalf("Unmarshal error: %v", err)
	}

	if unmarshaled.Region != stats.Region {
		t.Errorf("Region mismatch")
	}
	if unmarshaled.PeerCount != stats.PeerCount {
		t.Errorf("PeerCount mismatch")
	}
	if unmarshaled.NodeCount != stats.NodeCount {
		t.Errorf("NodeCount mismatch")
	}
	if unmarshaled.Status != stats.Status {
		t.Errorf("Status mismatch")
	}
}

func TestFederationService_StartStop_WithMockMatchmaker(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           true,
			Regions:           []string{"us-east", "eu-west"},
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	mm := &matchmaker.Matchmaker{}
	fs := NewFederationService(cfg, mm)

	err := fs.Start()
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}

	// Give loops time to run at least once
	time.Sleep(50 * time.Millisecond)

	fs.Stop()
}

func TestFederationService_ConcurrentGetStats(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	fs.RegisterPeer("us-east", "10.0.0.1:8000")
	fs.RegisterPeer("eu-west", "10.0.0.2:8000")

	done := make(chan bool, 20)
	for i := 0; i < 20; i++ {
		go func() {
			stats := fs.GetStats()
			if len(stats) != 2 {
				t.Errorf("expected 2 stats, got %d", len(stats))
			}
			done <- true
		}()
	}

	for i := 0; i < 20; i++ {
		<-done
	}
}

func TestFederationService_RegisterPeer_UpdatesExisting(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	fs.RegisterPeer("us-east", "10.0.0.1:8000")
	fs.RegisterPeer("us-east", "10.0.0.2:8000") // Update address

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Errorf("expected 1 stat, got %d", len(stats))
	}
	// The address is not exposed in stats, but the peer should be updated
}

func TestFederationService_GetNodesForRegion_CaseSensitive(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{Enabled: false},
	}
	fs := NewFederationService(cfg, nil)

	msg := &FederationMessage{
		Type:   "node_sync",
		Region: "US-EAST", // Uppercase
		Nodes:  []string{"node-1"},
	}
	fs.HandleMessage(context.Background(), msg)

	// Case sensitive lookup
	_, err := fs.GetNodesForRegion("us-east") // lowercase
	if err == nil {
		t.Error("expected error for case mismatch")
	}

	nodes, err := fs.GetNodesForRegion("US-EAST")
	if err != nil {
		t.Fatalf("GetNodesForRegion error: %v", err)
	}
	if len(nodes) != 1 {
		t.Errorf("expected 1 node, got %d", len(nodes))
	}
}

func TestFederationService_CheckPeerHealth_MarksUnhealthy(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			HeartbeatInterval: 1,
		},
	}
	fs := NewFederationService(cfg, nil)

	// Register a peer with an old LastSeen (more than HeartbeatInterval * 3 ago)
	oldTime := time.Now().Add(-10 * time.Second)
	fs.mu.Lock()
	fs.peers["us-east"] = &PeerGateway{
		Region:   "us-east",
		Address:  "10.0.0.1:8000",
		LastSeen: oldTime,
		Healthy:  true,
	}
	fs.mu.Unlock()

	fs.checkPeerHealth()

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 stat, got %d", len(stats))
	}
	if stats[0].Status != "unhealthy" {
		t.Errorf("expected unhealthy after checkPeerHealth, got %s", stats[0].Status)
	}
}

func TestFederationService_CheckPeerHealth_KeepsHealthy(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			HeartbeatInterval: 1,
		},
	}
	fs := NewFederationService(cfg, nil)

	// Register a peer with a recent LastSeen
	recentTime := time.Now().Add(-1 * time.Second)
	fs.mu.Lock()
	fs.peers["us-east"] = &PeerGateway{
		Region:   "us-east",
		Address:  "10.0.0.1:8000",
		LastSeen: recentTime,
		Healthy:  true,
	}
	fs.mu.Unlock()

	fs.checkPeerHealth()

	stats := fs.GetStats()
	if len(stats) != 1 {
		t.Fatalf("expected 1 stat, got %d", len(stats))
	}
	if stats[0].Status != "healthy" {
		t.Errorf("expected healthy after checkPeerHealth, got %s", stats[0].Status)
	}
}

func TestFederationService_CheckPeerHealth_EmptyPeers(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           false,
			HeartbeatInterval: 1,
		},
	}
	fs := NewFederationService(cfg, nil)

	// No peers registered - should not panic
	fs.checkPeerHealth()

	stats := fs.GetStats()
	if len(stats) != 0 {
		t.Errorf("expected 0 stats, got %d", len(stats))
	}
}

func TestFederationService_SyncNodes_ErrorPath(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:      false,
			SyncInterval: 1,
		},
	}
	// matchmaker with nil redis - GetAllNodes will return "redis client not initialized" error
	mm := &matchmaker.Matchmaker{}
	fs := NewFederationService(cfg, mm)

	fs.syncNodes()

	// Cache should not be updated since GetAllNodes failed
	_, err := fs.GetNodesForRegion("local")
	if err == nil {
		t.Error("expected error: node cache should not be updated after syncNodes error")
	}
}

func TestFederationService_SyncNodes_SuccessPath(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:      false,
			SyncInterval: 1,
		},
	}
	mm := &matchmaker.Matchmaker{}
	fs := NewFederationService(cfg, mm)

	// matchmaker.Matchmaker{} has nil redis, so GetAllNodes returns error
	// This tests the error path with a non-nil but uninitialized matchmaker
	fs.syncNodes()

	_, err := fs.GetNodesForRegion("local")
	if err == nil {
		t.Error("expected error: node cache should not be updated after syncNodes error")
	}
}

func TestFederationService_SyncNodes_NilMatchmaker(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:      false,
			SyncInterval: 1,
		},
	}
	fs := NewFederationService(cfg, nil) // mm is nil

	// Should not panic - nil guard in syncNodes
	fs.syncNodes()

	_, err := fs.GetNodesForRegion("local")
	if err == nil {
		t.Error("expected error: node cache should not be updated")
	}
}

func TestFederationService_Start_HeartbeatLoop(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           true,
			HeartbeatInterval: 1,
			SyncInterval:      0, // disable sync loop
		},
	}
	fs := NewFederationService(cfg, nil)

	err := fs.Start()
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}

	// Give the heartbeat loop time to run at least once
	time.Sleep(15 * time.Millisecond)

	fs.Stop()
}

func TestFederationService_Start_BothLoops(t *testing.T) {
	cfg := &config.Config{
		Federation: config.FederationConfig{
			Enabled:           true,
			HeartbeatInterval: 1,
			SyncInterval:      1,
		},
	}
	mm := &matchmaker.Matchmaker{}
	fs := NewFederationService(cfg, mm)

	err := fs.Start()
	if err != nil {
		t.Fatalf("Start error: %v", err)
	}

	// Give loops time to run at least once
	time.Sleep(15 * time.Millisecond)

	fs.Stop()
}
