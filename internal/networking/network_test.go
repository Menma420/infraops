package networking

import (
	"context"
	"testing"
)

func TestResolveRejectsBlankHost(t *testing.T) {
	if _, err := Resolve(context.Background(), " "); err == nil {
		t.Fatal("expected validation error")
	}
}
func TestConnectRejectsInvalidPort(t *testing.T) {
	if _, err := Connect(context.Background(), "localhost", 65536); err == nil {
		t.Fatal("expected validation error")
	}
}
