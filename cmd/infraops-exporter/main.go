package main

import (
	"context"
	"flag"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/example/infraops/internal/monitoring"
)

func main() {
	configPath := flag.String("config", "configs/monitoring.yaml", "monitoring YAML config")
	flag.Parse()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(*configPath, logger); err != nil {
		logger.Error("exporter stopped", "error", err)
		os.Exit(1)
	}
}
func run(path string, logger *slog.Logger) error {
	cfg, err := monitoring.LoadConfig(path)
	if err != nil {
		return err
	}
	targets, err := cfg.LoadTargets()
	if err != nil {
		return err
	}
	exporter, err := monitoring.NewExporter(cfg, targets, logger)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.Address())
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.Info("exporter listening", "address", listener.Addr().String(), "nodes", len(targets))
	return exporter.Serve(ctx, listener)
}
