package configuration

import (
	"strings"
	"testing"

	"github.com/example/infraops/internal/inventory"
)

func testInventory() inventory.Inventory {
	return inventory.Inventory{Nodes: []inventory.Node{{Name: "linux", OS: "linux", Host: "localhost"}, {Name: "win", OS: "windows", Host: "remote", Mode: "simulation"}, {Name: "lab", OS: "simulation", Host: "lab", Mode: "simulation"}, {Name: "remote", OS: "linux", Host: "remote.example"}}}
}
func TestDesiredStrictValidation(t *testing.T) {
	valid := "version: 1\ntargets:\n- node: linux\n  packages:\n  - {name: curl, state: present}\n  services:\n  - {name: cron, state: running, enabled: true}\n  files:\n  - {path: /etc/infraops/example.conf, content: 'hello'}\n"
	d, err := Parse([]byte(valid), testInventory(), "linux")
	if err != nil {
		t.Fatal(err)
	}
	resources, err := d.Targets[0].Resources()
	if err != nil || len(resources) != 3 || resources[1].Name != "cron.service" || resources[2].Desired.Checksum != Digest("hello") {
		t.Fatal(resources, err)
	}
	for _, text := range []string{
		"not: [valid", strings.Replace(valid, "version: 1", "version: 2", 1), strings.Replace(valid, "version: 1", "version: 1\nunknown: true", 1), valid + "---\nversion: 1\n",
		strings.Replace(valid, "node: linux", "node: missing", 1), strings.Replace(valid, "node: linux", "node: remote", 1), strings.Replace(valid, "node: linux", "node: win\n  mode: linux", 1), strings.Replace(valid, "node: linux", "node: linux\n  mode: simulation", 1), strings.Replace(valid, "node: linux", "node: linux\n  mode: live", 1),
		strings.Replace(valid, "state: present", "state: absent", 1), strings.Replace(valid, "name: curl", "name: --evil", 1), strings.Replace(valid, "state: running", "state: restart", 1), strings.Replace(valid, "name: cron", "name: ../cron", 1), strings.Replace(valid, "name: cron", "name: cron.socket", 1),
		strings.Replace(valid, "  services:", "  - {name: curl, state: present}\n  services:", 1), strings.Replace(valid, "  files:", "  - {name: cron.service, state: stopped}\n  files:", 1), valid + "  - {path: /etc/infraops/example.conf, content: duplicate}\n",
		strings.Replace(valid, "/etc/infraops/example.conf", "/etc/shadow", 1), strings.Replace(valid, "/etc/infraops/example.conf", "/etc/infraops/../shadow", 1), strings.Replace(valid, "/etc/infraops/example.conf", "/etc/infraops/ssh.key", 1), strings.Replace(valid, "/etc/infraops/example.conf", "/etc/infraops/sub/example.conf", 1), strings.Replace(valid, "content: 'hello'", "checksum: invalid", 1), strings.Replace(valid, "content: 'hello'", "content: 'hello', checksum: "+strings.Repeat("a", 64), 1),
		valid + "- node: linux\n  packages: [{name: curl, state: present}]\n",
		strings.Replace(valid, "version: 1", "version: 1\nversion: 1", 1), strings.Replace(valid, "content: 'hello'", "content: '"+strings.Repeat("x", MaxFileSize+1)+"'", 1),
	} {
		if _, err := Parse([]byte(text), testInventory(), "linux"); err == nil {
			t.Fatalf("accepted invalid manifest: %.200s", text)
		}
	}
}
func TestDesiredModeFallbackAndServiceForms(t *testing.T) {
	for _, node := range []string{"win", "lab", "linux"} {
		d, err := Parse([]byte("version: 1\ntargets:\n- node: "+node+"\n  services:\n  - {name: cron, state: enabled}\n  - {name: other, state: disabled}\n"), testInventory(), "linux")
		if err != nil {
			t.Fatal(err)
		}
		want := "simulation"
		if node == "linux" {
			want = "linux"
		}
		if d.Targets[0].Mode != want {
			t.Fatal(d)
		}
	}
	bad := inventory.Inventory{Nodes: []inventory.Node{{Name: "bad", OS: "windows", Host: "localhost"}}}
	if _, err := Parse([]byte("version: 1\ntargets: [{node: bad, packages: [{name: curl, state: present}]}]"), bad, "linux"); err == nil {
		t.Fatal("Windows live accepted")
	}
	for _, state := range []string{"{name: cron}", "{name: cron, state: enabled, enabled: false}"} {
		if _, err := Parse([]byte("version: 1\ntargets: [{node: linux, services: ["+state+"]}]"), testInventory(), "linux"); err == nil {
			t.Fatal(state)
		}
	}
}
