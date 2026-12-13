package gateway

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"go.opentelemetry.io/otel/attribute"
	"proxymesh/gateway/web"
	"proxymesh/internal/config"
	"proxymesh/internal/models"
	"proxymesh/matchmaker"
)

type Gateway struct {
	router                  *gin.Engine
	matchmaker              *matchmaker.Matchmaker
	compliance              *ComplianceService
	rateLimiter             *TieredRateLimiter
	tracing                 *Tracer
	webUI                   *web.WebUI
	apiKeyService           *APIKeyService
	prometheusPusher        *PrometheusPusher
	auditLogger             *AuditLogger
	config                  *config.GatewayConfig
	redisConfig             *config.RedisConfig
	matchmakerConfig        *config.MatchmakerConfig
	connPool                *ConnPool
	wsHub                   *Hub
	requestID               *RequestIDGenerator
	circuitBreakerThreshold int
	nodeWebhook             *NodeWebhook
	nodeFailures            map[string]int
	nodeConnections         map[string]int64
	rateLimitTiers          *RateLimitTiers
	requestLogger           *HTTPRequestLogger
	scalingPolicyManager    *ScalingPolicyManager
	redis                   *redis.Client
	adminRateLimiter        *LocalRateLimiter
	mu                      sync.RWMutex
}

func (g *Gateway) Router() *gin.Engine {
	return g.router
}

func (g *Gateway) RequestID() *RequestIDGenerator {
	return g.requestID
}

func (g *Gateway) SetAPIKeyService(svc *APIKeyService) {
	g.apiKeyService = svc
}

func (g *Gateway) SetPrometheusPusher(p *PrometheusPusher) {
	g.prometheusPusher = p
}

func (g *Gateway) SetNodeWebhook(nw *NodeWebhook) {
	g.nodeWebhook = nw
}

func (g *Gateway) NodeWebhook() *NodeWebhook {
	return g.nodeWebhook
}

func (g *Gateway) RequestLogger() *HTTPRequestLogger {
	return g.requestLogger
}

func (g *Gateway) AdminRateLimitMiddleware() gin.HandlerFunc {
	return g.adminRateLimiter.Middleware()
}

func (g *Gateway) ReloadCompliance(cfg *config.ComplianceConfig) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.compliance = NewComplianceService(cfg)
}

func (g *Gateway) ApplyConfig(cfg *config.Config) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.config = &cfg.Gateway
	g.redisConfig = &cfg.Redis
	g.matchmakerConfig = &cfg.Matchmaker

	if g.rateLimiter != nil && g.rateLimiter.limiter != nil {
		g.rateLimiter.limiter.SetLimit(cfg.Gateway.RateLimitRequests)
		g.rateLimiter.limiter.SetWindow(time.Duration(cfg.Gateway.RateLimitWindowSeconds) * time.Second)
	}

	g.circuitBreakerThreshold = cfg.Gateway.CircuitBreakerThreshold

	if g.requestID != nil {
		g.requestID.SetPrefix(cfg.Gateway.RequestIDPrefix)
		g.requestID.SetFormat(cfg.Gateway.RequestIDFormat)
	}

	if g.requestLogger != nil {
		g.requestLogger.SetEnabled(cfg.Gateway.RequestLoggingEnabled)
	}

	if g.matchmaker != nil {
		g.matchmaker.SetCooldownTTL(time.Duration(cfg.Matchmaker.CooldownTTLMinutes) * time.Minute)
	}

	g.compliance = NewComplianceService(&cfg.Compliance)

	log.Printf("Hot config applied: rate_limit=%d window=%ds cb_threshold=%d cooldown=%ds", cfg.Gateway.RateLimitRequests, cfg.Gateway.RateLimitWindowSeconds, cfg.Gateway.CircuitBreakerThreshold, cfg.Matchmaker.CooldownTTLMinutes)
}

