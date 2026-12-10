package config

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/spf13/viper"
)

type Config struct {
	Gateway    GatewayConfig    `mapstructure:"gateway"`
	Matchmaker MatchmakerConfig `mapstructure:"matchmaker"`
	Redis      RedisConfig      `mapstructure:"redis"`
	Compliance ComplianceConfig `mapstructure:"compliance"`
	Peer       PeerConfig       `mapstructure:"peer"`
	Subnet     SubnetConfig     `mapstructure:"subnet"`
	Pricing    PricingConfig    `mapstructure:"pricing"`
	Federation FederationConfig `mapstructure:"federation"`
	JWT        JWTConfig        `mapstructure:"jwt"`
	RBAC       RBACConfig       `mapstructure:"rbac"`
	Prometheus PrometheusConfig `mapstructure:"prometheus"`
}

type GatewayConfig struct {
	Host                     string            `mapstructure:"host"`
	Port                     int               `mapstructure:"port"`
	MTLSEnabled              bool              `mapstructure:"mtls_enabled"`
	CACertPath               string            `mapstructure:"ca_cert_path"`
	ServerCertPath           string            `mapstructure:"server_cert_path"`
	ServerKeyPath            string            `mapstructure:"server_key_path"`
	CircuitBreakerThreshold  int               `mapstructure:"circuit_breaker_threshold"`
	RateLimitRequests        int               `mapstructure:"rate_limit_requests"`
	RateLimitWindowSeconds   int               `mapstructure:"rate_limit_window_seconds"`
	RateLimitDistributed     bool              `mapstructure:"rate_limit_distributed"`
	TracingEnabled           bool              `mapstructure:"tracing_enabled"`
	CooldownSeconds          int               `mapstructure:"cooldown_seconds"`
	RequestTimeoutSeconds    int               `mapstructure:"request_timeout_seconds"`
	IdleTimeoutSeconds       int               `mapstructure:"idle_timeout_seconds"`
	ReadHeaderTimeoutSeconds int               `mapstructure:"read_header_timeout_seconds"`
	RequestIDPrefix          string            `mapstructure:"request_id_prefix"`
	RequestIDFormat          string            `mapstructure:"request_id_format"`
	Compression              CompressionConfig `mapstructure:"compression"`
	RequestLoggingEnabled    bool              `mapstructure:"request_logging_enabled"`
}

type CompressionConfig struct {
	Enabled bool `mapstructure:"enabled"`
	Level   int  `mapstructure:"level"`
}

type MatchmakerConfig struct {
	Host               string `mapstructure:"host"`
	Port               int    `mapstructure:"port"`
	PoolSize           int    `mapstructure:"pool_size"`
	CooldownTTLMinutes int    `mapstructure:"cooldown_ttl_minutes"`
}

type RedisConfig struct {
	Host            string   `mapstructure:"host"`
	Port            int      `mapstructure:"port"`
	Password        string   `mapstructure:"password"`
	DB              int      `mapstructure:"db"`
	ClusterEnabled  bool     `mapstructure:"cluster_enabled"`
	ClusterAddrs    []string `mapstructure:"cluster_addrs"`
	SentinelEnabled bool     `mapstructure:"sentinel_enabled"`
	SentinelAddrs   []string `mapstructure:"sentinel_addrs"`
	SentinelMaster  string   `mapstructure:"sentinel_master"`
	PoolSize        int      `mapstructure:"pool_size"`
	MaxRetries      int      `mapstructure:"max_retries"`
}

type ComplianceConfig struct {
	BlockedDomains []string `mapstructure:"blocked_domains"`
	KYCRequired    bool     `mapstructure:"kyc_required"`
}

type PeerConfig struct {
	MinBatteryPercent    int  `mapstructure:"min_battery_percent"`
	MaxCPUPercent        int  `mapstructure:"max_cpu_percent"`
	RequireUnmeteredWiFi bool `mapstructure:"require_unmetered_wifi"`
}

type SubnetConfig struct {
	Enabled   bool   `mapstructure:"enabled"`
	Prefix    string `mapstructure:"prefix"`
	PrefixLen int    `mapstructure:"prefix_len"`
}

type PricingConfig struct {
	Tiers []PricingTier `mapstructure:"tiers"`
}

type FederationConfig struct {
	Enabled           bool     `mapstructure:"enabled"`
	Regions           []string `mapstructure:"regions"`
	HeartbeatInterval int      `mapstructure:"heartbeat_interval_seconds"`
	SyncInterval      int      `mapstructure:"sync_interval_seconds"`
}

