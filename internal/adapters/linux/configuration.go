package linux

import (
	"context"
	"errors"
	"fmt"
	"strings"

	cm "github.com/example/infraops/internal/configuration"
	"github.com/example/infraops/internal/patching"
)

type ConfigurationAdapter struct {
	Patch PatchAdapter
	Files cm.SafeFiles
}

func NewConfigurationAdapter(executor patching.Executor) ConfigurationAdapter {
	return ConfigurationAdapter{Patch: NewPatchAdapter(executor)}
}
func (ConfigurationAdapter) Simulated() bool { return false }
func validateConfigResource(r cm.Resource) error {
	switch r.Kind {
	case "package":
		if !cm.PackageName.MatchString(r.Name) || r.Desired.Present == nil || !*r.Desired.Present {
			return errors.New("invalid package resource")
		}
	case "service":
		if !cm.ServiceName.MatchString(r.Name) || !strings.HasSuffix(r.Name, ".service") || strings.Contains(r.Name, "..") || strings.Contains(r.Name, "@.") || r.Desired.Running == nil && r.Desired.Enabled == nil {
			return errors.New("invalid service resource")
		}
	case "file":
		return cm.ValidateFilePath(r.Name)
	default:
		return errors.New("unknown configuration resource type")
	}
	return nil
}
func (a ConfigurationAdapter) Inspect(ctx context.Context, r cm.Resource) (cm.State, []cm.Command, error) {
	if err := ctx.Err(); err != nil {
		return cm.State{}, nil, err
	}
	if err := validateConfigResource(r); err != nil {
		return cm.State{}, nil, err
	}
	switch r.Kind {
	case "file":
		s, err := a.Files.Inspect(ctx, r.Name)
		return s, nil, err
	case "package":
		if err := a.Patch.supported(); err != nil {
			return cm.State{}, nil, err
		}
		command, err := a.Patch.Executor.Run(ctx, "dpkg-query", "-W", "-f=${db:Status-Status}\t${Version}\n", "--", r.Name)
		commands := []cm.Command{cm.Summarize(command)}
		// dpkg-query exit 1 with the C-locale missing-package diagnostic is absence,
		// not a generic permission/database/timeout error.
		missing := "dpkg-query: no packages found matching " + r.Name
		if err != nil && command.ExitCode == 1 && strings.TrimSpace(command.Stderr) == missing {
			return cm.State{Present: cm.Bool(false)}, commands, nil
		}
		if err != nil {
			return cm.State{}, commands, err
		}
		fields := strings.Split(strings.TrimSpace(command.Stdout), "\t")
		if len(fields) != 2 || strings.Contains(fields[1], "\n") {
			return cm.State{}, commands, errors.New("unrecognized dpkg-query state")
		}
		installed := fields[0] == "installed"
		if fields[0] != "installed" && fields[0] != "not-installed" && fields[0] != "config-files" {
			return cm.State{}, commands, errors.New("package is in a transitional/broken state; manual repair required")
		}
		return cm.State{Present: cm.Bool(installed), Version: fields[1]}, commands, nil
	case "service":
		command, err := a.Patch.Executor.Run(ctx, "systemctl", "show", "--property=LoadState,ActiveState,UnitFileState", "--", r.Name)
		commands := []cm.Command{cm.Summarize(command)}
		if err != nil {
			return cm.State{}, commands, err
		}
		fields := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(command.Stdout), "\n") {
			key, value, ok := strings.Cut(line, "=")
			if ok {
				fields[key] = value
			}
		}
		if fields["LoadState"] != "loaded" {
			return cm.State{}, commands, errors.New("service is not loaded; missing/masked units are not managed")
		}
		s := cm.State{}
		switch fields["ActiveState"] {
		case "active":
			s.Running = cm.Bool(true)
		case "inactive", "failed":
			s.Running = cm.Bool(false)
		default:
			return s, commands, errors.New("service has transitional/unrecognized active state")
		}
		switch fields["UnitFileState"] {
		case "enabled":
			s.Enabled = cm.Bool(true)
		case "disabled":
			s.Enabled = cm.Bool(false)
		default:
			if r.Desired.Enabled != nil {
				return s, commands, errors.New("service enabling requires a persistent enabled/disabled unit; static/transient/masked units refused")
			}
		}
		return s, commands, nil
	}
	return cm.State{}, nil, errors.New("unknown resource")
}
func (a ConfigurationAdapter) Plan(ctx context.Context, r cm.Resource, before cm.State) (cm.Plan, error) {
	var plan cm.Plan
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if err := validateConfigResource(r); err != nil {
		return plan, err
	}
	switch r.Kind {
	case "package":
		if before.Present == nil || *before.Present {
			return plan, errors.New("installation plan requires a missing package")
		}
		if err := a.Patch.supported(); err != nil {
			return plan, err
		}
		command, err := a.Patch.Executor.Run(ctx, "apt-get", "--simulate", "--no-remove", "--no-upgrade", "install", r.Name)
		plan.Commands = append(plan.Commands, cm.Summarize(command))
		if err != nil {
			return plan, err
		}
		packages, err := parseAPTPlan(command.Stdout, true)
		if err != nil {
			return plan, errors.New("APT simulation output is invalid or proposes a forbidden removal; raw output is not retained in configuration audit")
		}
		if len(packages) != 1 || packages[0].Name != r.Name || packages[0].Installed != "" {
			return plan, errors.New("APT plan includes dependencies/upgrades or lacks the requested install; only a single explicitly declared package may change")
		}
		plan.Action = "install missing package (version pinned)"
		plan.Candidate = packages[0].Candidate
	case "service":
		plan.Action = "converge explicitly declared service state"
	case "file":
		if r.Content == nil {
			return plan, errors.New("checksum-only drift is inspectable but cannot be repaired without content")
		}
		plan.Action = "atomically replace file; back up existing content; verify SHA256; requires pre-existing /etc/infraops"
	}
	return plan, nil
}
func (a ConfigurationAdapter) Apply(ctx context.Context, r cm.Resource, before cm.State, plan cm.Plan, id string) (effect cm.Effect, retErr error) {
	if err := ctx.Err(); err != nil {
		return effect, err
	}
	if err := validateConfigResource(r); err != nil {
		return effect, err
	}
	if a.Patch.EUID == nil || a.Patch.EUID() != 0 {
		return effect, errors.New("elevated permissions required: explicitly run InfraOps as root; no sudo is invoked")
	}
	switch r.Kind {
	case "file":
		return a.Files.Apply(ctx, r, before, id)
	case "package":
		// Recheck APT's read-only plan after confirmation; only the approved version
		// of this missing package may change. All dependencies must already exist.
		current, err := a.Plan(ctx, r, before)
		effect.Commands = append(effect.Commands, current.Commands...)
		if err != nil {
			return effect, err
		}
		if current.Candidate != plan.Candidate || !packageVersion.MatchString(plan.Candidate) {
			return effect, errors.New("APT candidate changed since approval")
		}
		command, err := a.Patch.Executor.Run(ctx, "apt-get", "--assume-yes", "--no-remove", "--no-upgrade", "-o", "DPkg::Lock::Timeout=0", "install", r.Name+"="+plan.Candidate)
		effect.Commands = append(effect.Commands, cm.Summarize(command))
		return effect, err
	case "service":
		actions := []string{}
		if r.Desired.Enabled != nil && (before.Enabled == nil || *r.Desired.Enabled != *before.Enabled) {
			action := "disable"
			if *r.Desired.Enabled {
				action = "enable"
			}
			actions = append(actions, action)
		}
		if r.Desired.Running != nil && (before.Running == nil || *r.Desired.Running != *before.Running) {
			action := "stop"
			if *r.Desired.Running {
				action = "start"
			}
			actions = append(actions, action)
		}
		for _, action := range actions {
			command, err := a.Patch.Executor.Run(ctx, "systemctl", action, "--", r.Name)
			effect.Commands = append(effect.Commands, cm.Summarize(command))
			if err != nil {
				return effect, fmt.Errorf("service %s: %w", action, err)
			}
		}
		return effect, nil
	}
	return effect, errors.New("unknown resource")
}