func NewGateway(cfg *config.Config, mm *matchmaker.Matchmaker, comp *ComplianceService, tracer *Tracer, rateLimiter RateLimiter, redisClient *redis.Client) *Gateway {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())

	if cfg.Gateway.Compression.Enabled {
		rc := NewResponseCompressor(cfg.Gateway.Compression.Enabled, cfg.Gateway.Compression.Level)
		router.Use(rc.Middleware())
	}

	connPool := NewConnPool(10, 5*time.Second)
	requestID := NewRequestIDGenerator(cfg.Gateway.RequestIDPrefix, cfg.Gateway.RequestIDFormat, redisClient)

	rateLimitTiers := NewRateLimitTiers(redisClient)
	tieredLimiter := NewTieredRateLimiter(rateLimiter, rateLimitTiers)
	requestLogger := NewRequestLogger(redisClient, cfg.Gateway.RequestLoggingEnabled)
	scalingPolicyManager := NewScalingPolicyManager()

	gw := &Gateway{
		router:                  router,
		matchmaker:              mm,
		compliance:              comp,
		rateLimiter:             tieredLimiter,
		tracing:                 tracer,
		webUI:                   web.NewWebUI(mm),
		apiKeyService:           nil,
		prometheusPusher:        nil,
		auditLogger:             nil,
		config:                  &cfg.Gateway,
		redisConfig:             &cfg.Redis,
		matchmakerConfig:        &cfg.Matchmaker,
		connPool:                connPool,
		wsHub:                   NewHub(),
		requestID:               requestID,
		circuitBreakerThreshold: cfg.Gateway.CircuitBreakerThreshold,
		nodeWebhook:             NewNodeWebhook(3),
		nodeFailures:            make(map[string]int),
		nodeConnections:         make(map[string]int64),
		rateLimitTiers:          rateLimitTiers,
		requestLogger:           requestLogger,
		adminRateLimiter:        NewLocalRateLimiter(30, 60),
		scalingPolicyManager:    scalingPolicyManager,
		redis:                   redisClient,
	}

	gw.setupRoutes()
	gw.setupWebSocket()
	go gw.wsHub.Run()
	go gw.scalingPolicyManager.StartEvaluationLoop(mm, 1*time.Minute)
	return gw
}

func (g *Gateway) setupRoutes() {
	InitLogger(LevelInfo, "")
	SetupMetricsRoutes(g.router)
	g.router.Use(g.requestID.Middleware())
	if g.requestLogger != nil {
		g.router.Use(g.requestLogger.Middleware())
	}
	g.router.Use(g.rateLimiter.Middleware())

	g.router.GET("/health", g.healthHandler)
	g.router.GET("/dashboard", g.serveDashboard)
	g.router.GET("/", func(c *gin.Context) { c.File("web/index.html") })
	g.router.GET("/docs.html", func(c *gin.Context) { c.File("web/docs.html") })
	g.router.GET("/favicon.ico", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	g.router.GET("/v1/health", g.healthHandler)
	g.router.GET("/v1/metrics", func(c *gin.Context) {
		c.Header("Content-Type", "text/plain")
		c.String(200, metrics.String())
	})
	g.router.GET("/v1/dashboard", g.serveDashboard)
	g.router.GET("/api/admin/config", g.getConfigHandler)
	g.router.POST("/api/admin/config", g.updateConfigHandler)
	g.router.GET("/api/admin/theme", g.getThemeHandler)
	g.router.POST("/api/admin/theme", g.setThemeHandler)

	g.router.StaticFile("/logo.svg", "web/logo.svg")

	g.webUI.RegisterRoutes(g.router)

	g.router.Use(g.authMiddleware())
	g.router.Use(g.tracingMiddleware())

	proxy := g.router.Group("/")
	proxy.Use(g.requireMinScope("read"))
	{
		proxy.Any("/v1/:path", g.proxyHandler)
		proxy.Any("/v1/", g.proxyHandler)
		proxy.Any("/:path", g.proxyHandler)
	}
}

func (g *Gateway) healthHandler(c *gin.Context) {
	status := gin.H{
		"status":  "healthy",
		"version": "1.0.0",
	}
	c.JSON(http.StatusOK, status)
}

func (g *Gateway) serveDashboard(c *gin.Context) {
	// Security headers
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("X-XSS-Protection", "1; mode=block")
	c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self' ws: wss:; font-src 'self'; object-src 'none'; base-uri 'self';")
	g.webUI.DashboardHandler(c)
}

func (g *Gateway) authMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path

		if path == "/" || path == "/docs.html" || path == "/health" || path == "/metrics" || path == "/dashboard" ||
			path == "/peer" || strings.HasPrefix(path, "/peer/") ||
			strings.HasPrefix(path, "/api/") ||
			path == "/favicon.ico" || path == "/ws" ||
			path == "/v1/health" || path == "/v1/metrics" || path == "/v1/dashboard" ||
			strings.HasPrefix(path, "/v1/api/") {
			c.Next()
			return
		}

		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			authHeader = c.Request.Header.Get("Proxy-Authorization")
		}

		if authHeader == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "Missing authentication",
			})
			return
		}

		if g.apiKeyService != nil {
			key := extractBearerToken(authHeader)
			if key == "" {
				key = authHeader
			}
			scope, err := g.apiKeyService.ValidateKey(key)
			if err != nil || scope == "" {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
					"error": "Invalid API key",
				})
				return
			}
			c.Set("api_key", key)
			c.Set("api_key_scope", scope)
		}

		c.Next()
	}
}

