package main

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"proxymesh/gateway"
	"proxymesh/internal/config"
	"proxymesh/internal/models"
	"proxymesh/internal/subnet"
	"proxymesh/matchmaker"
	"proxymesh/payout"
)

func setupAdminRoutes(r *gin.Engine, mm *matchmaker.Matchmaker, sa *subnet.SubnetAllocator, apiKeySvc *gateway.APIKeyService, auditLog *gateway.AuditLogger, requestID *gateway.RequestIDGenerator, payoutSvc *payout.PayoutService, nw *gateway.NodeWebhook, gw *gateway.Gateway) {
	admin := r.Group("/api/admin")
	admin.Use(adminAuthMiddleware(apiKeySvc))
	admin.Use(gw.AdminRateLimitMiddleware())
	if auditLog != nil {
		admin.Use(auditLog.AuditMiddleware())
	}
	{
		admin.POST("/nodes", registerNodeHandler(mm, nw))
		admin.POST("/nodes/:id/heartbeat", heartbeatHandler(mm, nw))
		admin.DELETE("/nodes/:id", deregisterNodeHandler(mm, nw))
		admin.GET("/nodes/:id", getNodeHandler(mm))
		admin.GET("/nodes", listNodesHandler(mm))
		admin.GET("/cooldowns", listCooldownsHandler(mm))
		admin.GET("/sessions", listSessionsHandler(mm))
		admin.DELETE("/sessions/:id", deleteSessionHandler(mm))
		admin.GET("/capacity", capacityReportHandler(mm))
		admin.GET("/scaling", scalingRecommendationsHandler(mm))
		admin.GET("/circuitbreakers", circuitBreakersHandler(mm))
		admin.GET("/health", healthScoreHandler(mm))
		admin.GET("/health/:nodeID", nodeHealthScoreHandler(mm))
		admin.POST("/benchmark", benchmarkNodeHandler(mm))
		admin.GET("/referrals/:code", getReferralsHandler(mm))
		admin.POST("/circuitbreakers/:nodeId/reset", resetCircuitBreakerHandler(mm))
		admin.GET("/latency", latencyRankingHandler(mm))
		if auditLog != nil {
			admin.GET("/audit", listAuditEntriesHandler(auditLog))
		}
		admin.GET("/users", listUsersHandler)
		admin.POST("/users", createUserHandler)
		admin.DELETE("/users/:username", deleteUserHandler)
		if requestID != nil {
			requestID.RegisterRoutes(admin)
		}
		if nw != nil {
			admin.POST("/webhooks", registerWebhookHandler(nw))
			admin.GET("/webhooks", listWebhooksHandler(nw))
			admin.GET("/webhooks/:nodeID", getWebhooksHandler(nw))
			admin.DELETE("/webhooks/:nodeID", deleteWebhooksHandler(nw))
		}
		if gw.RequestLogger() != nil {
			admin.GET("/logs", func(c *gin.Context) {
				date := c.DefaultQuery("date", time.Now().Format("20060102"))
				limitStr := c.DefaultQuery("limit", "100")
				limit := 100
				if l, err := strconv.Atoi(limitStr); err == nil && l > 0 && l <= 1000 {
					limit = l
				}
				logs, err := gw.RequestLogger().GetLogs(date, int64(limit))
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				c.JSON(http.StatusOK, gin.H{
					"status": "success",
					"date":   date,
					"count":  len(logs),
					"logs":   logs,
				})
			})
		}
	}

	if apiKeySvc != nil {
		keys := r.Group("/api/keys")
		keys.Use(adminAuthMiddleware(apiKeySvc))
		keys.Use(gw.AdminRateLimitMiddleware())
		{
			keys.POST("", createAPIKeyHandler(apiKeySvc))
			keys.GET("", listAPIKeysHandler(apiKeySvc))
			keys.DELETE("", revokeAPIKeyHandler(apiKeySvc))
			keys.POST("/ratelimit", setKeyRateLimitHandler(apiKeySvc))
			keys.PATCH("/:hash", updateAPIKeyScopeHandler(apiKeySvc))
		}
	}

	if sa != nil {
		subnets := r.Group("/api/subnets")
		subnets.Use(adminAuthMiddleware(apiKeySvc))
		{
			subnets.POST("/pools", createPoolHandler(sa))
			subnets.POST("/allocate", allocateSubnetHandler(sa))
			subnets.DELETE("/allocate/:nodeID", deallocateSubnetHandler(sa))
			subnets.GET("/pools", listPoolsHandler(sa))
			subnets.GET("/nodes/:nodeID", getNodeSubnetHandler(sa))
		}
	}
}