type PricingTier struct {
	Name          string  `mapstructure:"name"`
	MinGBMonthly  int     `mapstructure:"min_gb_monthly"`
	MaxGBMonthly  int     `mapstructure:"max_gb_monthly"`
	RatePerGBSent float64 `mapstructure:"rate_per_gb_sent"`
	RatePerGBRecv float64 `mapstructure:"rate_per_gb_recv"`
}

// Validate checks the configuration for validity.
func (c *Config) Validate() error {
	if c.Gateway.Port <= 0 || c.Gateway.Port > 65535 {
		return fmt.Errorf("gateway.port must be between 1 and 65535")
	}
	if c.Gateway.CircuitBreakerThreshold <= 0 {
		return fmt.Errorf("gateway.circuit_breaker_threshold must be positive")
	}
	if c.Gateway.RateLimitRequests <= 0 {
		return fmt.Errorf("gateway.rate_limit_requests must be positive")
	}
	if c.Gateway.RateLimitWindowSeconds <= 0 {
		return fmt.Errorf("gateway.rate_limit_window_seconds must be positive")
	}
	if c.Gateway.RequestTimeoutSeconds <= 0 {
		return fmt.Errorf("gateway.request_timeout_seconds must be positive")
	}
	if c.Gateway.IdleTimeoutSeconds <= 0 {
		return fmt.Errorf("gateway.idle_timeout_seconds must be positive")
	}
	if c.Gateway.ReadHeaderTimeoutSeconds <= 0 {
		return fmt.Errorf("gateway.read_header_timeout_seconds must be positive")
	}
	if c.Gateway.Compression.Enabled && (c.Gateway.Compression.Level < 1 || c.Gateway.Compression.Level > 9) {
		return fmt.Errorf("gateway.compression.level must be between 1 and 9")
	}
	if c.Matchmaker.Port <= 0 || c.Matchmaker.Port > 65535 {
		return fmt.Errorf("matchmaker.port must be between 1 and 65535")
	}
	if c.Matchmaker.PoolSize <= 0 {
		return fmt.Errorf("matchmaker.pool_size must be positive")
	}
	if c.Matchmaker.CooldownTTLMinutes <= 0 {
		return fmt.Errorf("matchmaker.cooldown_ttl_minutes must be positive")
	}
	if c.Redis.Port <= 0 || c.Redis.Port > 65535 {
		return fmt.Errorf("redis.port must be between 1 and 65535")
	}
	if c.Redis.DB < 0 || c.Redis.DB > 15 {
		return fmt.Errorf("redis.db must be between 0 and 15")
	}
	if c.Redis.PoolSize <= 0 {
		return fmt.Errorf("redis.pool_size must be positive")
	}
	if c.Redis.MaxRetries < 0 || c.Redis.MaxRetries > 10 {
		return fmt.Errorf("redis.max_retries must be between 0 and 10")
	}
	if c.Subnet.Enabled {
		if c.Subnet.Prefix == "" {
			return fmt.Errorf("subnet.prefix is required when subnet.enabled is true")
		}
		if c.Subnet.PrefixLen <= 0 || c.Subnet.PrefixLen > 128 {
			return fmt.Errorf("subnet.prefix_len must be between 1 and 128")
		}
	}
	if c.Federation.Enabled {
		if len(c.Federation.Regions) == 0 {
			return fmt.Errorf("federation.regions is required when federation.enabled is true")
		}
		if c.Federation.HeartbeatInterval <= 0 {
			return fmt.Errorf("federation.heartbeat_interval_seconds must be positive")
		}
		if c.Federation.SyncInterval <= 0 {
			return fmt.Errorf("federation.sync_interval_seconds must be positive")
		}
	}
	if c.Peer.MinBatteryPercent < 0 || c.Peer.MinBatteryPercent > 100 {
		return fmt.Errorf("peer.min_battery_percent must be between 0 and 100")
	}
	if c.Peer.MaxCPUPercent < 0 || c.Peer.MaxCPUPercent > 100 {
		return fmt.Errorf("peer.max_cpu_percent must be between 0 and 100")
	}
	for i, tier := range c.Pricing.Tiers {
		if tier.MinGBMonthly < 0 {
			return fmt.Errorf("pricing.tiers[%d].min_gb_monthly must be non-negative", i)
		}
		if tier.MaxGBMonthly >= 0 && tier.MaxGBMonthly < tier.MinGBMonthly {
			return fmt.Errorf("pricing.tiers[%d].max_gb_monthly must be >= min_gb_monthly", i)
		}
		if tier.RatePerGBSent < 0 || tier.RatePerGBRecv < 0 {
			return fmt.Errorf("pricing.tiers[%d] rates must be non-negative", i)
		}
	}
	return nil
}

