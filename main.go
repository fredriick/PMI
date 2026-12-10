package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"proxymesh/federation"
	"proxymesh/gateway"
	"proxymesh/internal/config"
	"proxymesh/internal/grpc"
	"proxymesh/internal/migrations"
	"proxymesh/internal/subnet"
	"proxymesh/matchmaker"
	"proxymesh/payout"
)

func main() {
	cfg, err := config.Load("config.yaml")
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	redisClient, err := matchmaker.NewRedisClient(&cfg.Redis)
	if err != nil {
		log.Fatalf("Failed to connect to Redis: %v", err)
	}
	defer redisClient.Close()

	migrator := migrations.NewMigrationRunner(redisClient.Client(), migrations.GetMigrations())
	if err := migrator.Run(context.Background()); err != nil {
		log.Printf("Warning: migrations failed: %v", err)
	} else {
		log.Println("Database migrations completed")
	}

	geoip := gateway.NewGeoIPService()

	mm := matchmaker.NewMatchmaker(redisClient, cfg.Gateway.CircuitBreakerThreshold, cfg.Matchmaker.CooldownTTLMinutes, geoip.Lookup)

	var subnetAllocator *subnet.SubnetAllocator
	if cfg.Subnet.Enabled {
		subnetAllocator = subnet.NewSubnetAllocator(redisClient.Client())
		if err := subnetAllocator.RegisterPool(cfg.Subnet.Prefix, cfg.Subnet.PrefixLen); err != nil {
			log.Printf("Warning: failed to register subnet pool: %v", err)
		} else {
			log.Printf("Subnet pool registered: %s/%d", cfg.Subnet.Prefix, cfg.Subnet.PrefixLen)
		}
	}

	compliance := gateway.NewComplianceService(&cfg.Compliance)

	tracer, err := gateway.InitTracing("gateway", cfg.Gateway.TracingEnabled)
	if err != nil {
		log.Printf("Warning: failed to initialize tracing: %v", err)
	}

	var rateLimiter gateway.RateLimiter
	if cfg.Gateway.RateLimitDistributed {
		rateLimiter = gateway.NewDistributedRateLimiter(redisClient.Client(), cfg.Gateway.RateLimitRequests, cfg.Gateway.RateLimitWindowSeconds)
		log.Printf("Using distributed rate limiter (Redis)")
	} else {
		rateLimiter = gateway.NewLocalRateLimiter(cfg.Gateway.RateLimitRequests, cfg.Gateway.RateLimitWindowSeconds)
		log.Printf("Using local rate limiter (in-memory)")
	}

	gw := gateway.NewGateway(cfg, mm, compliance, tracer, rateLimiter, redisClient.Client())

	apiKeyService := gateway.NewAPIKeyService(redisClient.Client())
	gw.SetAPIKeyService(apiKeyService)

	auditLogger, err := gateway.NewAuditLogger("audit.log", redisClient.Client())
	if err != nil {
		log.Printf("Warning: failed to create audit logger: %v", err)
	} else {
		defer auditLogger.Close()
		log.Printf("Audit logging enabled")
	}

	promPusher := gateway.NewPrometheusPusher(&cfg.Prometheus)
	if cfg.Prometheus.Enabled {
		promPusher.Start()
		log.Printf("Prometheus metrics pusher started")
	}

	gw.SetPrometheusPusher(promPusher)

	payoutSvc := payout.NewPayoutService(mm, nil)

	fedSvc := federation.NewFederationService(cfg, mm)
	if err := fedSvc.Start(); err != nil {
		log.Printf("Warning: failed to start federation: %v", err)
	}

	nodeWebhook := gateway.NewNodeWebhook(3)
	gw.SetNodeWebhook(nodeWebhook)

	setupAdminRoutes(gw.Router(), mm, subnetAllocator, apiKeyService, auditLogger, gw.RequestID(), payoutSvc, nodeWebhook, gw)
	setupPeerRoutes(gw.Router(), mm, payoutSvc, redisClient.Client())

	config.OnChange(func(newCfg *config.Config) {
		gw.ApplyConfig(newCfg)
		log.Printf("Config reloaded: applied live changes for rate_limit=%d cooldown=%dm cb_threshold=%d",
			newCfg.Gateway.RateLimitRequests,
			newCfg.Matchmaker.CooldownTTLMinutes,
			newCfg.Gateway.CircuitBreakerThreshold)
	})
	log.Printf("Config change handler registered")

	config.Watch()
	log.Printf("Config watcher started")

	server, err := gw.StartServer()
	if err != nil {
		log.Fatalf("Failed to create server: %v", err)
	}
	log.Printf("Server object created")

	go func() {
		log.Printf("Starting Gateway on %s:%d", cfg.Gateway.Host, cfg.Gateway.Port)
		if cfg.Gateway.MTLSEnabled {
			err = server.ListenAndServeTLS(cfg.Gateway.ServerCertPath, cfg.Gateway.ServerKeyPath)
		} else {
			err = server.ListenAndServe()
		}
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("Failed to start gateway: %v", err)
		}
	}()

	go func() {
		peerServer := grpc.NewPeerServer(cfg, mm)
		if err := peerServer.Start(9000); err != nil {
			log.Printf("gRPC server error: %v", err)
		}
	}()

	go gw.StartNodeBroadcast()
	log.Println("WebSocket broadcast started")

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")

	mm.StopHealthCheck()
	mm.StopCooldownCleanup()

	if promPusher != nil {
		promPusher.Stop()
		log.Println("Prometheus pusher stopped")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Printf("Server forced to shutdown: %v", err)
	}

	log.Println("Server exited")
}
