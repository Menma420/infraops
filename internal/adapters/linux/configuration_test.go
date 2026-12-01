package linux

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	cm "github.com/example/infraops/internal/configuration"
	"github.com/example/infraops/internal/patching"
)

type configExecutor struct {
	replies []patching.Command
	calls   []patching.Command
}

func (f *configExecutor) Run(ctx context.Context, name string, args ...string) (patching.Command, error) {
	f.calls = append(f.calls, patching.Command{Executable: name, Args: append([]string{}, args...)})
	if err := ctx.Err(); err != nil {
		return patching.Command{Executable: name, Args: args, ExitCode: -1, Error: err.Error()}, err
	}
	if len(f.replies) == 0 {
		return patching.Command{}, errors.New("unexpected command")
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	r.Executable = name
	r.Args = args
	if r.Error != "" {
		return r, errors.New(r.Error)
	}
	return r, nil
}
func configLinux(t *testing.T, executor *configExecutor) ConfigurationAdapter {
	t.Helper()
	patch := newTestPatch(t, &fakeExecutor{})
	patch.Executor = executor
	return ConfigurationAdapter{Patch: patch}
}
func packageResource() cm.Resource {
	return cm.Resource{Kind: "package", Name: "htop", Desired: cm.State{Present: cm.Bool(true)}}
}

const configInstall = "Inst htop (3.0 Ubuntu:22.04/jammy [amd64])\nConf htop (3.0 Ubuntu:22.04/jammy [amd64])\n"

func TestConfigurationPackageInspectionAndMissingVsFailure(t *testing.T) {
	for _, tc := range []struct {
		reply   patching.Command
		present bool
		bad     bool
	}{
		{patching.Command{Stdout: "installed\t3.0\n"}, true, false},
		{patching.Command{Stdout: "config-files\t2.0\n"}, false, false},
		{patching.Command{ExitCode: 1, Stderr: "dpkg-query: no packages found matching htop\n", Error: "exit 1"}, false, false},
		{patching.Command{ExitCode: 1, Stderr: "permission denied", Error: "exit 1"}, false, true},
		{patching.Command{Stdout: "half-installed\t2.0\n"}, false, true},
		{patching.Command{Stdout: "unexpected"}, false, true},
	} {
		f := &configExecutor{replies: []patching.Command{tc.reply}}
		a := configLinux(t, f)
		s, commands, err := a.Inspect(context.Background(), packageResource())
		if (err != nil) != tc.bad || len(commands) != 1 {
			t.Fatal(s, commands, err)
		}
		if !tc.bad && (s.Present == nil || *s.Present != tc.present) {
			t.Fatal(s)
		}
		if f.calls[0].Executable != "dpkg-query" || !reflect.DeepEqual(f.calls[0].Args, []string{"-W", "-f=${db:Status-Status}\t${Version}\n", "--", "htop"}) {
			t.Fatal(f.calls)
		}
	}
}
func TestConfigurationAPTPlanningAndApplication(t *testing.T) {
	f := &configExecutor{replies: []patching.Command{{Stdout: configInstall}, {Stdout: configInstall}, {Stdout: "installed"}}}
	a := configLinux(t, f)
	r := packageResource()
	before := cm.State{Present: cm.Bool(false)}
	plan, err := a.Plan(context.Background(), r, before)
	if err != nil || plan.Candidate != "3.0" || len(f.calls) != 1 || !strings.Contains(strings.Join(f.calls[0].Args, " "), "--simulate") {
		t.Fatal(plan, err)
	}
	effect, err := a.Apply(context.Background(), r, before, plan, "id")
	if err != nil || len(effect.Commands) != 2 || len(f.calls) != 3 {
		t.Fatal(effect, err)
	}
	call := f.calls[2]
	if call.Executable != "apt-get" || !reflect.DeepEqual(call.Args, []string{"--assume-yes", "--no-remove", "--no-upgrade", "-o", "DPkg::Lock::Timeout=0", "install", "htop=3.0"}) {
		t.Fatal(call)
	}
	// The Phase 2 parser still refuses new installs.
	if _, err := parsePlan(configInstall); err == nil {
		t.Fatal("Phase 2 unexpectedly accepts new packages")
	}
	for _, output := range []string{configInstall + "Inst dependency (1.0 Ubuntu:22.04/jammy [amd64])\n", "Remv other [1.0]\n", "Inst htop [2.0] (3.0 Ubuntu:22.04/jammy [amd64])\n", "unrecognized no changes", "Inst htop broken"} {
		f := &configExecutor{replies: []patching.Command{{Stdout: output}}}
		if _, err := configLinux(t, f).Plan(context.Background(), r, before); err == nil {
			t.Fatal("unsafe APT plan accepted", output)
		}
	}
	f = &configExecutor{replies: []patching.Command{{Stdout: strings.ReplaceAll(configInstall, "3.0", "4.0")}}}
	a = configLinux(t, f)
	if _, err := a.Apply(context.Background(), r, before, plan, "id"); err == nil || len(f.calls) != 1 {
		t.Fatal("changed candidate installed", f.calls, err)
	}
	f = &configExecutor{replies: []patching.Command{{Stdout: configInstall}, {ExitCode: 100, Error: "APT permission/lock failure"}}}
	a = configLinux(t, f)
	effect, err = a.Apply(context.Background(), r, before, plan, "id")
	if err == nil || len(effect.Commands) != 2 || effect.Commands[1].ExitCode != 100 {
		t.Fatal(effect, err)
	}
}
func TestConfigurationServiceInspectionAndExplicitActions(t *testing.T) {
	r := cm.Resource{Kind: "service", Name: "cron.service", Desired: cm.State{Running: cm.Bool(true), Enabled: cm.Bool(true)}}
	f := &configExecutor{replies: []patching.Command{{Stdout: "LoadState=loaded\nActiveState=inactive\nUnitFileState=disabled\n"}, {}, {}}}
	a := configLinux(t, f)
	before, _, err := a.Inspect(context.Background(), r)
	if err != nil || *before.Running || *before.Enabled {
		t.Fatal(before, err)
	}
	plan, err := a.Plan(context.Background(), r, before)
	if err != nil || len(f.calls) != 1 {
		t.Fatal("plan mutates", err)
	}
	effect, err := a.Apply(context.Background(), r, before, plan, "id")
	if err != nil || len(effect.Commands) != 2 {
		t.Fatal(effect, err)
	}
	for i, action := range []string{"enable", "start"} {
		if !reflect.DeepEqual(f.calls[i+1].Args, []string{action, "--", "cron.service"}) {
			t.Fatal(f.calls)
		}
	}
	r.Desired = cm.State{Running: cm.Bool(false), Enabled: cm.Bool(false)}
	f = &configExecutor{replies: []patching.Command{{}, {}}}
	a = configLinux(t, f)
	_, err = a.Apply(context.Background(), r, cm.State{Running: cm.Bool(true), Enabled: cm.Bool(true)}, cm.Plan{}, "id")
	if err != nil || f.calls[0].Args[0] != "disable" || f.calls[1].Args[0] != "stop" {
		t.Fatal(f.calls, err)
	}
	for _, out := range []string{"LoadState=not-found\nActiveState=inactive\nUnitFileState=\n", "LoadState=loaded\nActiveState=activating\nUnitFileState=enabled\n", "LoadState=loaded\nActiveState=active\nUnitFileState=static\n"} {
		f = &configExecutor{replies: []patching.Command{{Stdout: out}}}
		if _, _, err := configLinux(t, f).Inspect(context.Background(), r); err == nil {
			t.Fatal(out)
		}
	}
	f = &configExecutor{replies: []patching.Command{{ExitCode: 1, Error: "system bus permission denied"}}}
	if _, _, err := configLinux(t, f).Inspect(context.Background(), r); err == nil {
		t.Fatal("bus failure misreported as stopped")
	}
}
func TestConfigurationPermissionValidationAndContextGuards(t *testing.T) {
	f := &configExecutor{}
	a := configLinux(t, f)
	a.Patch.EUID = func() int { return 1000 }
	if _, err := a.Apply(context.Background(), packageResource(), cm.State{}, cm.Plan{}, "id"); err == nil || len(f.calls) != 0 {
		t.Fatal("silent elevation", err)
	}
	for _, r := range []cm.Resource{{Kind: "package", Name: "--bad"}, {Kind: "service", Name: "../cron.service"}, {Kind: "file", Name: "/etc/shadow"}, {Kind: "shell", Name: "echo"}} {
		if _, _, err := a.Inspect(context.Background(), r); err == nil {
			t.Fatal(r)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := a.Inspect(ctx, packageResource()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := a.Plan(ctx, packageResource(), cm.State{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := a.Apply(ctx, packageResource(), cm.State{}, cm.Plan{}, "id"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Fatal("unsafe call", f.calls)
	}
}