func (g *Gateway) requireScope(requiredScope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if g.apiKeyService == nil {
			c.Next()
			return
		}
		key, _ := c.Get("api_key")
		rawKey, ok := key.(string)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Missing API key"})
			return
		}
		if !g.apiKeyService.HasScope(rawKey, requiredScope) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Insufficient scope"})
			return
		}
		c.Next()
	}
}

func (g *Gateway) requireMinScope(minScope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if g.apiKeyService == nil {
			c.Next()
			return
		}
		scope, exists := c.Get("api_key_scope")
		if !exists {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Missing API key"})
			return
		}
		scopeStr, ok := scope.(string)
		if !ok || scopeStr == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Missing API key scope"})
			return
		}
		if scopeLevel(scopeStr) < scopeLevel(minScope) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error": "Insufficient scope",
				"scope": scopeStr,
			})
			return
		}
		c.Next()
	}
}

func (g *Gateway) tracingMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if g.tracing != nil {
			ctx, span := g.tracing.StartSpan(c.Request.Context(), "gateway.request",
				attribute.String("http.method", c.Request.Method),
				attribute.String("http.url", c.Request.URL.String()),
			)
			c.Request = c.Request.WithContext(ctx)
			c.Next()
			span.End()
		} else {
			c.Next()
		}
	}
}

func extractBearerToken(auth string) string {
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	return ""
}

func (g *Gateway) proxyHandler(c *gin.Context) {
	req, err := g.extractProxyRequest(c)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	metrics.IncRequestsTotal()

	if err := g.checkCompliance(req); err != nil {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}

	start := time.Now()

	node, err := g.selectOrReuseNode(req)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}

	latency := time.Since(start).Milliseconds()

	metrics.IncNodesSelected()
	metrics.AddLatency(latency)

	c.Header("X-Proxy-Node-ID", node.ID)
	c.Header("X-Proxy-Latency", fmt.Sprintf("%d", latency))

	localAddr := g.bindToIPv6Subnet(node)
	c.Header("X-Proxy-Local-Addr", localAddr)

	g.forwardRequest(c, node, localAddr)
}

func (g *Gateway) extractProxyRequest(c *gin.Context) (*models.ProxyRequest, error) {
	target := c.Param("path")
	if target == "" {
		target = c.Query("url")
	}
	if target == "" {
		target = c.Request.URL.Path
	}

	user, pass, hasAuth := c.Request.BasicAuth()
	if !hasAuth {
		user = c.Query("user")
		pass = c.Query("pass")
	}

	sessionID := c.Query("session")
	if sessionID == "" {
		sessionID = g.extractSessionFromPath(target)
	}

	return &models.ProxyRequest{
		User:      user,
		Password:  pass,
		Target:    target,
		Country:   g.extractTarget(c, "country"),
		City:      g.extractTarget(c, "city"),
		SessionID: sessionID,
	}, nil
}

func (g *Gateway) checkCompliance(req *models.ProxyRequest) error {
	if g.compliance.IsBlocked(req.Target) {
		return fmt.Errorf("target domain is blocked")
	}
	if g.compliance.KYCRequired && !g.validateKYC(req.User) {
		return fmt.Errorf("KYC verification required")
	}
	return nil
}

