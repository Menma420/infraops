package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cm "github.com/example/infraops/internal/configuration"
)

func TestConfigurationConfirmationRefusesUnattendedLiveApproval(t *testing.T) {
	cmd := configurationCmd()
	cmd.SetIn(strings.NewReader("apply local\n"))
	if ok, err := configurationConfirmation(cmd)(context.Background(), cm.Record{Node: "local"}); err == nil || ok {
		t.Fatal("unattended approval accepted")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	cmd.SetIn(r)
	if ok, err := configurationConfirmation(cmd)(context.Background(), cm.Record{Node: "local"}); err == nil || ok {
		t.Fatal("pipe accepted")
	}
	if ok, err := configurationConfirmation(cmd)(context.Background(), cm.Record{Simulated: true}); err != nil || !ok {
		t.Fatal("simulation incorrectly requires a live terminal", err)
	}
}
func TestConfigurationCLIWorkflowAndHistory(t *testing.T) {
	dir := t.TempDir()
	inventory := filepath.Join(dir, "inventory.yaml")
	cfg := filepath.Join(dir, "config.yaml")
	desired := filepath.Join(dir, "desired.yaml")
	monitoring := filepath.Join(dir, "monitoring.yaml")
	for path, data := range map[string]string{
		inventory:  "nodes:\n- {name: win, os: windows, host: remote, mode: simulation}\n",
		cfg:        "inventory_path: " + inventory + "\nconfig_history_path: " + filepath.Join(dir, "audit") + "\npatch_history_path: " + filepath.Join(dir, "patch-lock") + "\n",
		desired:    "version: 1\ntargets:\n- node: win\n  packages: [{name: curl, state: present}]\n  services: [{name: cron, state: running}]\n",
		monitoring: "inventory_path: " + inventory + "\n",
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		args []string
		bad  bool
	}{{[]string{"validate"}, false}, {[]string{"inspect", "--node", "win"}, false}, {[]string{"plan"}, false}, {[]string{"apply"}, true}, {[]string{"apply", "--apply", "--monitoring-config", monitoring}, false}, {[]string{"apply", "--apply", "--monitoring-config", monitoring, "--scenario", "failure"}, true}, {[]string{"apply", "--apply", "--monitoring-config", monitoring, "--scenario", "verification-failure"}, true}} {
		cmd := root()
		out := new(bytes.Buffer)
		cmd.SetOut(out)
		cmd.SetErr(new(bytes.Buffer))
		cmd.SetIn(strings.NewReader("ignored"))
		cmd.SetArgs(append([]string{"--config", cfg, "config", "--file", desired, "--format", "json"}, tc.args...))
		err := cmd.Execute()
		if (err != nil) != tc.bad {
			t.Fatalf("%v: %v %s", tc.args, err, out)
		}
		if !json.Valid(out.Bytes()) {
			t.Fatal("not machine readable", out)
		}
		if tc.args[0] != "validate" {
			var records []cm.Record
			if err := json.Unmarshal(out.Bytes(), &records); err != nil || len(records) != 1 || !records[0].Simulated {
				t.Fatal(records, err)
			}
		}
	}
	cmd := root()
	out := new(bytes.Buffer)
	cmd.SetOut(out)
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs([]string{"--config", cfg, "config", "history", "--format", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var records []cm.Record
	if err := json.Unmarshal(out.Bytes(), &records); err != nil || len(records) != 6 {
		t.Fatal(len(records), err, out)
	}
}
