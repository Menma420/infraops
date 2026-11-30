package linux

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestHealthCollectorWithProcFixture(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "stat"), []byte("cpu 100 0 100 200 0 0 0 0 0 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "meminfo"), []byte("MemTotal:       1000 kB\nMemAvailable:    250 kB\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "uptime"), []byte("123.9 0.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := (HealthCollector{ProcRoot: d, DiskPath: d}).Collect(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if *m.MemoryPercent != 75 || *m.UptimeSeconds != 123 {
		t.Fatalf("unexpected metrics: %#v", m)
	}
}

func TestMemoryPercentHighMemory(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "meminfo"), []byte("MemTotal: 1000000 kB\nMemAvailable: 10000 kB\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := memoryPercent(d)
	if err != nil {
		t.Fatal(err)
	}
	if got != 99 {
		t.Fatalf("got %.2f, want 99", got)
	}
}

func TestMemoryPercentRejectsMalformedInput(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "meminfo"), []byte("MemTotal: not-a-number kB\nMemAvailable: 10 kB\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := memoryPercent(d); err == nil {
		t.Fatal("expected malformed MemTotal error")
	}
}

func TestMemoryPercentRejectsMissingAvailable(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "meminfo"), []byte("MemTotal: 100 kB\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := memoryPercent(d); err == nil {
		t.Fatal("expected missing MemAvailable error")
	}
}
