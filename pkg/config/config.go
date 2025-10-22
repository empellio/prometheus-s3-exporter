package config

import (
	"fmt"
	"os"
	"time"

	"github.com/BurntSushi/toml"
)

type Server struct {
	ListenAddress string `toml:"listen_address"`
	MetricsPath   string `toml:"metrics_path"`
}

type Target struct {
	Name               string        `toml:"name"`
	Endpoint           string        `toml:"endpoint"`
	Region             string        `toml:"region"`
	AccessKey          string        `toml:"access_key"`
	SecretKey          string        `toml:"secret_key"`
	Secure             bool          `toml:"secure"`
	PathStyle          bool          `toml:"path_style"`
	InsecureSkipVerify bool          `toml:"insecure_skip_verify"`
	Buckets            []string      `toml:"buckets"`
	IncludePrefixes    []string      `toml:"include_prefixes"`
	ExcludePrefixes    []string      `toml:"exclude_prefixes"`
	RefreshInterval    time.Duration `toml:"refresh_interval"`
	Timeout            time.Duration `toml:"timeout"`
	ListMaxKeys        int           `toml:"list_max_keys"`
}

type Config struct {
	Server  Server   `toml:"server"`
	Targets []Target `toml:"target"`
}

func defaultConfig() Config {
	return Config{
		Server: Server{
			ListenAddress: ":9877",
			MetricsPath:   "/metrics",
		},
	}
}

func Load(path string) (Config, error) {
	cfg := defaultConfig()
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read config: %w", err)
	}
	if err := toml.Unmarshal(b, &cfg); err != nil {
		return cfg, fmt.Errorf("parse toml: %w", err)
	}
	// Env overrides for common credentials if set
	for i := range cfg.Targets {
		if ak := os.Getenv("S3_EXPORTER_ACCESS_KEY"); ak != "" && cfg.Targets[i].AccessKey == "" {
			cfg.Targets[i].AccessKey = ak
		}
		if sk := os.Getenv("S3_EXPORTER_SECRET_KEY"); sk != "" && cfg.Targets[i].SecretKey == "" {
			cfg.Targets[i].SecretKey = sk
		}
		// Sensible defaults
		if cfg.Targets[i].RefreshInterval == 0 {
			cfg.Targets[i].RefreshInterval = 10 * time.Minute
		}
		if cfg.Targets[i].Timeout == 0 {
			cfg.Targets[i].Timeout = 60 * time.Second
		}
		if cfg.Targets[i].ListMaxKeys <= 0 {
			cfg.Targets[i].ListMaxKeys = 1000
		}
	}
	return cfg, nil
}
