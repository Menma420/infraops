package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/example/infraops/internal/monitoring"
)

func TestMonitorCheckUsesDedicatedConfigAndSimulation(t *testing.T) {
	dir := t.TempDir()
	inv := filepath.Join(dir, "inventory.yaml")
	cfg := filepath.Join(dir, "monitoring.yaml")
	if err := os.WriteFile(inv, []byte("nodes:\n- name: lab\n  os: simulation\n  host: lab\n  mode: simulation\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("inventory_path: "+inv+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := root()
	out := new(bytes.Buffer)
	cmd.SetOut(out)
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs([]string{"monitor", "--monitoring-config", cfg, "check", "--node", "lab"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var snapshot monitoring.Snapshot
	if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Nodes) != 1 || !snapshot.Nodes[0].Metrics.Simulated || !snapshot.Nodes[0].Success {
		t.Fatal(snapshot)
	}
}
func TestMonitorStatusQueriesRunningExporter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status" {
			t.Errorf("path %s", r.URL.Path)
		}
		fmt.Fprintln(w, `{"nodes":[]}`)
	}))
	defer server.Close()
	host, port, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "monitoring.yaml")
	if err := os.WriteFile(path, []byte("listen_address: "+host+"\nport: "+port+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := root()
	out := new(bytes.Buffer)
	cmd.SetOut(out)
	cmd.SetArgs([]string{"monitor", "--monitoring-config", path, "status"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(out.Bytes()) {
		t.Fatal(out.String())
	}
}
