package simulation

import (
	"context"
	"testing"
)

func TestHealthCollectorIsDeterministic(t *testing.T) {
	c := HealthCollector{}
	a, err := c.Collect(context.Background(), "node")
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Collect(context.Background(), "node")
	if err != nil {
		t.Fatal(err)
	}
	if *a.CPUPercent != *b.CPUPercent || *a.MemoryPercent != *b.MemoryPercent || a.Status != "ok" || !a.Simulated {
		t.Fatalf("not deterministic: %#v %#v", a, b)
	}
}