func (g *Gateway) selectOrReuseNode(req *models.ProxyRequest) (*models.Node, error) {
	var node *models.Node
	var err error

	if req.SessionID != "" {
		nodeID, err := g.matchmaker.GetSessionNode(req.SessionID)
		if err == nil && nodeID != "" {
			node, err = g.matchmaker.GetNodeStatus(nodeID)
			if err == nil && node != nil && g.isNodeHealthy(node.ID) {
				return node, nil
			}
		}
	}

	node, err = g.matchmaker.SelectNode(req.Country, req.City, req.Target)
	if err != nil {
		return nil, err
	}

	if req.SessionID != "" {
		g.matchmaker.SetSessionNode(req.SessionID, node.ID, 3600)
	}

	return node, nil
}

func (g *Gateway) extractTarget(c *gin.Context, targetType string) string {
	path := c.Param("path")
	prefix := fmt.Sprintf("%s-", targetType)

	if idx := strings.Index(path, prefix); idx != -1 {
		rest := path[idx+len(prefix):]
		if endIdx := strings.Index(rest, "-"); endIdx != -1 {
			return rest[:endIdx]
		}
		return rest
	}

	return c.Query(targetType)
}

func (g *Gateway) extractSessionFromPath(path string) string {
	if path == "" {
		return ""
	}
	prefix := "session-"
	if idx := strings.Index(path, prefix); idx != -1 {
		rest := path[idx+len(prefix):]
		if endIdx := strings.Index(rest, "-"); endIdx != -1 {
			return rest[:endIdx]
		}
		if endIdx := strings.Index(rest, "/"); endIdx != -1 {
			return rest[:endIdx]
		}
		return rest
	}
	return ""
}

func (g *Gateway) isNodeHealthy(nodeID string) bool {
	// Check circuit breaker state
	breakers := g.matchmaker.GetCircuitBreakers()
	if cb, exists := breakers[nodeID]; exists {
		if cb.State == "open" {
			return false
		}
	}

	// Check health score
	health := g.matchmaker.GetHealthScore(nodeID)
	if health == nil {
		// No health data yet - assume healthy to allow initial connections
		return true
	}

	// Consider node healthy if overall score >= 50
	return health.OverallScore >= 50
}

func (g *Gateway) bindToIPv6Subnet(node *models.Node) string {
	if node.IPv6Subnet != "" {
		ip := net.ParseIP(node.IPv6Subnet)
		if ip != nil {
			// Create a copy to avoid mutating the parsed IP slice
			ipCopy := make(net.IP, len(ip))
			copy(ipCopy, ip)
			// Use timestamp-based interface ID for the last byte (EUI-64 alternative)
			ipCopy[15] = byte(time.Now().UnixNano() & 0xFF)
			return ipCopy.String()
		}
	}
	return node.IP
}

func (g *Gateway) forwardRequest(c *gin.Context, node *models.Node, localAddr string) {
	defer g.matchmaker.DecrementNodeLoad(node.ID)

	target := c.Query("url")
	if target == "" {
		target = c.Param("path")
	}

	targetHost := g.extractHostFromTarget(target)
	if targetHost == "" {
		g.recordFailure(node.ID)
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
			"error": "Invalid target URL: unable to extract host",
		})
		return
	}

	conn, err := g.connPool.Get(node.IP)
	if err != nil {
		g.recordFailure(node.ID)
		c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{
			"error": "Failed to connect to node: " + err.Error(),
		})
		return
	}
	defer conn.Close()

	connectReq := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", targetHost, targetHost)
	_, err = conn.Write([]byte(connectReq))
	if err != nil {
		g.recordFailure(node.ID)
		c.AbortWithStatusJSON(http.StatusBadGateway, gin.H{
			"error": "Failed to send CONNECT to node",
		})
		return
	}

	buf := make([]byte, 1024)
	conn.Read(buf)

	g.recordSuccess(node.ID)
	c.JSON(http.StatusOK, gin.H{
		"status":    "connected",
		"node_id":   node.ID,
		"localAddr": localAddr,
		"target":    targetHost,
	})
}

func (g *Gateway) extractHostFromTarget(target string) string {
	if target == "" {
		return ""
	}

	target = strings.TrimPrefix(target, "http://")
	target = strings.TrimPrefix(target, "https://")

	if idx := strings.Index(target, "/"); idx != -1 {
		target = target[:idx]
	}

	if idx := strings.Index(target, "?"); idx != -1 {
		target = target[:idx]
	}

	return target
}

