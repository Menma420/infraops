package patching

import (
	"context"
	"time"

	"github.com/example/infraops/internal/health"
)

// Security is true only when a security repository is identified; nil means unknown.
type Package struct {
	Name      string `json:"name"`
	Installed string `json:"installed_version"`
	Candidate string `json:"candidate_version"`
	Security  *bool  `json:"security"`
	Source    string `json:"source"`
}

type Command struct {
	Executable string   `json:"executable"`
	Args       []string `json:"args"`
	Stdout     string   `json:"stdout"`
	Stderr     string   `json:"stderr"`
	ExitCode   int      `json:"exit_code"`
	Error      string   `json:"error,omitempty"`
}

type Step struct {
	Packages []Package `json:"packages"`
	Commands []Command `json:"commands"`
}

type Adapter interface {
	Discover(context.Context) (Step, error)
	Plan(context.Context, []Package) (Step, error)
	Apply(context.Context, []Package) (Step, error)
	RebootRequired(context.Context) (bool, error)
	Simulated() bool
}

type Record struct {
	ID             string          `json:"operation_id"`
	Node           string          `json:"node"`
	Mode           string          `json:"mode"`
	Action         string          `json:"action"`
	Simulated      bool            `json:"simulated"`
	StartedAt      time.Time       `json:"started_at"`
	CompletedAt    *time.Time      `json:"completed_at"`
	Status         string          `json:"status"`
	Stage          string          `json:"stage"`
	Authorized     bool            `json:"authorized"`
	Selected       []Package       `json:"packages_selected"`
	Updated        []Package       `json:"packages_updated"`
	Discovery      Step            `json:"discovery"`
	Plan           Step            `json:"plan"`
	Execution      Step            `json:"execution"`
	PreHealth      *health.Metrics `json:"pre_health"`
	PostHealth     *health.Metrics `json:"post_health"`
	RebootRequired *bool           `json:"reboot_required"`
	Errors         []string        `json:"errors"`
}
