package health

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestUnavailableSerializesNullMetricsAndError(t *testing.T) {
	m := Unavailable("windows-sim-01", true, errors.New("adapter unavailable"))
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{`"status":"unavailable"`, `"cpu_percent":null`, `"memory_percent":null`, `"disk_percent":null`, `"uptime_seconds":null`, `"simulated":true`, `"error":"adapter unavailable"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("JSON %q does not contain %q", got, want)
		}
	}
}