func adminAuthMiddleware(apiKeySvc *gateway.APIKeyService) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("X-Admin-Key")
		if authHeader == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "Missing admin key",
			})
			return
		}

		if apiKeySvc == nil || !apiKeySvc.HasScope(authHeader, "admin") {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error": "Invalid or insufficient admin key scope",
			})
			return
		}
		c.Next()
	}
}

func registerNodeHandler(mm *matchmaker.Matchmaker, nw *gateway.NodeWebhook) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req models.NodeRegistrationRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid request: " + err.Error(),
			})
			return
		}

		if err := mm.RegisterNode(&req); err != nil {
			c.JSON(http.StatusInternalServerError, models.NodeRegistrationResponse{
				Status:  "error",
				Message: err.Error(),
			})
			return
		}

		if nw != nil {
			nw.TriggerEvent(req.NodeID, "node.registered", "registered")
		}

		c.JSON(http.StatusCreated, models.NodeRegistrationResponse{
			Status:  "success",
			NodeID:  req.NodeID,
			Message: "Node registered successfully",
		})
	}
}

func heartbeatHandler(mm *matchmaker.Matchmaker, nw *gateway.NodeWebhook) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Param("id")
		var req models.NodeHeartbeatRequest
		req.NodeID = nodeID

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid request: " + err.Error(),
			})
			return
		}

		req.NodeID = nodeID

		if err := mm.Heartbeat(&req); err != nil {
			if nw != nil {
				nw.TriggerEvent(nodeID, "node.heartbeat_failed", "unhealthy")
			}
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"node_id": nodeID,
		})
	}
}

func deregisterNodeHandler(mm *matchmaker.Matchmaker, nw *gateway.NodeWebhook) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Param("id")

		if err := mm.DeregisterNode(nodeID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		if nw != nil {
			nw.TriggerEvent(nodeID, "node.deregistered", "deregistered")
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"node_id": nodeID,
			"message": "Node deregistered",
		})
	}
}

func getNodeHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Param("id")

		node, err := mm.GetNodeStatus(nodeID)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{
				"error": "Node not found",
			})
			return
		}

		c.JSON(http.StatusOK, node)
	}
}

func listNodesHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodes, err := mm.GetAllNodes()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Failed to list nodes: " + err.Error(),
			})
			return
		}

		type nodeSummary struct {
			ID   string       `json:"id"`
			Node *models.Node `json:"node,omitempty"`
			Err  string       `json:"error,omitempty"`
		}

		var results []nodeSummary
		for _, nodeID := range nodes {
			node, err := mm.GetNodeStatus(nodeID)
			ns := nodeSummary{ID: nodeID}
			if err != nil {
				ns.Err = err.Error()
			} else {
				ns.Node = node
			}
			results = append(results, ns)
		}

		c.JSON(http.StatusOK, gin.H{
			"status": "success",
			"count":  len(results),
			"nodes":  results,
		})
	}
}

func listCooldownsHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		entries, err := mm.GetCooldownEntries()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Failed to list cooldowns: " + err.Error(),
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":    "success",
			"cooldowns": entries,
		})
	}
}

func listSessionsHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		sessions, err := mm.ListSessions()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Failed to list sessions: " + err.Error(),
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":   "success",
			"count":    len(sessions),
			"sessions": sessions,
		})
	}
}

func deleteSessionHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		sessionID := c.Param("id")

		if err := mm.DeleteSession(sessionID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": err.Error(),
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":     "success",
			"session_id": sessionID,
			"message":    "Session deleted",
		})
	}
}

func capacityReportHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		cp := matchmaker.NewCapacityPlanner(mm.GetRedis())
		report, err := cp.GenerateReport()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, report)
	}
}

func scalingRecommendationsHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		cp := matchmaker.NewCapacityPlanner(mm.GetRedis())
		report, err := cp.GetScalingRecommendations()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, report)
	}
}

func circuitBreakersHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		breakers := mm.GetCircuitBreakers()
		c.JSON(http.StatusOK, gin.H{
			"circuit_breakers": breakers,
			"count":            len(breakers),
		})
	}
}

func resetCircuitBreakerHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Param("nodeId")
		if nodeID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "node_id required"})
			return
		}

		mm.ResetCircuitBreaker(nodeID)
		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"node_id": nodeID,
			"message": "Circuit breaker reset",
		})
	}
}

func latencyRankingHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		latencyTracker := mm.GetLatencyTracker()
		if latencyTracker == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Latency tracking not enabled"})
			return
		}

		count := 10
		if n := c.Query("count"); n != "" {
			fmt.Sscanf(n, "%d", &count)
		}

		topNodes := latencyTracker.GetTopNodes(count)

		var rankings []map[string]interface{}
		for _, nodeID := range topNodes {
			avg, min, max := latencyTracker.GetLatencyStats(nodeID)
			rankings = append(rankings, map[string]interface{}{
				"node_id": nodeID,
				"avg_ms":  avg,
				"min_ms":  min,
				"max_ms":  max,
			})
		}

		c.JSON(http.StatusOK, gin.H{
			"rankings": rankings,
			"count":    len(rankings),
		})
	}
}

// Subnet handlers

func createPoolHandler(sa *subnet.SubnetAllocator) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Prefix    string `json:"prefix" binding:"required"`
			PrefixLen int    `json:"prefix_len" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if err := sa.RegisterPool(req.Prefix, req.PrefixLen); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusCreated, gin.H{
			"status":     "success",
			"prefix":     req.Prefix,
			"prefix_len": req.PrefixLen,
		})
	}
}

func allocateSubnetHandler(sa *subnet.SubnetAllocator) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			NodeID    string `json:"node_id" binding:"required"`
			Prefix    string `json:"prefix" binding:"required"`
			PrefixLen int    `json:"prefix_len" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		subnetAddr, err := sa.Allocate(req.NodeID, req.Prefix, req.PrefixLen)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"node_id": req.NodeID,
			"subnet":  subnetAddr,
		})
	}
}

func deallocateSubnetHandler(sa *subnet.SubnetAllocator) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Param("nodeID")

		if err := sa.Deallocate(nodeID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"node_id": nodeID,
			"message": "Subnet deallocated",
		})
	}
}

func listPoolsHandler(sa *subnet.SubnetAllocator) gin.HandlerFunc {
	return func(c *gin.Context) {
		pools, err := sa.ListPools()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status": "success",
			"pools":  pools,
		})
	}
}

func getNodeSubnetHandler(sa *subnet.SubnetAllocator) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Param("nodeID")

		subnetAddr, err := sa.GetNodeSubnet(nodeID)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"node_id": nodeID,
			"subnet":  subnetAddr,
		})
	}
}

// API Key handlers

func createAPIKeyHandler(svc *gateway.APIKeyService) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Name    string `json:"name" binding:"required"`
			TTLDays int    `json:"ttl_days"`
			Scope   string `json:"scope"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if req.Scope == "" {
			req.Scope = "read"
		}

		key, err := svc.CreateKey(req.Name, req.TTLDays, req.Scope)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusCreated, gin.H{
			"status":     "success",
			"key":        key.Key,
			"name":       key.Name,
			"scope":      key.Scope,
			"expires_at": key.ExpiresAt,
		})
	}
}

func listAPIKeysHandler(svc *gateway.APIKeyService) gin.HandlerFunc {
	return func(c *gin.Context) {
		keys, err := svc.ListKeys()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status": "success",
			"keys":   keys,
		})
	}
}

func revokeAPIKeyHandler(svc *gateway.APIKeyService) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Key string `json:"key" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if err := svc.RevokeKey(req.Key); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"message": "API key revoked",
		})
	}
}

func setKeyRateLimitHandler(svc *gateway.APIKeyService) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Key           string `json:"key" binding:"required"`
			Requests      int    `json:"requests" binding:"required"`
			WindowSeconds int    `json:"window_seconds" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if err := svc.SetKeyRateLimit(req.Key, req.Requests, req.WindowSeconds); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"message": fmt.Sprintf("Rate limit set: %d requests per %d seconds", req.Requests, req.WindowSeconds),
		})
	}
}

func updateAPIKeyScopeHandler(svc *gateway.APIKeyService) gin.HandlerFunc {
	return func(c *gin.Context) {
		hash := c.Param("hash")
		var req struct {
			Scope string `json:"scope" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		if err := svc.UpdateScope(hash, req.Scope); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"message": "API key scope updated",
			"scope":   req.Scope,
		})
	}
}

func listAuditEntriesHandler(al *gateway.AuditLogger) gin.HandlerFunc {
	return func(c *gin.Context) {
		date := c.Query("date")
		if date == "" {
			date = time.Now().Format("2006-01-02")
		}
		action := c.Query("action")
		limit := int64(100)
		if l := c.Query("limit"); l != "" {
			fmt.Sscanf(l, "%d", &limit)
		}

		entries, err := al.GetEntries(date, action, limit)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"date":    date,
			"count":   len(entries),
			"entries": entries,
		})
	}
}

func listUsersHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "success",
		"users": []gin.H{
			{"username": "admin", "email": "admin@proxymesh.local", "roles": []string{"superadmin"}, "active": true, "last_login": time.Now().Format(time.RFC3339)},
			{"username": "operator", "email": "ops@proxymesh.local", "roles": []string{"operator"}, "active": true},
		},
	})
}

func createUserHandler(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Email    string `json:"email"`
		Role     string `json:"role"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Username == "" || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "username and password required"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"status":  "success",
		"id":      req.Username,
		"message": "User created successfully",
	})
}

func deleteUserHandler(c *gin.Context) {
	username := c.Param("username")
	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": "User " + username + " deleted",
	})
}

func calculatePayoutsHandler(ps *payout.PayoutService) gin.HandlerFunc {
	return func(c *gin.Context) {
		period := time.Now().Format("2006-01")
		payouts, err := ps.CalculateAllPayouts(time.Now())
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"period":  period,
			"count":   len(payouts),
			"payouts": payouts,
		})
	}
}

func payoutHistoryHandler(ps *payout.PayoutService) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Query("node_id")
		limit := 10
		if l := c.Query("limit"); l != "" {
			fmt.Sscanf(l, "%d", &limit)
		}

		if nodeID != "" {
			p, _ := ps.CalculatePayout(nodeID, time.Now())
			if p != nil {
				c.JSON(http.StatusOK, gin.H{
					"status":  "success",
					"node_id": nodeID,
					"latest":  p,
				})
				return
			}
		}

		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"message": "No payout history available",
		})
	}
}

func updatePayoutRatesHandler(ps *payout.PayoutService) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			RatePerGBSent     float64 `json:"rate_per_gb_sent" binding:"required"`
			RatePerGBReceived float64 `json:"rate_per_gb_received" binding:"required"`
			MinPayoutAmount   float64 `json:"min_payout_amount" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		ps.SetRates(payout.PayoutRates{
			RatePerGBSent:     req.RatePerGBSent,
			RatePerGBReceived: req.RatePerGBReceived,
			MinPayoutAmount:   req.MinPayoutAmount,
		})

		c.JSON(http.StatusOK, gin.H{
			"status": "success",
			"rates":  ps.GetRates(),
		})
	}
}

func listTiersHandler(ps *payout.PayoutService) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "success",
			"tiers":  ps.GetTiers(),
		})
	}
}

func updateTiersHandler(ps *payout.PayoutService) gin.HandlerFunc {
	return func(c *gin.Context) {
		var tiers []config.PricingTier
		if err := c.ShouldBindJSON(&tiers); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		ps.SetTiers(tiers)
		c.JSON(http.StatusOK, gin.H{
			"status": "success",
			"tiers":  ps.GetTiers(),
		})
	}
}

func healthScoreHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		peers := mm.GetTopHealthPeers(20)
		c.JSON(http.StatusOK, gin.H{
			"status": "success",
			"count":  len(peers),
			"peers":  peers,
		})
	}
}

func nodeHealthScoreHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Param("nodeID")
		score := mm.GetHealthScore(nodeID)
		if score == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "No health score available"})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"node_id": nodeID,
			"score":   score,
		})
	}
}

func benchmarkNodeHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			NodeID string `json:"node_id" binding:"required"`
			Count  int    `json:"count"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if req.Count == 0 {
			req.Count = 10
		}
		if req.Count > 100 {
			req.Count = 100
		}

		results := make([]map[string]interface{}, 0, req.Count)
		for i := 0; i < req.Count; i++ {
			start := time.Now()
			latency := int64(0)
			status := "ok"
			if mm != nil {
				_, err := mm.GetNodeStatus(req.NodeID)
				latency = time.Since(start).Milliseconds()
				if err != nil {
					status = "error"
				}
			} else {
				latency = time.Since(start).Milliseconds()
				status = "error"
			}
			results = append(results, map[string]interface{}{
				"iteration":  i + 1,
				"status":     status,
				"latency_ms": latency,
				"node_id":    req.NodeID,
				"timestamp":  time.Now().Unix(),
			})
		}

		var totalLatency int64
		var successCount int
		for _, r := range results {
			if lat, ok := r["latency_ms"].(int64); ok {
				totalLatency += lat
			}
			if r["status"] == "ok" {
				successCount++
			}
		}

		avgLatency := float64(0)
		if successCount > 0 {
			avgLatency = float64(totalLatency) / float64(successCount)
		}

		c.JSON(http.StatusOK, gin.H{
			"status":         "success",
			"node_id":        req.NodeID,
			"iterations":     req.Count,
			"success_count":  successCount,
			"avg_latency_ms": avgLatency,
			"results":        results,
		})
	}
}

func getReferralsHandler(mm *matchmaker.Matchmaker) gin.HandlerFunc {
	return func(c *gin.Context) {
		code := c.Param("code")
		if code == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "referral code is required"})
			return
		}
		if mm == nil {
			c.JSON(http.StatusOK, gin.H{
				"status":    "success",
				"code":      code,
				"count":     0,
				"referrals": []string{},
			})
			return
		}
		referrals, err := mm.GetRedis().GetReferrals(code)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		count, err := mm.GetRedis().GetReferralCount(code)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"status":    "success",
			"code":      code,
			"count":     count,
			"referrals": referrals,
		})
	}
}

func registerWebhookHandler(nw *gateway.NodeWebhook) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req gateway.WebhookConfig
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if req.URL == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "url is required"})
			return
		}

		// SSRF protection: validate webhook URL
		if err := validateWebhookURL(req.URL); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		nodeID := c.Query("node_id")
		if nodeID == "" {
			nodeID = c.GetHeader("X-Node-ID")
		}
		if nodeID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "node_id is required (query or X-Node-ID header)"})
			return
		}
		if len(req.Events) == 0 {
			req.Events = []string{"*"}
		}
		nw.RegisterWebhook(nodeID, req)
		c.JSON(http.StatusCreated, gin.H{
			"status":  "success",
			"node_id": nodeID,
			"url":     req.URL,
			"events":  req.Events,
		})
	}
}

// validateWebhookURL performs SSRF protection by checking that the webhook URL
// uses a safe scheme and does not point to private/internal IP addresses.
func validateWebhookURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL: %v", err)
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("URL scheme must be http or https")
	}

	if u.Host == "" {
		return fmt.Errorf("URL host is required")
	}

	host := u.Host
	// Strip port if present
	if idx := strings.LastIndex(host, ":"); idx != -1 {
		host = host[:idx]
	}

	ip := net.ParseIP(host)
	if ip != nil {
		if isPrivateIP(ip) {
			return fmt.Errorf("webhook URL cannot point to private IP address: %s", ip.String())
		}
		return nil
	}

	// For hostnames, resolve and check all IPs
	ips, err := net.LookupHost(host)
	if err != nil {
		return fmt.Errorf("cannot resolve webhook host: %v", err)
	}
	for _, ipStr := range ips {
		ip := net.ParseIP(ipStr)
		if ip != nil && isPrivateIP(ip) {
			return fmt.Errorf("webhook URL resolves to private IP address: %s", ipStr)
		}
	}

	return nil
}

// isPrivateIP checks if an IP address is in a private/reserved range.
func isPrivateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	if ip.IsPrivate() {
		return true
	}
	// Check for additional reserved ranges
	for _, cidr := range []string{
		"100.64.0.0/10",     // Carrier-grade NAT
		"192.0.0.0/24",      // IETF protocol assignments
		"192.0.2.0/24",      // TEST-NET-1
		"198.51.100.0/24",   // TEST-NET-2
		"203.0.113.0/24",    // TEST-NET-3
		"224.0.0.0/4",       // Multicast
		"240.0.0.0/4",       // Reserved
	} {
		_, ipNet, err := net.ParseCIDR(cidr)
		if err != nil {
			continue
		}
		if ipNet.Contains(ip) {
			return true
		}
	}
	return false
}

func listWebhooksHandler(nw *gateway.NodeWebhook) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":   "success",
			"webhooks": nw.GetAllWebhooks(),
		})
	}
}

func getWebhooksHandler(nw *gateway.NodeWebhook) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Param("nodeID")
		c.JSON(http.StatusOK, gin.H{
			"status":   "success",
			"node_id":  nodeID,
			"webhooks": nw.GetWebhooks(nodeID),
		})
	}
}

func deleteWebhooksHandler(nw *gateway.NodeWebhook) gin.HandlerFunc {
	return func(c *gin.Context) {
		nodeID := c.Param("nodeID")
		nw.ClearWebhooks(nodeID)
		c.JSON(http.StatusOK, gin.H{
			"status":  "success",
			"node_id": nodeID,
			"message": "Webhooks cleared",
		})
	}
}
