package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/example/infraops/internal/monitoring"
	"github.com/spf13/cobra"
)

func monitorCmd() *cobra.Command {
	var path string
	cmd := &cobra.Command{Use: "monitor", Short: "Run and inspect InfraOps monitoring"}
	cmd.PersistentFlags().StringVar(&path, "monitoring-config", "configs/monitoring.yaml", "dedicated monitoring YAML")
	for _, action := range []string{"serve", "status", "check"} {
		action := action
		sub := &cobra.Command{Use: action, Args: cobra.NoArgs, SilenceUsage: true, RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := monitoring.LoadConfig(path)
			if err != nil {
				return err
			}
			if action == "status" {
				host := cfg.ListenAddress
				if host == "0.0.0.0" {
					host = "127.0.0.1"
				}
				if host == "::" {
					host = "::1"
				}
				client := &http.Client{Timeout: cfg.Timeout}
				req, err := http.NewRequestWithContext(cmd.Context(), "GET", "http://"+net.JoinHostPort(host, fmt.Sprint(cfg.Port))+"/status", nil)
				if err != nil {
					return err
				}
				res, err := client.Do(req)
				if err != nil {
					return fmt.Errorf("exporter status: %w", err)
				}
				defer res.Body.Close()
				if res.StatusCode != http.StatusOK {
					return fmt.Errorf("exporter status HTTP %d", res.StatusCode)
				}
				_, err = io.Copy(cmd.OutOrStdout(), io.LimitReader(res.Body, 1<<20))
				return err
			}
			targets, err := cfg.LoadTargets()
			if err != nil {
				return err
			}
			if action == "check" {
				node, _ := cmd.Flags().GetString("node")
				filtered := []monitoring.Target{}
				for _, t := range targets {
					if t.Node.Name == node {
						filtered = append(filtered, t)
					}
				}
				if len(filtered) == 0 {
					return fmt.Errorf("node %q is unknown or disabled", node)
				}
				targets = filtered
			}
			e, err := monitoring.NewExporter(cfg, targets, slog.New(slog.NewJSONHandler(cmd.ErrOrStderr(), nil)))
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if action == "check" {
				if err := e.CollectOnce(ctx); err != nil {
					return err
				}
				snapshot := e.Snapshot()
				if err := json.NewEncoder(cmd.OutOrStdout()).Encode(snapshot); err != nil {
					return err
				}
				for _, n := range snapshot.Nodes {
					if !n.Success {
						return fmt.Errorf("node %s collection failed: %s", n.Node, n.Metrics.Error)
					}
				}
				return nil
			}
			listener, err := net.Listen("tcp", cfg.Address())
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.ErrOrStderr(), "InfraOps exporter listening at", listener.Addr())
			return e.Serve(ctx, listener)
		}}
		if action == "check" {
			sub.Flags().String("node", "", "enabled inventory node")
			_ = sub.MarkFlagRequired("node")
		}
		cmd.AddCommand(sub)
	}
	return cmd
}
