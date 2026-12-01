package configuration

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/example/infraops/internal/inventory"
	"gopkg.in/yaml.v3"
)

const FileRoot = "/etc/infraops"
const MaxFileSize = 64 * 1024

var PackageName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*(?::[a-z0-9][a-z0-9-]*)?$`)
var ServiceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}$`)
var confName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*\.conf$`)
var checksum = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Desired struct {
	Version int      `yaml:"version"`
	Targets []Target `yaml:"targets"`
}
type Target struct {
	Node     string    `yaml:"node"`
	Mode     string    `yaml:"mode,omitempty"`
	Packages []Package `yaml:"packages,omitempty"`
	Services []Service `yaml:"services,omitempty"`
	Files    []File    `yaml:"files,omitempty"`
}
type Package struct {
	Name  string `yaml:"name"`
	State string `yaml:"state"`
}
type Service struct {
	Name    string `yaml:"name"`
	State   string `yaml:"state,omitempty"`
	Enabled *bool  `yaml:"enabled,omitempty"`
}
type File struct {
	Path     string  `yaml:"path"`
	Content  *string `yaml:"content,omitempty"`
	Checksum string  `yaml:"checksum,omitempty"`
}

func Load(path string, inv inventory.Inventory, defaultMode string) (Desired, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Desired{}, err
	}
	return Parse(b, inv, defaultMode)
}
func Parse(data []byte, inv inventory.Inventory, defaultMode string) (Desired, error) {
	var desired Desired
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&desired); err != nil {
		return desired, fmt.Errorf("desired state YAML: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return desired, errors.New("desired state must contain exactly one YAML document")
	}
	if desired.Version != 1 || len(desired.Targets) == 0 {
		return desired, errors.New("version must be 1 and targets must not be empty")
	}
	seen := map[string]bool{}
	for i := range desired.Targets {
		t := &desired.Targets[i]
		n, ok := inv.Find(t.Node)
		if !ok || seen[t.Node] {
			return desired, fmt.Errorf("unknown or duplicate target %q", t.Node)
		}
		seen[t.Node] = true
		mode, err := n.ExecutionMode(defaultMode)
		if err != nil {
			return desired, err
		}
		if t.Mode != "" && t.Mode != mode {
			return desired, fmt.Errorf("node %s: desired mode %q conflicts with inventory mode %q (use linux or simulation)", t.Node, t.Mode, mode)
		}
		t.Mode = mode
		if mode == "linux" {
			if err := LocalNode(n); err != nil {
				return desired, err
			}
		}
		resources, err := t.Resources()
		if err != nil {
			return desired, fmt.Errorf("node %s: %w", t.Node, err)
		}
		if len(resources) == 0 {
			return desired, fmt.Errorf("node %s has no resources", t.Node)
		}
	}
	return desired, nil
}
func LocalNode(n inventory.Node) error {
	hostname, _ := os.Hostname()
	if n.OS != "linux" || n.Host != "localhost" && n.Host != "127.0.0.1" && n.Host != "::1" && (hostname == "" || n.Host != hostname) {
		return fmt.Errorf("node %s: live configuration requires a local Linux target; remote execution is unsupported", n.Name)
	}
	return nil
}
func ValidateFilePath(path string) error {
	if filepath.Clean(path) != path || filepath.Dir(path) != FileRoot || !confName.MatchString(filepath.Base(path)) {
		return fmt.Errorf("file path must be a direct .conf file under %s", FileRoot)
	}
	return nil
}
func (t Target) Resources() ([]Resource, error) {
	out := []Resource{}
	seen := map[string]bool{}
	add := func(r Resource) error {
		key := r.Kind + ":" + r.Name
		if seen[key] {
			return fmt.Errorf("duplicate resource %s", key)
		}
		seen[key] = true
		out = append(out, r)
		return nil
	}
	for _, p := range t.Packages {
		if !PackageName.MatchString(p.Name) || p.State != "present" {
			return nil, fmt.Errorf("invalid package %q: only state present is supported", p.Name)
		}
		if err := add(Resource{Kind: "package", Name: p.Name, Desired: State{Present: Bool(true)}}); err != nil {
			return nil, err
		}
	}
	for _, s := range t.Services {
		if !ServiceName.MatchString(s.Name) || strings.Contains(s.Name, "..") || strings.Contains(s.Name, "@.") {
			return nil, fmt.Errorf("invalid service %q", s.Name)
		}
		name := s.Name
		if !strings.Contains(name, ".") {
			name += ".service"
		}
		if !strings.HasSuffix(name, ".service") {
			return nil, errors.New("only .service systemd units are supported")
		}
		state := State{Enabled: s.Enabled}
		switch s.State {
		case "running":
			state.Running = Bool(true)
		case "stopped":
			state.Running = Bool(false)
		case "enabled", "disabled":
			v := s.State == "enabled"
			if s.Enabled != nil && *s.Enabled != v {
				return nil, errors.New("conflicting service enabled declaration")
			}
			state.Enabled = Bool(v)
		case "":
			if s.Enabled == nil {
				return nil, errors.New("service needs state or enabled")
			}
		default:
			return nil, fmt.Errorf("invalid service state %q", s.State)
		}
		if err := add(Resource{Kind: "service", Name: name, Desired: state}); err != nil {
			return nil, err
		}
	}
	for _, f := range t.Files {
		if err := ValidateFilePath(f.Path); err != nil {
			return nil, err
		}
		if f.Content == nil && f.Checksum == "" || f.Checksum != "" && !checksum.MatchString(f.Checksum) {
			return nil, errors.New("file needs content or a lowercase SHA256 checksum")
		}
		hash := f.Checksum
		if f.Content != nil {
			if len(*f.Content) > MaxFileSize {
				return nil, errors.New("file content exceeds 64KiB")
			}
			computed := Digest(*f.Content)
			if hash != "" && hash != computed {
				return nil, errors.New("file content/checksum mismatch")
			}
			hash = computed
		}
		if err := add(Resource{Kind: "file", Name: f.Path, Desired: State{Present: Bool(true), Checksum: hash}, Content: f.Content}); err != nil {
			return nil, err
		}
	}
	return out, nil
}
