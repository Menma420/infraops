// Package configuration implements bounded, local desired-state operations.
package configuration

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/example/infraops/internal/health"
	"github.com/example/infraops/internal/patching"
)

type State struct {
	Present  *bool  `json:"present,omitempty"`
	Running  *bool  `json:"running,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty"`
	Version  string `json:"version,omitempty"`
	Checksum string `json:"sha256,omitempty"`
}

// Content is deliberately absent from JSON, including persisted audit records.
type Resource struct {
	Kind    string  `json:"type"`
	Name    string  `json:"identifier"`
	Desired State   `json:"desired"`
	Content *string `json:"-"`
}

func Bool(v bool) *bool            { return &v }
func Digest(content string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(content))) }

type Command struct {
	Executable string   `json:"executable"`
	Args       []string `json:"args"`
	ExitCode   int      `json:"exit_code"`
	Failed     bool     `json:"failed"`
}

// Output is captured by the shared executor, but never persisted here: even
// package-manager stderr can contain credentials from repository URLs.
func Summarize(c patching.Command) Command {
	return Command{c.Executable, c.Args, c.ExitCode, c.Error != "" || c.ExitCode != 0}
}

type Plan struct {
	Action    string    `json:"action"`
	Candidate string    `json:"candidate_version,omitempty"`
	Commands  []Command `json:"commands,omitempty"`
}
type Effect struct {
	Commands   []Command `json:"commands,omitempty"`
	BackupPath string    `json:"backup_path,omitempty"`
	Rollback   string    `json:"rollback,omitempty"`
}
type Adapter interface {
	Simulated() bool
	Inspect(context.Context, Resource) (State, []Command, error)
	Plan(context.Context, Resource, State) (Plan, error)
	Apply(context.Context, Resource, State, Plan, string) (Effect, error)
}
type Entry struct {
	Simulated    bool      `json:"simulated"`
	Applied      bool      `json:"applied"`
	Inspected    bool      `json:"inspected"`
	Resource     Resource  `json:"resource"`
	Previous     State     `json:"previous"`
	Observed     *State    `json:"observed,omitempty"`
	Drift        bool      `json:"drift"`
	Plan         Plan      `json:"plan"`
	Inspection   []Command `json:"inspection_commands,omitempty"`
	Effect       Effect    `json:"execution"`
	Approved     bool      `json:"approved"`
	Status       string    `json:"status"`
	Verification string    `json:"verification"`
	Error        string    `json:"error,omitempty"`
}
type Summary struct {
	Inspected          int `json:"resources_inspected"`
	Compliant          int `json:"already_compliant"`
	Drift              int `json:"drift_detected"`
	Planned            int `json:"changes_planned"`
	Applied            int `json:"changes_applied"`
	Failed             int `json:"changes_failed"`
	VerificationFailed int `json:"verification_failures"`
	Live               int `json:"live_operations"`
	Simulated          int `json:"simulated_operations"`
}
type Record struct {
	ID          string          `json:"operation_id"`
	Node        string          `json:"node"`
	OS          string          `json:"os"`
	Mode        string          `json:"mode"`
	Simulated   bool            `json:"simulated"`
	Action      string          `json:"action"`
	StartedAt   time.Time       `json:"started_at"`
	CompletedAt *time.Time      `json:"completed_at"`
	Status      string          `json:"status"`
	Approved    bool            `json:"approved"`
	Entries     []Entry         `json:"resources"`
	Summary     Summary         `json:"summary"`
	PostHealth  *health.Metrics `json:"post_health,omitempty"`
	Healthy     *bool           `json:"healthy,omitempty"`
	Errors      []string        `json:"errors"`
}

func Compliant(want, actual State) bool {
	return (want.Present == nil || actual.Present != nil && *want.Present == *actual.Present) &&
		(want.Running == nil || actual.Running != nil && *want.Running == *actual.Running) &&
		(want.Enabled == nil || actual.Enabled != nil && *want.Enabled == *actual.Enabled) &&
		(want.Checksum == "" || want.Checksum == actual.Checksum)
}
