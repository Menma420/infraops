package monitoring

import (
	"bytes"
	"fmt"
	"math"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/example/infraops/internal/inventory"
	"gopkg.in/yaml.v3"
)

type Thresholds struct {
	CPU    float64 `yaml:"cpu" json:"cpu"`
	Memory float64 `yaml:"memory" json:"memory"`
	Disk   float64 `yaml:"disk" json:"disk"`
}
type Service struct {
	Name     string `yaml:"name" json:"name"`
	Critical bool   `yaml:"critical" json:"critical"`
}
type NodeConfig struct {
	Enabled  *bool     `yaml:"enabled"`
	Services []Service `yaml:"services"`
}
type Config struct {
	ListenAddress string                `yaml:"listen_address"`
	Port          int                   `yaml:"port"`
	Interval      time.Duration         `yaml:"collection_interval"`
	Timeout       time.Duration         `yaml:"collection_timeout"`
	InventoryPath string                `yaml:"inventory_path"`
	Mode          string                `yaml:"mode"`
	Concurrency   int                   `yaml:"concurrency"`
	Thresholds    Thresholds            `yaml:"thresholds"`
	Nodes         map[string]NodeConfig `yaml:"nodes"`
}

func DefaultConfig() Config {
	return Config{ListenAddress: "127.0.0.1", Port: 9105, Interval: 15 * time.Second, Timeout: 5 * time.Second, InventoryPath: "configs/inventory.yaml", Mode: "linux", Concurrency: 4, Thresholds: Thresholds{CPU: 85, Memory: 90, Disk: 90}, Nodes: map[string]NodeConfig{}}
}
func LoadConfig(path string) (Config, error) {
	c := DefaultConfig()
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(b))
	decoder.KnownFields(true)
	if err := decoder.Decode(&c); err != nil {
		return c, fmt.Errorf("monitoring config: %w", err)
	}
	return c, c.Validate()
}
func (c Config) Address() string { return net.JoinHostPort(c.ListenAddress, strconv.Itoa(c.Port)) }
func (c Config) Validate() error {
	if net.ParseIP(c.ListenAddress) == nil || c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("listen_address must be an IP and port must be 1..65535")
	}
	if c.Interval < time.Second || c.Interval > time.Hour || c.Timeout <= 0 || c.Timeout > c.Interval {
		return fmt.Errorf("collection_interval must be 1s..1h; collection_timeout must be positive and <= interval")
	}
	if c.Concurrency < 1 || c.Concurrency > 64 {
		return fmt.Errorf("concurrency must be 1..64")
	}
	if c.InventoryPath == "" || (c.Mode != "linux" && c.Mode != "simulation") {
		return fmt.Errorf("inventory_path is required and mode must be linux or simulation")
	}
	for name, val := range map[string]float64{"cpu": c.Thresholds.CPU, "memory": c.Thresholds.Memory, "disk": c.Thresholds.Disk} {
		if math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 || val > 100 {
			return fmt.Errorf("%s threshold must be >0 and <=100", name)
		}
	}
	return nil
}
func (c Config) LoadTargets() ([]Target, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	inv, err := inventory.Load(c.InventoryPath)
	if err != nil {
		return nil, err
	}
	for name := range c.Nodes {
		if _, ok := inv.Find(name); !ok {
			return nil, fmt.Errorf("monitoring node %q is absent from inventory", name)
		}
	}
	targets := []Target{}
	hostname, _ := os.Hostname()
	for _, n := range inv.Nodes {
		options := c.Nodes[n.Name]
		if options.Enabled != nil && !*options.Enabled {
			continue
		}
		mode, err := n.ExecutionMode(c.Mode)
		if err != nil {
			return nil, err
		}
		if mode == "linux" && n.Host != "localhost" && n.Host != "127.0.0.1" && n.Host != "::1" && (hostname == "" || n.Host != hostname) {
			return nil, fmt.Errorf("node %s is remote; live monitoring only supports this host", n.Name)
		}
		seen := map[string]bool{}
		for _, s := range options.Services {
			if !serviceName.MatchString(s.Name) || seen[s.Name] {
				return nil, fmt.Errorf("invalid or duplicate service %q on %s", s.Name, n.Name)
			}
			seen[s.Name] = true
			if mode == "simulation" && s.Name != "sshd" && s.Name != "cron" {
				return nil, fmt.Errorf("simulation service %q is not supplied by the existing adapter", s.Name)
			}
		}
		targets = append(targets, makeTarget(n, mode, options.Services))
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("at least one monitoring node must be enabled")
	}
	return targets, nil
}
