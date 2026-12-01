package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/example/infraops/internal/adapters/linux"
	"github.com/example/infraops/internal/adapters/simulation"
	"github.com/example/infraops/internal/config"
	"github.com/example/infraops/internal/inventory"
	"github.com/example/infraops/internal/patching"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func patchCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "patch", Short: "Check, preview, apply and audit OS updates"}
	for _, action := range []string{"check", "plan", "apply", "history"} {
		action := action
		sub := &cobra.Command{Use: action, Args: cobra.NoArgs, SilenceUsage: true, SilenceErrors: true, RunE: func(cmd *cobra.Command, args []string) error { return runPatch(cmd, action) }}
		sub.Flags().String("node", "", "inventory node (required)")
		_ = sub.MarkFlagRequired("node")
		sub.Flags().String("format", "table", "output: table or json")
		if action != "history" {
			sub.Flags().String("scenario", "success", "simulation only: success, failure, no-updates")
		}
		if action == "apply" {
			sub.Flags().Bool("apply", false, "enable installation; also requires interactive confirmation")
		}
		cmd.AddCommand(sub)
	}
	return cmd
}

func patchAdapter(n inventory.Node, mode, scenario string, cfg config.Config) (patching.Adapter, error) {
	if mode == "simulation" {
		return &simulation.PatchAdapter{Scenario: scenario}, nil
	}
	if mode != "linux" || n.OS != "linux" {
		return nil, errors.New("no live patch adapter for this OS/mode")
	}
	// Never resolve an arbitrary remote hostname and then patch this machine under its label.
	hostname, _ := os.Hostname()
	if n.Host != "localhost" && n.Host != "127.0.0.1" && n.Host != "::1" && (hostname == "" || n.Host != hostname) {
		return nil, fmt.Errorf("node %q host %q is remote; live patching only supports this local host", n.Name, n.Host)
	}
	return linux.NewPatchAdapter(patching.CommandExecutor{Timeout: cfg.Timeout}), nil
}

func runPatch(cmd *cobra.Command, action string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	inv, err := inventory.Load(cfg.InventoryPath)
	if err != nil {
		return err
	}
	name, _ := cmd.Flags().GetString("node")
	node, ok := inv.Find(name)
	if !ok {
		return fmt.Errorf("node %q not found", name)
	}
	format, _ := cmd.Flags().GetString("format")
	if format != "table" && format != "json" {
		return errors.New("format must be table or json")
	}
	store := patching.Store{Dir: cfg.PatchHistoryPath}
	if action == "history" {
		records, err := store.History(name)
		if err != nil {
			return err
		}
		if format == "json" {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(records)
		}
		for _, r := range records {
			printPatch(cmd.OutOrStdout(), r)
		}
		if len(records) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No patch history for", name)
		}
		return nil
	}
	mode, err := node.ExecutionMode(cfg.Mode)
	if err != nil {
		return err
	}
	scenario, _ := cmd.Flags().GetString("scenario")
	if scenario != "success" && scenario != "failure" && scenario != "no-updates" {
		return errors.New("scenario must be success, failure, or no-updates")
	}
	if mode != "simulation" && cmd.Flags().Changed("scenario") {
		return errors.New("--scenario is only valid for simulation nodes")
	}
	adapter, err := patchAdapter(node, mode, scenario, cfg)
	if err != nil {
		return err
	}
	apply, _ := cmd.Flags().GetBool("apply")
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w := patching.Workflow{Adapter: adapter, Health: collector(mode), Store: store, Timeout: cfg.Timeout}
	r, runErr := w.Run(ctx, name, mode, action, apply, interactiveConfirmation(cmd))
	if format == "json" {
		err = json.NewEncoder(cmd.OutOrStdout()).Encode(r)
	} else {
		printPatch(cmd.OutOrStdout(), r)
	}
	return errors.Join(runErr, err)
}

func printPatch(out io.Writer, r patching.Record) {
	fmt.Fprintf(out, "operation=%s node=%s mode=%s simulated=%t action=%s status=%s stage=%s\n", r.ID, r.Node, r.Mode, r.Simulated, r.Action, r.Status, r.Stage)
	for _, p := range r.Selected {
		security := "unknown"
		if p.Security != nil && *p.Security {
			security = "yes"
		}
		fmt.Fprintf(out, "  %s %s -> %s security=%s\n", p.Name, p.Installed, p.Candidate, security)
	}
	fmt.Fprintf(out, "selected=%d updated=%d", len(r.Selected), len(r.Updated))
	if r.RebootRequired != nil {
		fmt.Fprintf(out, " reboot_required=%t", *r.RebootRequired)
	} else {
		fmt.Fprint(out, " reboot_required=unknown")
	}
	fmt.Fprintln(out)
	for _, detail := range r.Errors {
		fmt.Fprintln(out, "error:", detail)
	}
}

func interactiveConfirmation(cmd *cobra.Command) patching.Confirmation {
	return func(ctx context.Context, r patching.Record) (bool, error) {
		f, ok := cmd.InOrStdin().(*os.File)
		if !ok || !term.IsTerminal(int(f.Fd())) {
			return false, errors.New("installation requires an interactive terminal; piped/unattended approval is refused")
		}
		printPatch(cmd.ErrOrStderr(), r)
		if r.Simulated {
			fmt.Fprintln(cmd.ErrOrStderr(), "SIMULATION: no OS commands will be executed.")
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "Install the displayed updates? Type %q: ", "apply "+r.Node)
		type response struct {
			text string
			err  error
		}
		ch := make(chan response, 1)
		go func() { line, err := bufio.NewReader(f).ReadString('\n'); ch <- response{line, err} }()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case answer := <-ch:
			if answer.err != nil {
				return false, answer.err
			}
			return strings.TrimSpace(answer.text) == "apply "+r.Node, nil
		}
	}
}