type JWTConfig struct {
	Enabled    bool          `mapstructure:"enabled"`
	SecretKey  string        `mapstructure:"secret_key"`
	Expiration time.Duration `mapstructure:"expiration"`
}

type RBACConfig struct {
	Enabled          bool   `mapstructure:"enabled"`
	DefaultRole      string `mapstructure:"default_role"`
	MinPasswordLen   int    `mapstructure:"min_password_len"`
	MaxLoginAttempts int    `mapstructure:"max_login_attempts"`
	LockoutDuration  int    `mapstructure:"lockout_duration_minutes"`
}

type PrometheusConfig struct {
	Enabled             bool   `mapstructure:"enabled"`
	PushGatewayURL      string `mapstructure:"push_gateway_url"`
	PushIntervalSeconds int    `mapstructure:"push_interval_seconds"`
	JobName             string `mapstructure:"job_name"`
}

var (
	cfg         *Config
	cfgPath     string
	once        sync.Once
	mu          sync.RWMutex
	subscribers []func(*Config)
)

func Load(path string) (*Config, error) {
	var err error
	once.Do(func() {
		viper.SetConfigFile(path)
		viper.SetConfigType("yaml")
		cfgPath = path

		err = viper.ReadInConfig()
		if err != nil {
			err = fmt.Errorf("failed to read config: %w", err)
			return
		}

		cfg = &Config{}
		err = viper.Unmarshal(cfg)
		if err != nil {
			err = fmt.Errorf("failed to unmarshal config: %w", err)
			return
		}

		applyEnvOverrides(cfg)
	})

	return cfg, err
}

func applyEnvOverrides(cfg *Config) {
	if v := os.Getenv("REDIS_PASSWORD"); v != "" {
		cfg.Redis.Password = v
	}

	if v := os.Getenv("MTLS_ENABLED"); v != "" {
		if enabled, err := strconv.ParseBool(v); err == nil {
			cfg.Gateway.MTLSEnabled = enabled
		}
	}
	if v := os.Getenv("MTLS_CA_CERT_PATH"); v != "" {
		cfg.Gateway.CACertPath = v
	}
	if v := os.Getenv("MTLS_SERVER_CERT_PATH"); v != "" {
		cfg.Gateway.ServerCertPath = v
	}
	if v := os.Getenv("MTLS_SERVER_KEY_PATH"); v != "" {
		cfg.Gateway.ServerKeyPath = v
	}

	if v := os.Getenv("JWT_ENABLED"); v != "" {
		if enabled, err := strconv.ParseBool(v); err == nil {
			cfg.JWT.Enabled = enabled
		}
	}
	if v := os.Getenv("JWT_SECRET_KEY"); v != "" {
		cfg.JWT.SecretKey = v
	}

	if v := os.Getenv("RBAC_ENABLED"); v != "" {
		if enabled, err := strconv.ParseBool(v); err == nil {
			cfg.RBAC.Enabled = enabled
		}
	}

	if v := os.Getenv("REQUEST_ID_PREFIX"); v != "" {
		cfg.Gateway.RequestIDPrefix = v
	}
	if v := os.Getenv("REQUEST_ID_FORMAT"); v != "" {
		cfg.Gateway.RequestIDFormat = v
	}
}

func Get() *Config {
	mu.RLock()
	defer mu.RUnlock()
	return cfg
}

func Set(key string, value interface{}) {
	mu.Lock()
	defer mu.Unlock()
	viper.Set(key, value)
}

func Save() error {
	mu.RLock()
	defer mu.RUnlock()
	if err := viper.WriteConfig(); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}
	return nil
}

func ConfigPath() string {
	return cfgPath
}

// OnChange registers a callback that fires when config changes.
func OnChange(fn func(*Config)) {
	mu.Lock()
	defer mu.Unlock()
	subscribers = append(subscribers, fn)
}

// Watch starts watching the config file for changes and reloads automatically.
func Watch() {
	viper.WatchConfig()
	viper.OnConfigChange(func(e fsnotify.Event) {
		log.Printf("Config file changed: %s", e.Name)

		newCfg := &Config{}
		if err := viper.Unmarshal(newCfg); err != nil {
			log.Printf("Failed to reload config: %v", err)
			return
		}

		applyEnvOverrides(newCfg)

		if err := newCfg.Validate(); err != nil {
			log.Printf("Config validation failed, rejecting reload: %v", err)
			return
		}

		mu.Lock()
		cfg = newCfg
		subs := make([]func(*Config), len(subscribers))
		copy(subs, subscribers)
		mu.Unlock()

		for _, fn := range subs {
			fn(newCfg)
		}

		log.Println("Config reloaded successfully")
	})
}