func (g *Gateway) recordFailure(nodeID string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.nodeFailures[nodeID]++
	metrics.IncRequestsFailed()
	if g.nodeFailures[nodeID] >= g.circuitBreakerThreshold {
		g.matchmaker.RecordFailure(nodeID)
	}
}

func (g *Gateway) recordSuccess(nodeID string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.nodeFailures[nodeID] = 0
	metrics.IncRequestsSuccess()
	g.matchmaker.RecordSuccess(nodeID)
}

func (g *Gateway) validateKYC(username string) bool {
	return true
}

func (g *Gateway) StartServer() (*http.Server, error) {
	addr := fmt.Sprintf("%s:%d", g.config.Host, g.config.Port)

	server := &http.Server{
		Addr:    addr,
		Handler: g.router,
	}

	if g.config.MTLSEnabled {
		tlsConfig, err := g.buildTLSConfig()
		if err != nil {
			return nil, fmt.Errorf("failed to build TLS config: %w", err)
		}
		server.TLSConfig = tlsConfig
		return server, nil
	}

	return server, nil
}

func (g *Gateway) buildTLSConfig() (*tls.Config, error) {
	caCert, err := os.ReadFile(g.config.CACertPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read CA cert: %w", err)
	}

	caCertPool := x509.NewCertPool()
	if !caCertPool.AppendCertsFromPEM(caCert) {
		return nil, fmt.Errorf("failed to add CA cert to pool")
	}

	return &tls.Config{
		ClientCAs:  caCertPool,
		ClientAuth: tls.RequestClientCert,
	}, nil
}

func (g *Gateway) Start() error {
	server, err := g.StartServer()
	if err != nil {
		return err
	}

	if g.config.MTLSEnabled {
		return server.ListenAndServeTLS(g.config.ServerCertPath, g.config.ServerKeyPath)
	}
	return server.ListenAndServe()
}

func (g *Gateway) Shutdown(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	Info("Gateway shutting down", nil)
	return nil
}

func (g *Gateway) getConfigHandler(c *gin.Context) {
	safeConfig := gin.H{
		"host":                        g.config.Host,
		"port":                        g.config.Port,
		"mtls_enabled":                g.config.MTLSEnabled,
		"circuit_breaker_threshold":   g.config.CircuitBreakerThreshold,
		"rate_limit_requests":         g.config.RateLimitRequests,
		"rate_limit_window_seconds":   g.config.RateLimitWindowSeconds,
		"rate_limit_distributed":      g.config.RateLimitDistributed,
		"tracing_enabled":             g.config.TracingEnabled,
		"cooldown_seconds":            g.config.CooldownSeconds,
		"request_timeout_seconds":     g.config.RequestTimeoutSeconds,
		"idle_timeout_seconds":        g.config.IdleTimeoutSeconds,
		"read_header_timeout_seconds": g.config.ReadHeaderTimeoutSeconds,
		"request_id_prefix":           g.config.RequestIDPrefix,
		"request_id_format":           g.config.RequestIDFormat,
		"compression":                 g.config.Compression,
		"request_logging_enabled":     g.config.RequestLoggingEnabled,
	}
	c.JSON(http.StatusOK, gin.H{
		"status": "success",
		"config": safeConfig,
	})
}

