package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/example/infraops/internal/adapters/linux"
	"github.com/example/infraops/internal/adapters/simulation"
	"github.com/example/infraops/internal/config"
	"github.com/example/infraops/internal/health"
	"github.com/example/infraops/internal/inventory"
	"github.com/example/infraops/internal/networking"
	"github.com/spf13/cobra"
	"os"
	"time"
)

var cfgPath string

func Execute() {
	if err := root().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
func root() *cobra.Command {
	r := &cobra.Command{Use: "infraops", Short: "Infrastructure operations toolkit"}
	r.PersistentFlags().StringVar(&cfgPath, "config", "configs/infraops.yaml", "configuration file")
	r.AddCommand(inventoryCmd(), healthCmd(), networkCmd(), linuxCmd(), patchCmd(), monitorCmd(), configurationCmd())
	return r
}
func loadInv() (inventory.Inventory, error) {
	c, e := config.Load(cfgPath)
	if e != nil {
		return inventory.Inventory{}, e
	}
	return inventory.Load(c.InventoryPath)
}
func inventoryCmd() *cobra.Command {
	c := &cobra.Command{Use: "inventory"}
	list := &cobra.Command{Use: "list", RunE: func(cmd *cobra.Command, args []string) error {
		inv, e := loadInv()
		if e != nil {
			return e
		}
		o, _ := cmd.Flags().GetString("os")
		for _, n := range inv.Filter(o) {
			fmt.Printf("%-16s %-10s %s\n", n.Name, n.OS, n.Host)
		}
		return nil
	}}
	list.Flags().String("os", "", "filter by OS")
	show := &cobra.Command{Use: "show NODE", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		inv, e := loadInv()
		if e != nil {
			return e
		}
		n, ok := inv.Find(args[0])
		if !ok {
			return fmt.Errorf("node %q not found", args[0])
		}
		b, _ := json.MarshalIndent(n, "", "  ")
		fmt.Println(string(b))
		return nil
	}}
	c.AddCommand(list, show)
	return c
}
func collector(mode string) health.Collector {
	if mode == "simulation" {
		return simulation.HealthCollector{}
	}
	return linux.NewHealthCollector()
}
func healthCmd() *cobra.Command {
	c := &cobra.Command{Use: "health"}
	check := &cobra.Command{Use: "check", RunE: func(cmd *cobra.Command, args []string) error {
		all, _ := cmd.Flags().GetBool("all")
		node, _ := cmd.Flags().GetString("node")
		format, _ := cmd.Flags().GetString("format")
		cfg, e := config.Load(cfgPath)
		if e != nil {
			return e
		}
		inv, e := inventory.Load(cfg.InventoryPath)
		if e != nil {
			return e
		}
		nodes := inv.Nodes
		if !all && node != "" {
			n, ok := inv.Find(node)
			if !ok {
				return fmt.Errorf("node %q not found", node)
			}
			nodes = []inventory.Node{n}
		}
		if !all && node == "" {
			return fmt.Errorf("provide --all or --node")
		}
		out := make([]health.Metrics, 0, len(nodes))
		for _, n := range nodes {
			mode, modeErr := n.ExecutionMode(cfg.Mode)
			if modeErr != nil {
				out = append(out, health.Unavailable(n.Name, false, modeErr))
				continue
			}
			adapter := collector(mode)
			ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
			m, collectErr := adapter.Collect(ctx, n.Name)
			cancel()
			if collectErr != nil {
				m = health.Unavailable(n.Name, adapter.Simulated(), collectErr)
			}
			out = append(out, m)
		}
		if format == "json" {
			b, _ := json.MarshalIndent(out, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		for _, m := range out {
			if m.Status != "ok" {
				fmt.Printf("%-16s status=%s error=%s simulated=%t\n", m.Node, m.Status, m.Error, m.Simulated)
			} else {
				fmt.Printf("%-16s cpu=%5.1f%% mem=%5.1f%% disk=%5.1f%% uptime=%ds simulated=%t\n", m.Node, *m.CPUPercent, *m.MemoryPercent, *m.DiskPercent, *m.UptimeSeconds, m.Simulated)
			}
		}
		return nil
	}}
	check.Flags().Bool("all", false, "check all inventory nodes")
	check.Flags().String("node", "", "check one node")
	check.Flags().String("format", "table", "output format: table or json")
	c.AddCommand(check)
	return c
}
func networkCmd() *cobra.Command {
	c := &cobra.Command{Use: "network"}
	dns := &cobra.Command{Use: "dns", RunE: func(cmd *cobra.Command, args []string) error {
		h, _ := cmd.Flags().GetString("host")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r, e := networking.Resolve(ctx, h)
		if e != nil {
			return e
		}
		fmt.Printf("%s -> %s (%s)\n", r.Host, r.Address, r.Duration)
		return nil
	}}
	dns.Flags().String("host", "", "host to resolve")
	_ = dns.MarkFlagRequired("host")
	diag := &cobra.Command{Use: "diagnose", RunE: func(cmd *cobra.Command, args []string) error {
		h, _ := cmd.Flags().GetString("host")
		p, _ := cmd.Flags().GetInt("port")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if p == 0 {
			r, e := networking.Resolve(ctx, h)
			if e != nil {
				return e
			}
			fmt.Printf("DNS ok: %s -> %s\n", h, r.Address)
			return nil
		}
		r, e := networking.Connect(ctx, h, p)
		if e != nil {
			return e
		}
		fmt.Printf("TCP ok: %s reachable at %s\n", h, r.Address)
		return nil
	}}
	diag.Flags().String("host", "", "host to diagnose")
	diag.Flags().Int("port", 0, "TCP port")
	_ = diag.MarkFlagRequired("host")
	c.AddCommand(dns, diag)
	return c
}
func linuxCmd() *cobra.Command {
	c := &cobra.Command{Use: "linux"}
	users := &cobra.Command{Use: "users", RunE: func(cmd *cobra.Command, args []string) error {
		u, e := linux.ListUsers("/etc/passwd")
		if e != nil {
			return e
		}
		b, _ := json.MarshalIndent(u, "", "  ")
		fmt.Println(string(b))
		return nil
	}}
	info := &cobra.Command{Use: "user NAME", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		u, e := linux.UserInfo(args[0])
		if e != nil {
			return e
		}
		b, _ := json.MarshalIndent(u, "", "  ")
		fmt.Println(string(b))
		return nil
	}}
	svc := &cobra.Command{Use: "service NAME", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		a, s, e := linux.ServiceStatus(ctx, args[0])
		if e != nil {
			return e
		}
		fmt.Printf("%s active=%t status=%s\n", args[0], a, s)
		return nil
	}}
	c.AddCommand(users, info, svc)
	return c
}
