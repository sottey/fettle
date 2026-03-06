package config

import (
	"os"
	"path/filepath"

	"github.com/spf13/viper"
)

type Config struct {
	Servers []ServerConfig `mapstructure:"servers"`
	Alerts  AlertsConfig   `mapstructure:"alerts"`
}

type AlertsConfig struct {
	WebhookURL string `mapstructure:"webhook_url"`
	Failures   int    `mapstructure:"failures"` // N failures before alert
	Cooldown   int    `mapstructure:"cooldown"` // Minutes between alerts
}

type ServerConfig struct {
	Name         string        `mapstructure:"name"`
	Target       string        `mapstructure:"target"`
	User         string        `mapstructure:"user,omitempty"`
	Key          string        `mapstructure:"key,omitempty"`
	IgnoreESM    bool          `mapstructure:"ignore_esm,omitempty"`
	IgnorePhased bool          `mapstructure:"ignore_phased,omitempty"`
	Checks       []CheckConfig `mapstructure:"checks"`
}

type CheckConfig struct {
	Name         string `mapstructure:"name,omitempty"`
	Type         string `mapstructure:"type"` // icmp, tcp, http, raid, disk, system, docker, updates, systemd, smart, gpu, reboot, kernel, network
	Target       string `mapstructure:"target,omitempty"`
	Port         int    `mapstructure:"port,omitempty"`
	User         string `mapstructure:"user,omitempty"`
	Key          string `mapstructure:"key,omitempty"`
	Path         string `mapstructure:"path,omitempty"`
	Period       string `mapstructure:"period,omitempty"`
	Container    string `mapstructure:"container,omitempty"`
	Service      string `mapstructure:"service,omitempty"`
	Device       string `mapstructure:"device,omitempty"`
	IgnoreESM    *bool  `mapstructure:"ignore_esm,omitempty"`
	IgnorePhased *bool  `mapstructure:"ignore_phased,omitempty"`
	Interface    string `mapstructure:"interface,omitempty"`
}

func Load() (*Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}

	configPath := filepath.Join(home, ".config", "fettle")
	if err := os.MkdirAll(configPath, 0755); err != nil {
		return nil, err
	}

	viper.SetConfigName("config")
	viper.SetConfigType("json")
	viper.AddConfigPath(configPath)

	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); ok {
			// Create default config if not exists
			defaultConfig := Config{
				Servers: []ServerConfig{
					{
						Name:   "Google",
						Target: "8.8.8.8",
						Checks: []CheckConfig{
							{Type: "icmp"},
						},
					},
				},
			}
			viper.Set("servers", defaultConfig.Servers)
			if err := viper.SafeWriteConfig(); err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}

	var c Config
	if err := viper.Unmarshal(&c); err != nil {
		return nil, err
	}

	return &c, nil
}