func (g *Gateway) updateConfigHandler(c *gin.Context) {
	var updates map[string]interface{}
	if err := c.ShouldBindJSON(&updates); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var applied []string
	var needsRestart []string

	g.mu.Lock()

	// Apply gateway config updates
	if gw, ok := updates["gateway"].(map[string]interface{}); ok {
		if err := g.applyGatewayConfig(gw, &applied, &needsRestart); err != nil {
			g.mu.Unlock()
			c.JSON(http.StatusBadRequest, gin.H{
				"status":  "error",
				"message": fmt.Sprintf("config update failed: %v", err),
			})
			return
		}
	}

	// Apply redis config updates
	if r, ok := updates["redis"].(map[string]interface{}); ok {
		if err := g.applyRedisConfig(r, &applied, &needsRestart); err != nil {
			g.mu.Unlock()
			c.JSON(http.StatusBadRequest, gin.H{
				"status":  "error",
				"message": fmt.Sprintf("config update failed: %v", err),
			})
			return
		}
	}

	// Apply matchmaker config updates
	if mm, ok := updates["matchmaker"].(map[string]interface{}); ok {
		if err := g.applyMatchmakerConfig(mm, &applied, &needsRestart); err != nil {
			g.mu.Unlock()
			c.JSON(http.StatusBadRequest, gin.H{
				"status":  "error",
				"message": fmt.Sprintf("config update failed: %v", err),
			})
			return
		}
	}

	// Apply compliance config updates
	if cf, ok := updates["compliance"].(map[string]interface{}); ok {
		if err := g.applyComplianceConfig(cf, &applied, &needsRestart); err != nil {
			g.mu.Unlock()
			c.JSON(http.StatusBadRequest, gin.H{
				"status":  "error",
				"message": fmt.Sprintf("config update failed: %v", err),
			})
			return
		}
	}

	if len(applied) > 0 || len(needsRestart) > 0 {
		if err := config.Save(); err != nil {
			log.Printf("Warning: failed to persist config to file: %v", err)
		}
	}

	// Build applied config snapshot while holding the lock
	var appliedCfg *config.Config
	if len(applied) > 0 {
		appliedCfg = &config.Config{
			Gateway:    *g.config,
			Redis:      *g.redisConfig,
			Matchmaker: *g.matchmakerConfig,
		}
		if g.compliance != nil {
			appliedCfg.Compliance = config.ComplianceConfig{
				BlockedDomains: g.compliance.BlockedDomains,
				KYCRequired:    g.compliance.KYCRequired,
			}
		}
	}

	g.mu.Unlock()

	// Validate and apply outside the lock to avoid deadlock with ApplyConfig's internal locking
	if appliedCfg != nil {
		if err := appliedCfg.Validate(); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"status":  "error",
				"message": fmt.Sprintf("config validation failed: %v", err),
			})
			return
		}

		g.ApplyConfig(appliedCfg)
	}

	msg := "Config updated."
	if len(needsRestart) > 0 {
		msg += fmt.Sprintf(" %d change(s) require restart: %s.", len(needsRestart), strings.Join(needsRestart, ", "))
	}
	if len(applied) > 0 {
		msg += fmt.Sprintf(" %d change(s) applied live.", len(applied))
	}

	c.JSON(http.StatusOK, gin.H{
		"status":       "success",
		"message":      msg,
		"applied":      applied,
		"needsRestart": needsRestart,
	})
}

