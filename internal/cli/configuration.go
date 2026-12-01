package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/example/infraops/internal/adapters/linux"
	"github.com/example/infraops/internal/adapters/simulation"
	"github.com/example/infraops/internal/config"
	cm "github.com/example/infraops/internal/configuration"
	"github.com/example/infraops/internal/health"
	"github.com/example/infraops/internal/inventory"
	"github.com/example/infraops/internal/monitoring"
	"github.com/example/infraops/internal/patching"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func configurationCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "config", Short: "Inspect, plan, approve and verify local desired state"}
	for _, action := range []string{"validate", "inspect", "plan", "apply", "history"} {
		action := action
		sub := &cobra.Command{Use: action, Args: cobra.NoArgs, SilenceUsage: true, SilenceErrors: true, RunE: func(cmd *cobra.Command, args []string) error { return runConfiguration(cmd, action) }}
		sub.Flags().String("format", "table", "output: table or json")
		sub.Flags().String("history-path", "", "override configuration audit directory")
		sub.Flags().String("node", "", "filter an inventory target")
		if action != "history" {
			sub.Flags().String("file", "configs/desired-state.yaml", "desired-state YAML (inspect is limited to declared resources)")
		}
		if action == "inspect" {
			_ = sub.MarkFlagRequired("node")
		}
		if action == "apply" {
			sub.Flags().Bool("apply", false, "authorize changes; live targets also require terminal confirmation")
			sub.Flags().String("monitoring-config", "configs/monitoring.yaml", "existing monitoring configuration for post-change checks")
		}
		if action == "inspect" || action == "plan" || action == "apply" {
			sub.Flags().String("scenario", "success", "simulation only: success, failure, verification-failure")
		}
		cmd.AddCommand(sub)
	}
	return cmd
}
func runConfiguration(cmd *cobra.Command, action string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	format, _ := cmd.Flags().GetString("format")
	if format != "table" && format != "json" {
		return errors.New("format must be table or json")
	}
	historyPath, _ := cmd.Flags().GetString("history-path")
	if historyPath == "" {
		historyPath = cfg.ConfigHistoryPath
	}
	store := cm.Store{Dir: historyPath}
	name, _ := cmd.Flags().GetString("node")
	if action == "history" {
		records, err := store.History(name)
		if err != nil {
			return err
		}
		return printConfiguration(cmd.OutOrStdout(), records, format)
	}
	inv, err := inventory.Load(cfg.InventoryPath)
	if err != nil {
		return err
	}
	path, _ := cmd.Flags().GetString("file")
	desired, err := cm.Load(path, inv, cfg.Mode)
	if err != nil {
		return err
	}
	if action == "validate" {
		if format == "json" {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"valid": true, "targets": len(desired.Targets)})
		}
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Valid desired state: version=1 targets=%d\n", len(desired.Targets))
		return err
	}
	selected := []cm.Target{}
	for _, t := range desired.Targets {
		if name == "" || name == t.Node {
			selected = append(selected, t)
		}
	}
	if len(selected) == 0 {
		return fmt.Errorf("node %q is not declared in desired state", name)
	}
	scenario, _ := cmd.Flags().GetString("scenario")
	if scenario != "success" && scenario != "failure" && scenario != "verification-failure" {
		return errors.New("unknown simulation scenario")
	}
	// Validate all mode/scenario combinations before any workflow starts.
	for _, t := range selected {
		if t.Mode != "simulation" && cmd.Flags().Changed("scenario") {
			return errors.New("--scenario is only valid for simulation-only targets")
		}
	}
	apply, _ := cmd.Flags().GetBool("apply")
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	records := []cm.Record{}
	var runErr error
	for _, t := range selected {
		node, _ := inv.Find(t.Node)
		resources, resourceErr := t.Resources()
		if resourceErr != nil {
			runErr = errors.Join(runErr, resourceErr)
			break
		}
		var adapter cm.Adapter
		if t.Mode == "simulation" {
			adapter = &simulation.ConfigurationAdapter{Scenario: scenario}
		} else {
			adapter = linux.NewConfigurationAdapter(patching.CommandExecutor{Timeout: cfg.Timeout})
		}
		w := cm.Workflow{Adapter: adapter, Store: store, PackageLock: patching.Store{Dir: cfg.PatchHistoryPath}, Timeout: cfg.Timeout}
		monitoringPath, _ := cmd.Flags().GetString("monitoring-config")
		w.Health = func(ctx context.Context) (health.Metrics, bool, error) {
			return configurationPostHealth(ctx, node, cfg, monitoringPath, cmd.ErrOrStderr())
		}
		record, err := w.Run(ctx, node, t.Mode, action, resources, apply, configurationConfirmation(cmd))
		records = append(records, record)
		runErr = errors.Join(runErr, err)
		if ctx.Err() != nil {
			break
		}
	}
	return errors.Join(runErr, printConfiguration(cmd.OutOrStdout(), records, format))
}
func printConfiguration(out io.Writer, records []cm.Record, format string) error {
	if format == "json" {
		return json.NewEncoder(out).Encode(records)
	}
	if len(records) == 0 {
		_, err := fmt.Fprintln(out, "No configuration history")
		return err
	}
	destination := out
	var buffer strings.Builder
	out = &buffer
	for _, r := range records {
		fmt.Fprintf(out, "operation=%s node=%s os=%s mode=%s simulated=%t action=%s status=%s approved=%t\n", r.ID, r.Node, r.OS, r.Mode, r.Simulated, r.Action, r.Status, r.Approved)
		for _, e := range r.Entries {
			fmt.Fprintf(out, "  %s %s status=%s drift=%t action=%q verification=%s backup=%q rollback=%q\n", e.Resource.Kind, e.Resource.Name, e.Status, e.Drift, e.Plan.Action, e.Verification, e.Effect.BackupPath, e.Effect.Rollback)
			previous, _ := json.Marshal(e.Previous)
			desired, _ := json.Marshal(e.Resource.Desired)
			fmt.Fprintf(out, "    previous=%s desired=%s candidate=%q simulated=%t\n", previous, desired, e.Plan.Candidate, e.Simulated)
			if e.Observed != nil {
				observed, _ := json.Marshal(e.Observed)
				fmt.Fprintf(out, "    observed=%s\n", observed)
			}
			if e.Error != "" {
				fmt.Fprintln(out, "    error:", e.Error)
			}
		}
		s := r.Summary
		fmt.Fprintf(out, "inspected=%d compliant=%d drift=%d planned=%d applied=%d failed=%d verification_failed=%d live=%d simulated=%d\n", s.Inspected, s.Compliant, s.Drift, s.Planned, s.Applied, s.Failed, s.VerificationFailed, s.Live, s.Simulated)
		if r.Healthy != nil {
			fmt.Fprintf(out, "post_change_healthy=%t\n", *r.Healthy)
		}
		for _, err := range r.Errors {
			fmt.Fprintln(out, "error:", err)
		}
	}
	_, err := io.WriteString(destination, buffer.String())
	return err
}
func configurationConfirmation(cmd *cobra.Command) cm.Confirmation {
	return func(ctx context.Context, r cm.Record) (bool, error) {
		if r.Simulated {
			return true, nil
		} // --apply remains mandatory; no OS mutation.
		file, ok := cmd.InOrStdin().(*os.File)
		if !ok || !term.IsTerminal(int(file.Fd())) {
			return false, errors.New("live configuration requires an interactive terminal; piped/unattended approval is refused")
		}
		_ = printConfiguration(cmd.ErrOrStderr(), []cm.Record{r}, "table")
		fmt.Fprintf(cmd.ErrOrStderr(), "Apply exactly this live plan? Type %q: ", "apply "+r.Node)
		type response struct {
			line string
			err  error
		}
		ch := make(chan response, 1)
		go func() { line, err := bufio.NewReader(file).ReadString('\n'); ch <- response{line, err} }()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case answer := <-ch:
			if answer.err != nil {
				return false, answer.err
			}
			return strings.TrimSpace(answer.line) == "apply "+r.Node, nil
		}
	}
}
func configurationPostHealth(ctx context.Context, node inventory.Node, cfg config.Config, path string, out io.Writer) (health.Metrics, bool, error) {
	mode, err := node.ExecutionMode(cfg.Mode)
	if err != nil {
		return health.Metrics{}, false, err
	}
	unavailable := func(err error) (health.Metrics, bool, error) {
		return health.Unavailable(node.Name, mode == "simulation", err), false, err
	}
	mc, err := monitoring.LoadConfig(path)
	if err != nil {
		return unavailable(err)
	}
	mc.InventoryPath = cfg.InventoryPath
	mc.Mode = cfg.Mode
	targets, err := mc.LoadTargets()
	if err != nil {
		return unavailable(err)
	}
	for _, target := range targets {
		if target.Node.Name == node.Name {
			e, err := monitoring.NewExporter(mc, []monitoring.Target{target}, slog.New(slog.NewJSONHandler(out, nil)))
			if err != nil {
				return unavailable(err)
			}
			if err = e.CollectOnce(ctx); err != nil {
				return unavailable(err)
			}
			observation := e.Snapshot().Nodes[0]
			if !observation.Success {
				return observation.Metrics, false, errors.New(observation.Metrics.Error)
			}
			return observation.Metrics, observation.Healthy, nil
		}
	}
	return unavailable(errors.New("node disabled in monitoring configuration"))
}
