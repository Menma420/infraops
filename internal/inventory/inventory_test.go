package inventory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAndFilter(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "inventory.yaml")
	if err := os.WriteFile(p, []byte("nodes:\n- name: a\n  os: linux\n  host: localhost\n- name: b\n  os: windows\n  host: b\n"), 0600); err != nil {
		t.Fatal(err)
	}
	i, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(i.Filter("linux")) != 1 || i.Filter("linux")[0].Name != "a" {
		t.Fatalf("unexpected filter: %#v", i.Filter("linux"))
	}
}
func TestLoadRejectsDuplicateNames(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "inventory.yaml")
	if err := os.WriteFile(p, []byte("nodes:\n- name: a\n  os: linux\n  host: x\n- name: a\n  os: linux\n  host: y\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("expected duplicate-name error")
	}
}

func TestExecutionModeOverrideAndFallback(t *testing.T) {
	linuxNode := Node{Name: "linux", OS: "linux", Mode: "linux"}
	if mode, err := linuxNode.ExecutionMode("simulation"); err != nil || mode != "linux" {
		t.Fatalf("override failed: mode=%q err=%v", mode, err)
	}
	fallback := Node{Name: "sim", OS: "simulation"}
	if mode, err := fallback.ExecutionMode("simulation"); err != nil || mode != "simulation" {
		t.Fatalf("fallback failed: mode=%q err=%v", mode, err)
	}
}

func TestExecutionModeRejectsIncompatibleCombination(t *testing.T) {
	if _, err := (Node{Name: "windows", OS: "windows", Mode: "linux"}).ExecutionMode("linux"); err == nil {
		t.Fatal("expected Windows live mode error")
	}
	if _, err := (Node{Name: "simulation", OS: "simulation", Mode: "linux"}).ExecutionMode("linux"); err == nil {
		t.Fatal("expected simulation OS live mode error")
	}
}

func TestLoadRejectsIncompatibleExplicitMode(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "inventory.yaml")
	if err := os.WriteFile(p, []byte("nodes:\n- name: windows\n  os: windows\n  host: win\n  mode: linux\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("expected incompatible mode error")
	}
}