func (g *Gateway) applyGatewayConfig(updates map[string]interface{}, applied, needsRestart *[]string) error {
	setters := map[string]func(interface{}) error{
		"host": func(v interface{}) error { return g.setString(&g.config.Host, v, "gateway.host") },
		"port": func(v interface{}) error { return g.setInt(&g.config.Port, v, "gateway.port", 1, 65535, needsRestart) },
		"circuit_breaker_threshold": func(v interface{}) error {
			return g.setInt(&g.config.CircuitBreakerThreshold, v, "gateway.circuit_breaker_threshold", 1, 10000, applied)
		},
		"rate_limit_requests": func(v interface{}) error {
			return g.setInt(&g.config.RateLimitRequests, v, "gateway.rate_limit_requests", 1, 1000000, applied)
		},
		"rate_limit_window_seconds": func(v interface{}) error {
			return g.setInt(&g.config.RateLimitWindowSeconds, v, "gateway.rate_limit_window_seconds", 1, 86400, applied)
		},
		"rate_limit_distributed": func(v interface{}) error {
			return g.setBool(&g.config.RateLimitDistributed, v, "gateway.rate_limit_distributed", needsRestart)
		},
		"cooldown_seconds": func(v interface{}) error {
			return g.setInt(&g.config.CooldownSeconds, v, "gateway.cooldown_seconds", 0, 86400, applied)
		},
		"request_timeout_seconds": func(v interface{}) error {
			return g.setInt(&g.config.RequestTimeoutSeconds, v, "gateway.request_timeout_seconds", 1, 3600, needsRestart)
		},
		"idle_timeout_seconds": func(v interface{}) error {
			return g.setInt(&g.config.IdleTimeoutSeconds, v, "gateway.idle_timeout_seconds", 1, 3600, needsRestart)
		},
		"read_header_timeout_seconds": func(v interface{}) error {
			return g.setInt(&g.config.ReadHeaderTimeoutSeconds, v, "gateway.read_header_timeout_seconds", 1, 3600, needsRestart)
		},
		"request_id_prefix": func(v interface{}) error {
			return g.setString(&g.config.RequestIDPrefix, v, "gateway.request_id_prefix")
		},
		"request_id_format": func(v interface{}) error {
			return g.setString(&g.config.RequestIDFormat, v, "gateway.request_id_format")
		},
		"tracing_enabled": func(v interface{}) error {
			return g.setBool(&g.config.TracingEnabled, v, "gateway.tracing_enabled", needsRestart)
		},
		"request_logging_enabled": func(v interface{}) error {
			return g.setBool(&g.config.RequestLoggingEnabled, v, "gateway.request_logging_enabled", applied)
		},
		"mtls_enabled": func(v interface{}) error {
			return g.setBool(&g.config.MTLSEnabled, v, "gateway.mtls_enabled", needsRestart)
		},
		"ca_cert_path": func(v interface{}) error {
			return g.setString(&g.config.CACertPath, v, "gateway.ca_cert_path", needsRestart)
		},
		"server_cert_path": func(v interface{}) error {
			return g.setString(&g.config.ServerCertPath, v, "gateway.server_cert_path", needsRestart)
		},
		"server_key_path": func(v interface{}) error {
			return g.setString(&g.config.ServerKeyPath, v, "gateway.server_key_path", needsRestart)
		},
	}

	var errs []string

	if comp, ok := updates["compression"].(map[string]interface{}); ok {
		if v, ok := comp["enabled"].(bool); ok {
			g.config.Compression.Enabled = v
			config.Set("gateway.compression.enabled", v)
			*applied = append(*applied, "compression.enabled")
		}
		if v, ok := comp["level"].(float64); ok {
			if v >= 1 && v <= 9 {
				g.config.Compression.Level = int(v)
				config.Set("gateway.compression.level", int(v))
				*applied = append(*applied, "compression.level")
			} else {
				errs = append(errs, fmt.Sprintf("gateway.compression.level must be between 1 and 9"))
			}
		}
	}

	for key, setter := range setters {
		if v, ok := updates[key]; ok {
			if err := setter(v); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (g *Gateway) applyRedisConfig(updates map[string]interface{}, applied, needsRestart *[]string) error {
	setters := map[string]func(interface{}) error{
		"host": func(v interface{}) error { return g.setString(&g.redisConfig.Host, v, "redis.host", needsRestart) },
		"port": func(v interface{}) error {
			return g.setInt(&g.redisConfig.Port, v, "redis.port", 1, 65535, needsRestart)
		},
		"password": func(v interface{}) error {
			return g.setString(&g.redisConfig.Password, v, "redis.password", needsRestart)
		},
		"db": func(v interface{}) error { return g.setInt(&g.redisConfig.DB, v, "redis.db", 0, 15, needsRestart) },
		"pool_size": func(v interface{}) error {
			return g.setInt(&g.redisConfig.PoolSize, v, "redis.pool_size", 1, 1000, needsRestart)
		},
		"max_retries": func(v interface{}) error {
			return g.setInt(&g.redisConfig.MaxRetries, v, "redis.max_retries", 0, 10, applied)
		},
		"cluster_enabled": func(v interface{}) error {
			return g.setBool(&g.redisConfig.ClusterEnabled, v, "redis.cluster_enabled", needsRestart)
		},
	}

	var errs []string

	if v, ok := updates["cluster_addrs"].([]interface{}); ok {
		addrs := make([]string, 0, len(v))
		for _, addr := range v {
			if s, ok := addr.(string); ok {
				addrs = append(addrs, s)
			}
		}
		if len(addrs) > 0 {
			g.redisConfig.ClusterAddrs = addrs
			config.Set("redis.cluster_addrs", addrs)
			*needsRestart = append(*needsRestart, "redis.cluster_addrs")
		}
	}

	for key, setter := range setters {
		if v, ok := updates[key]; ok {
			if err := setter(v); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (g *Gateway) applyMatchmakerConfig(updates map[string]interface{}, applied, needsRestart *[]string) error {
	setters := map[string]func(interface{}) error{
		"host": func(v interface{}) error {
			return g.setString(&g.matchmakerConfig.Host, v, "matchmaker.host", needsRestart)
		},
		"port": func(v interface{}) error {
			return g.setInt(&g.matchmakerConfig.Port, v, "matchmaker.port", 1, 65535, needsRestart)
		},
		"pool_size": func(v interface{}) error {
			return g.setInt(&g.matchmakerConfig.PoolSize, v, "matchmaker.pool_size", 1, 1000, needsRestart)
		},
		"cooldown_ttl_minutes": func(v interface{}) error {
			return g.setInt(&g.matchmakerConfig.CooldownTTLMinutes, v, "matchmaker.cooldown_ttl_minutes", 1, 10080, applied)
		},
	}

	var errs []string

	for key, setter := range setters {
		if v, ok := updates[key]; ok {
			if err := setter(v); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (g *Gateway) applyComplianceConfig(updates map[string]interface{}, applied, needsRestart *[]string) error {
	if v, ok := updates["kyc_required"].(bool); ok {
		if g.compliance != nil {
			g.compliance.KYCRequired = v
		}
		config.Set("compliance.kyc_required", v)
		*applied = append(*applied, "compliance.kyc_required")
	}
	if domains, ok := updates["blocked_domains"].([]interface{}); ok {
		domainList := make([]string, 0, len(domains))
		for _, d := range domains {
			if s, ok := d.(string); ok {
				domainList = append(domainList, s)
			}
		}
		if g.compliance != nil {
			g.compliance.BlockedDomains = domainList
		}
		config.Set("compliance.blocked_domains", domainList)
		*applied = append(*applied, "compliance.blocked_domains")
	}
	return nil
}

func (g *Gateway) setString(ptr *string, v interface{}, configKey string, lists ...*[]string) error {
	if s, ok := v.(string); ok {
		*ptr = s
		config.Set(configKey, s)
		if len(lists) > 0 {
			*lists[0] = append(*lists[0], configKey)
		}
		return nil
	}
	return fmt.Errorf("invalid type for %s", configKey)
}

func (g *Gateway) setBool(ptr *bool, v interface{}, configKey string, lists ...*[]string) error {
	if b, ok := v.(bool); ok {
		*ptr = b
		config.Set(configKey, b)
		if len(lists) > 0 {
			*lists[0] = append(*lists[0], configKey)
		}
		return nil
	}
	return fmt.Errorf("invalid type for %s", configKey)
}

func (g *Gateway) setInt(ptr *int, v interface{}, configKey string, min, max int, lists ...*[]string) error {
	switch val := v.(type) {
	case float64:
		i := int(val)
		if i < min || i > max {
			return fmt.Errorf("%s must be between %d and %d", configKey, min, max)
		}
		*ptr = i
		config.Set(configKey, i)
		if len(lists) > 0 {
			*lists[0] = append(*lists[0], configKey)
		}
		return nil
	case int:
		if val < min || val > max {
			return fmt.Errorf("%s must be between %d and %d", configKey, min, max)
		}
		*ptr = val
		config.Set(configKey, val)
		if len(lists) > 0 {
			*lists[0] = append(*lists[0], configKey)
		}
		return nil
	}
	return fmt.Errorf("invalid type for %s", configKey)
}

func (g *Gateway) getThemeHandler(c *gin.Context) {
	theme := "dark"
	if g.redis != nil {
		val, err := g.redis.Get(c, "user:theme:dashboard").Result()
		if err == nil && (val == "dark" || val == "light") {
			theme = val
		}
	}

	c.JSON(http.StatusOK, gin.H{"theme": theme})
}

func (g *Gateway) setThemeHandler(c *gin.Context) {
	var req struct {
		Theme string `json:"theme" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.Theme != "dark" && req.Theme != "light" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid theme"})
		return
	}

	if g.redis != nil {
		g.redis.Set(c, "user:theme:dashboard", req.Theme, 0)
	}

	c.JSON(http.StatusOK, gin.H{"status": "success", "theme": req.Theme})
}
