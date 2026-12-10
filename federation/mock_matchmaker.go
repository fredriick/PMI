package federation

import (
	"time"

	"proxymesh/internal/models"
)

// MockMatchmaker for federation tests
type MockMatchmaker struct {
	nodes          []string
	nodeStatus     map[string]*models.Node
	getAllError    error
	getStatusError error
}

func NewMockMatchmaker() *MockMatchmaker {
	return &MockMatchmaker{
		nodes:      []string{"node-1", "node-2", "node-3"},
		nodeStatus: make(map[string]*models.Node),
	}
}

func (m *MockMatchmaker) GetAllNodes() ([]string, error) {
	if m.getAllError != nil {
		return nil, m.getAllError
	}
	return m.nodes, nil
}

func (m *MockMatchmaker) GetNodeStatus(nodeID string) (*models.Node, error) {
	if m.getStatusError != nil {
		return nil, m.getStatusError
	}
	if status, ok := m.nodeStatus[nodeID]; ok {
		return status, nil
	}
	return &models.Node{
		ID:         nodeID,
		Country:    "US",
		City:       "New York",
		ISP:        "Test ISP",
		OS:         "Linux",
		Reputation: 100.0,
		LastSeen:   time.Now(),
	}, nil
}

func (m *MockMatchmaker) SetGetAllError(err error) {
	m.getAllError = err
}

func (m *MockMatchmaker) SetNodes(nodes []string) {
	m.nodes = nodes
}

func (m *MockMatchmaker) SetNodeStatus(nodeID string, node *models.Node) {
	m.nodeStatus[nodeID] = node
}

func (m *MockMatchmaker) SetGetStatusError(err error) {
	m.getStatusError = err
}
