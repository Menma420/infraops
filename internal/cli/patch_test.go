package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/example/infraops/internal/config"
	"github.com/example/infraops/internal/inventory"
	"github.com/example/infraops/internal/patching"
)

func TestPatchAdapterTargets(t *testing.T) {
	cfg := config.Default()
	if _, err := patchAdapter(inventory.Node{Name: "remote", OS: "linux", Host: "remote.example"}, "linux", "success", cfg); err == nil {
		t.Fatal("remote target would patch local machine")
	}
	if _, err := patchAdapter(inventory.Node{OS: "windows"}, "linux", "success", cfg); err == nil {
		t.Fatal("Windows live accepted")
	}
	for _, mode := range []string{"linux", "simulation"} {
		a, err := patchAdapter(inventory.Node{OS: "linux", Host: "localhost"}, mode, "success", cfg)
		if err != nil || a.Simulated() != (mode == "simulation") {
			t.Fatal(a, err)
		}
	}
}

func TestConfirmationRejectsPipe(t *testing.T) {
	cmd := patchCmd()
	cmd.SetIn(strings.NewReader("apply lab\n"))
	if ok, err := interactiveConfirmation(cmd)(context.Background(), patching.Record{Node: "lab"}); err == nil || ok {
		t.Fatal("unattended approval accepted")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	cmd.SetIn(r)
	if ok, err := interactiveConfirmation(cmd)(context.Background(), patching.Record{Node: "lab"}); err == nil || ok {
		t.Fatal("piped file accepted")
	}
}

func TestPatchCLIJSONAndApplyGuards(t *testing.T) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(inv, []byte("nodes:\n- name: lab\n  os: simulation\n  host: lab\n  mode: simulation\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("inventory_path: "+inv+"\npatch_history_path: "+filepath.Join(dir, "audit")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args    []string
		wantErr bool
	}{{[]string{"patch", "plan", "--node", "lab", "--format", "json"}, false}, {[]string{"patch", "apply", "--node", "lab", "--format", "json"}, true}, {[]string{"patch", "apply", "--node", "lab", "--apply", "--format", "json"}, true}} {
		cmd := root()
		out := new(bytes.Buffer)
		cmd.SetOut(out)
		cmd.SetErr(new(bytes.Buffer))
		cmd.SetIn(strings.NewReader("apply lab\n"))
		cmd.SetArgs(append([]string{"--config", cfg}, tc.args...))
		err := cmd.Execute()
		if (err != nil) != tc.wantErr {
			t.Fatal(err)
		}
		var record patching.Record
		if err := json.Unmarshal(out.Bytes(), &record); err != nil {
			t.Fatalf("invalid JSON: %s: %v", out, err)
		}
		if !record.Simulated || record.Authorized || len(record.Updated) != 0 {
			t.Fatalf("unsafe record: %+v", record)
		}
	}
}
