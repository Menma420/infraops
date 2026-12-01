package monitoring

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestMonitoringAssets(t *testing.T) {
	root := filepath.Join("..", "..")
	var rules struct {
		Groups []struct {
			Name  string `yaml:"name"`
			Rules []struct {
				Alert       string            `yaml:"alert"`
				Expr        string            `yaml:"expr"`
				For         string            `yaml:"for"`
				Labels      map[string]string `yaml:"labels"`
				Annotations map[string]string `yaml:"annotations"`
			} `yaml:"rules"`
		} `yaml:"groups"`
	}
	b, err := os.ReadFile(filepath.Join(root, "monitoring/prometheus/rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(b, &rules); err != nil {
		t.Fatal(err)
	}
	if len(rules.Groups) != 1 || len(rules.Groups[0].Rules) != 7 {
		t.Fatal("missing rules")
	}
	for _, r := range rules.Groups[0].Rules {
		if r.Alert == "" || r.Expr == "" || r.For == "" || r.Labels["severity"] == "" || r.Annotations["summary"] == "" || r.Annotations["description"] == "" {
			t.Fatal("incomplete rule", r.Alert)
		}
	}
	var dashboard struct {
		UID    string            `json:"uid"`
		Panels []json.RawMessage `json:"panels"`
	}
	b, err = os.ReadFile(filepath.Join(root, "monitoring/grafana/dashboards/infraops.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &dashboard); err != nil {
		t.Fatal(err)
	}
	if dashboard.UID != "infraops-overview" || len(dashboard.Panels) != 9 {
		t.Fatal("dashboard panels missing")
	}
}
