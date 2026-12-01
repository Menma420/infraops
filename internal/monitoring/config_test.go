package monitoring

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConfigValidation(t *testing.T) {
	for _, change := range []func(*Config){func(c *Config) { c.Port = 0 }, func(c *Config) { c.ListenAddress = "invalid" }, func(c *Config) { c.Interval = 0 }, func(c *Config) { c.Timeout = 2 * c.Interval }, func(c *Config) { c.Concurrency = 0 }, func(c *Config) { c.Thresholds.CPU = 101 }, func(c *Config) { c.Thresholds.Memory = 0 }, func(c *Config) { c.InventoryPath = "" }, func(c *Config) { c.Mode = "windows" }} {
		c := DefaultConfig()
		change(&c)
		if err := c.Validate(); err == nil {
			t.Fatalf("invalid config accepted: %+v", c)
		}
	}
	path := filepath.Join(t.TempDir(), "monitoring.yaml")
	if err := os.WriteFile(path, []byte("unknown_setting: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("unknown YAML field accepted")
	}
}
func TestMixedTargetsAndOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inventory.yaml")
	content := "nodes:\n- name: live\n  os: linux\n  host: localhost\n  mode: linux\n- name: sim\n  os: windows\n  host: sim\n  mode: simulation\n- name: disabled\n  os: simulation\n  host: disabled\n  mode: simulation\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	c := DefaultConfig()
	c.InventoryPath = path
	c.Mode = "simulation"
	no := false
	c.Nodes = map[string]NodeConfig{"disabled": {Enabled: &no}}
	targets, err := c.LoadTargets()
	if err != nil || len(targets) != 2 {
		t.Fatal(targets, err)
	}
	if targets[0].Collector.Simulated() || !targets[1].Collector.Simulated() {
		t.Fatal("mode resolution failed")
	}
	c.Nodes["unknown"] = NodeConfig{}
	if _, err := c.LoadTargets(); err == nil {
		t.Fatal("unknown node accepted")
	}
	delete(c.Nodes, "unknown")
	c.Nodes["sim"] = NodeConfig{Services: []Service{{Name: "unknown-service"}}}
	if _, err := c.LoadTargets(); err == nil {
		t.Fatal("unknown simulated service accepted")
	}
	if c.Interval != 15*time.Second {
		t.Fatal("defaults changed")
	}
}
func TestNoRemoteMonitoringOrFallback(t *testing.T) {
	for _, content := range []string{"nodes:\n- name: remote\n  os: linux\n  host: remote.example\n  mode: linux\n", "nodes:\n- name: win\n  os: windows\n  host: win\n"} {
		path := filepath.Join(t.TempDir(), "inventory.yaml")
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		c := DefaultConfig()
		c.InventoryPath = path
		if _, err := c.LoadTargets(); err == nil {
			t.Fatal("remote/live Windows silently accepted")
		}
	}
}
