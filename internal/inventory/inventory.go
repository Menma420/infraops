package inventory

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

type Node struct {
	Name string `yaml:"name"`
	OS   string `yaml:"os"`
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
	Mode string `yaml:"mode,omitempty"`
}

type Inventory struct {
	Nodes []Node `yaml:"nodes"`
}

func Load(path string) (Inventory, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Inventory{}, fmt.Errorf("read inventory %q: %w", path, err)
	}
	var inv Inventory
	if err := yaml.Unmarshal(b, &inv); err != nil {
		return inv, fmt.Errorf("parse inventory %q: %w", path, err)
	}
	if len(inv.Nodes) == 0 {
		return inv, fmt.Errorf("inventory %q contains no nodes", path)
	}
	seen := make(map[string]bool, len(inv.Nodes))
	for i := range inv.Nodes {
		n := &inv.Nodes[i]
		if n.Name == "" || n.Host == "" {
			return inv, fmt.Errorf("node %d must have name and host", i+1)
		}
		if n.OS != "linux" && n.OS != "windows" && n.OS != "simulation" {
			return inv, fmt.Errorf("node %q has unsupported os %q", n.Name, n.OS)
		}
		if n.Mode != "" && n.Mode != "linux" && n.Mode != "simulation" {
			return inv, fmt.Errorf("node %q has unsupported mode %q; use linux or simulation", n.Name, n.Mode)
		}
		if n.OS != "linux" && n.Mode == "linux" {
			return inv, fmt.Errorf("node %q with os %q cannot use linux mode", n.Name, n.OS)
		}
		if seen[n.Name] {
			return inv, fmt.Errorf("duplicate node %q", n.Name)
		}
		seen[n.Name] = true
	}
	return inv, nil
}

func (n Node) ExecutionMode(globalMode string) (string, error) {
	mode := n.Mode
	if mode == "" {
		mode = globalMode
	}
	if mode != "linux" && mode != "simulation" {
		return "", fmt.Errorf("node %q resolved to unsupported mode %q", n.Name, mode)
	}
	if n.OS != "linux" && mode == "linux" {
		return "", fmt.Errorf("node %q with os %q cannot use linux mode", n.Name, n.OS)
	}
	return mode, nil
}

func (i Inventory) Find(name string) (Node, bool) {
	for _, n := range i.Nodes {
		if n.Name == name {
			return n, true
		}
	}
	return Node{}, false
}
func (i Inventory) Filter(osName string) []Node {
	out := []Node{}
	for _, n := range i.Nodes {
		if osName == "" || n.OS == osName {
			out = append(out, n)
		}
	}
	return out
}
