package config

import (
	"errors"
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	InventoryPath     string        `yaml:"inventory_path"`
	Mode              string        `yaml:"mode"`
	Timeout           time.Duration `yaml:"timeout"`
	Concurrency       int           `yaml:"concurrency"`
	PatchHistoryPath  string        `yaml:"patch_history_path"`
	ConfigHistoryPath string        `yaml:"config_history_path"`
}

func Default() Config {
	return Config{InventoryPath: "configs/inventory.yaml", Mode: "linux", Timeout: 5 * time.Second, Concurrency: 4, PatchHistoryPath: "patch-history", ConfigHistoryPath: "config-history"}
}

func Load(path string) (Config, error) {
	c := Default()
	b, err := os.ReadFile(path)
	if err != nil {
		return c, fmt.Errorf("read config %q: %w", path, err)
	}
	if err := yaml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("parse config %q: %w", path, err)
	}
	if c.Mode != "linux" && c.Mode != "simulation" && c.Mode != "windows" {
		return c, errors.New("mode must be linux, simulation, or windows")
	}
	if c.Timeout <= 0 || c.Timeout > 5*time.Minute {
		return c, errors.New("timeout must be between 1ns and 5m")
	}
	if c.Concurrency < 1 || c.Concurrency > 64 {
		return c, errors.New("concurrency must be between 1 and 64")
	}
	if c.PatchHistoryPath == "" {
		return c, errors.New("patch_history_path must not be empty")
	}
	if c.ConfigHistoryPath == "" {
		return c, errors.New("config_history_path must not be empty")
	}
	return c, nil
}
