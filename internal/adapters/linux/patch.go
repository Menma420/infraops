package linux

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/example/infraops/internal/patching"
)

type PatchAdapter struct {
	Executor   patching.Executor
	OSRelease  string
	RebootFile string
	EUID       func() int
}

func NewPatchAdapter(executor patching.Executor) PatchAdapter {
	return PatchAdapter{Executor: executor, OSRelease: "/etc/os-release", RebootFile: "/var/run/reboot-required", EUID: os.Geteuid}
}

func (PatchAdapter) Simulated() bool { return false }

func (a PatchAdapter) supported() error {
	b, err := os.ReadFile(a.OSRelease)
	if err != nil {
		return fmt.Errorf("read OS identification: %w", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		key, val, ok := strings.Cut(line, "=")
		if !ok || (key != "ID" && key != "ID_LIKE") {
			continue
		}
		for _, id := range strings.Fields(strings.Trim(val, `"`)) {
			if id == "debian" || id == "ubuntu" {
				return nil
			}
		}
	}
	return errors.New("live patching requires a Debian/Ubuntu-based Linux system")
}

func (a PatchAdapter) Discover(ctx context.Context) (patching.Step, error) {
	step := patching.Step{Packages: []patching.Package{}}
	if err := a.supported(); err != nil {
		return step, err
	}
	r, err := a.Executor.Run(ctx, "apt-get", "--simulate", "--no-remove", "upgrade")
	step.Commands = append(step.Commands, r)
	if err != nil {
		return step, err
	}
	step.Packages, err = parsePlan(r.Stdout)
	return step, err
}

var packageName = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*(?::[a-z0-9][a-z0-9-]*)?$`)
var packageVersion = regexp.MustCompile(`^[A-Za-z0-9.+:~_-]+$`)

func pinned(packages []patching.Package) ([]string, error) {
	args := []string{}
	seen := map[string]bool{}
	for _, p := range packages {
		if !packageName.MatchString(p.Name) || !packageVersion.MatchString(p.Candidate) || p.Installed == "" || seen[p.Name] {
			return nil, fmt.Errorf("invalid or duplicate package selection %q", p.Name)
		}
		seen[p.Name] = true
		args = append(args, p.Name+"="+p.Candidate)
	}
	return args, nil
}

func (a PatchAdapter) Plan(ctx context.Context, packages []patching.Package) (patching.Step, error) {
	step := patching.Step{Packages: []patching.Package{}}
	if err := a.supported(); err != nil {
		return step, err
	}
	args, err := pinned(packages)
	if err != nil || len(args) == 0 {
		return step, err
	}
	args = append([]string{"--simulate", "--no-remove", "--only-upgrade", "install"}, args...)
	r, err := a.Executor.Run(ctx, "apt-get", args...)
	step.Commands = append(step.Commands, r)
	if err != nil {
		return step, err
	}
	step.Packages, err = parsePlan(r.Stdout)
	if err != nil {
		return step, err
	}
	if !samePlan(packages, step.Packages) {
		return step, errors.New("APT plan changed or includes unselected dependencies; review a new check/plan")
	}
	return step, nil
}

func samePlan(a, b []patching.Package) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]patching.Package{}
	for _, p := range a {
		m[p.Name] = p
	}
	for _, p := range b {
		want, ok := m[p.Name]
		if !ok || want.Installed != p.Installed || want.Candidate != p.Candidate {
			return false
		}
		delete(m, p.Name)
	}
	return len(m) == 0
}

func (a PatchAdapter) Apply(ctx context.Context, packages []patching.Package) (patching.Step, error) {
	step := patching.Step{Packages: []patching.Package{}}
	if a.EUID() != 0 {
		return step, errors.New("elevated permissions required: run InfraOps as root explicitly; it never invokes sudo")
	}
	if len(packages) == 0 {
		return step, nil
	}
	// Revalidate the exact approved package versions immediately before installation.
	plan, err := a.Plan(ctx, packages)
	step.Commands = append(step.Commands, plan.Commands...)
	if err != nil {
		return step, err
	}
	args, err := pinned(packages)
	if err != nil {
		return step, err
	}
	args = append([]string{"--assume-yes", "--no-remove", "--only-upgrade", "-o", "DPkg::Lock::Timeout=0", "install"}, args...)
	r, applyErr := a.Executor.Run(ctx, "apt-get", args...)
	step.Commands = append(step.Commands, r)
	// APT may fail after partially updating packages; query actual installed versions.
	queryArgs := []string{"-W", "-f=${binary:Package}\t${Version}\t${db:Status-Status}\n"}
	for _, p := range packages {
		queryArgs = append(queryArgs, p.Name)
	}
	query, queryErr := a.Executor.Run(context.WithoutCancel(ctx), "dpkg-query", queryArgs...)
	step.Commands = append(step.Commands, query)
	installed := map[string]string{}
	for _, line := range strings.Split(query.Stdout, "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 3 && f[2] == "installed" {
			installed[f[0]] = f[1]
		}
	}
	for _, p := range packages {
		version, ok := installed[p.Name]
		if !ok && !strings.Contains(p.Name, ":") {
			for name, v := range installed {
				if strings.HasPrefix(name, p.Name+":") {
					version, ok = v, true
					break
				}
			}
		}
		if ok && version == p.Candidate {
			step.Packages = append(step.Packages, p)
		}
	}
	if len(step.Packages) != len(packages) && applyErr == nil {
		applyErr = errors.New("not all selected packages verified installed at their candidate versions")
	}
	return step, errors.Join(applyErr, queryErr)
}

var installLine = regexp.MustCompile(`^Inst (\S+)(?: \[([^\]]+)\])? \((\S+)(?: ([^)]*))?\)(?: \[[^\]]*\])*$`)

// APT's C-locale simulation identifies versions and repository suites on Inst lines.
func parsePlan(output string) ([]patching.Package, error) {
	return parseAPTPlan(output, false)
}

// Configuration management may explicitly request new packages; patch upgrades
// retain their original refusal of installations through parsePlan above.
func parseAPTPlan(output string, allowNew bool) ([]patching.Package, error) {
	packages := []patching.Package{}
	s := bufio.NewScanner(strings.NewReader(output))
	for s.Scan() {
		line := s.Text()
		if strings.HasPrefix(line, "Remv ") {
			return packages, errors.New("APT proposes a package removal; refusing plan")
		}
		if !strings.HasPrefix(line, "Inst ") {
			continue
		}
		m := installLine.FindStringSubmatch(line)
		if m == nil {
			return packages, fmt.Errorf("unrecognized APT package change: %s", line)
		}
		p := patching.Package{Name: m[1], Installed: m[2], Candidate: m[3], Source: m[4]}
		if allowNew {
			if !packageName.MatchString(p.Name) || !packageVersion.MatchString(p.Candidate) {
				return packages, errors.New("APT proposes an invalid package")
			}
		} else if _, err := pinned([]patching.Package{p}); err != nil {
			return packages, fmt.Errorf("APT proposes a new or invalid package: %w", err)
		}
		// Only trusted Ubuntu/Debian origin labels plus a security suite are positive evidence.
		if securityOrigin.MatchString(p.Source) {
			yes := true
			p.Security = &yes
		}
		packages = append(packages, p)
	}
	return packages, s.Err()
}

var securityOrigin = regexp.MustCompile(`(?:^|[ ,])(?:Ubuntu|Debian(?:-Security)?):[^ ,]*/[a-z0-9.+-]+-security(?:[ ,]|$)`)

func (a PatchAdapter) RebootRequired(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	_, err := os.Stat(a.RebootFile)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
