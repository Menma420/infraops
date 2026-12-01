package linux

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/example/infraops/internal/patching"
)

const upgrades = "Reading package lists...\nInst openssl [1.0] (1.1 Ubuntu:22.04/jammy-security [amd64])\nConf openssl (1.1 Ubuntu:22.04/jammy-security [amd64])\nInst curl [2.0] (2.1 Ubuntu:22.04/jammy-updates [amd64])\n"

type reply struct {
	out  string
	err  error
	code int
}
type fakeExecutor struct {
	replies []reply
	calls   []patching.Command
}

func (f *fakeExecutor) Run(ctx context.Context, name string, args ...string) (patching.Command, error) {
	r := patching.Command{Executable: name, Args: args, ExitCode: -1}
	f.calls = append(f.calls, r)
	if err := ctx.Err(); err != nil {
		r.Error = err.Error()
		return r, err
	}
	if len(f.replies) == 0 {
		return r, errors.New("unexpected command")
	}
	response := f.replies[0]
	f.replies = f.replies[1:]
	r.Stdout, r.ExitCode = response.out, response.code
	if response.err != nil {
		r.Error, r.Stderr = response.err.Error(), "fake command failure"
	}
	return r, response.err
}

func newTestPatch(t *testing.T, executor *fakeExecutor) PatchAdapter {
	t.Helper()
	dir := t.TempDir()
	release := filepath.Join(dir, "os-release")
	if err := os.WriteFile(release, []byte("ID=pop\nID_LIKE=\"ubuntu debian\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return PatchAdapter{Executor: executor, OSRelease: release, RebootFile: filepath.Join(dir, "reboot-required"), EUID: func() int { return 0 }}
}

func TestAPTDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		count        int
	}{{"none", "0 upgraded, 0 newly installed\n", 0}, {"available", upgrades, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeExecutor{replies: []reply{{out: tc.output}}}
			a := newTestPatch(t, f)
			s, err := a.Discover(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(s.Packages) != tc.count {
				t.Fatalf("packages: %+v", s.Packages)
			}
			if tc.count > 0 && (s.Packages[0].Security == nil || !*s.Packages[0].Security || s.Packages[1].Security != nil || s.Packages[0].Installed != "1.0" || s.Packages[0].Candidate != "1.1") {
				t.Fatalf("metadata: %+v", s.Packages)
			}
			if len(f.calls) != 1 || strings.Join(f.calls[0].Args, " ") != "--simulate --no-remove upgrade" {
				t.Fatalf("unsafe discovery: %+v", f.calls)
			}
		})
	}
}

func TestAPTPlanParsing(t *testing.T) {
	annotated := "Inst libperl5.34 [5.34.0-3ubuntu1.5] (5.34.0-3ubuntu1.10 Ubuntu:22.04/jammy-security, Ubuntu:22.04/jammy-updates [amd64]) [perl:amd64 ]"
	if p, err := parsePlan(annotated); err != nil || len(p) != 1 || p[0].Security == nil {
		t.Fatalf("dependency annotation rejected: %+v %v", p, err)
	}
	for _, output := range []string{"Remv openssl [1.0]\n", "Inst newpackage (1.0 Ubuntu:22.04/jammy [amd64])\n", "Inst malformed\n"} {
		if _, err := parsePlan(output); err == nil {
			t.Fatalf("accepted unsafe plan %q", output)
		}
	}
	for _, source := range []string{"Ubuntu:22.04/jammy-security [amd64]", "Debian:12/bookworm-security [amd64]", "Debian-Security:12/oldstable-security [amd64]"} {
		p, err := parsePlan("Inst pkg [1] (2 " + source + ")\n")
		if err != nil || p[0].Security == nil || !*p[0].Security {
			t.Fatalf("security origin: %+v %v", p, err)
		}
	}
	p, err := parsePlan("Inst pkg [1] (2 RandomVendor:1/fake-security [amd64])\n")
	if err != nil || p[0].Security != nil {
		t.Fatal("untrusted source classified as security")
	}
}

func TestAPTPlanPinnedAndChangedPlanRefusal(t *testing.T) {
	selected, _ := parsePlan(upgrades)
	f := &fakeExecutor{replies: []reply{{out: upgrades}}}
	a := newTestPatch(t, f)
	plan, err := a.Plan(context.Background(), selected)
	if err != nil || len(plan.Packages) != 2 {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
	if got := strings.Join(f.calls[0].Args, " "); got != "--simulate --no-remove --only-upgrade install openssl=1.1 curl=2.1" {
		t.Fatal(got)
	}
	f.replies = []reply{{out: strings.ReplaceAll(upgrades, "1.1", "1.2")}}
	if _, err := a.Plan(context.Background(), selected); err == nil {
		t.Fatal("changed plan accepted")
	}
	if _, err := a.Plan(context.Background(), []patching.Package{{Name: "--evil", Installed: "1", Candidate: "2"}}); err == nil {
		t.Fatal("option injection accepted")
	}
}

func TestAPTApplyAndPartialFailure(t *testing.T) {
	selected, _ := parsePlan(upgrades)
	for _, fail := range []bool{false, true} {
		var installErr error
		code := 0
		installed := "openssl\t1.1\tinstalled\ncurl\t2.1\tinstalled\n"
		count := 2
		if fail {
			installErr = errors.New("dpkg failed")
			code = 100
			installed = "openssl\t1.1\tinstalled\ncurl\t2.0\tinstalled\n"
			count = 1
		}
		f := &fakeExecutor{replies: []reply{{out: upgrades}, {out: "APT log", err: installErr, code: code}, {out: installed}}}
		a := newTestPatch(t, f)
		step, err := a.Apply(context.Background(), selected)
		if (err != nil) != fail || len(step.Packages) != count || len(step.Commands) != 3 {
			t.Fatalf("step=%+v err=%v", step, err)
		}
		if step.Commands[1].ExitCode != code || step.Commands[1].Stdout != "APT log" {
			t.Fatal("command audit lost")
		}
		if f.calls[1].Executable != "apt-get" || strings.Contains(strings.Join(f.calls[1].Args, " "), "sudo") || f.calls[2].Executable != "dpkg-query" {
			t.Fatalf("wrong commands: %+v", f.calls)
		}
	}
}

func TestAPTPermissionAndErrors(t *testing.T) {
	f := &fakeExecutor{}
	a := newTestPatch(t, f)
	a.EUID = func() int { return 1000 }
	packages, _ := parsePlan(upgrades)
	if _, err := a.Apply(context.Background(), packages); err == nil || !strings.Contains(err.Error(), "elevated permissions") || len(f.calls) != 0 {
		t.Fatalf("permission guard failed: %v", err)
	}
	for _, want := range []error{os.ErrPermission, context.DeadlineExceeded, context.Canceled} {
		f.replies = []reply{{err: want, code: 100}}
		step, err := a.Discover(context.Background())
		if !errors.Is(err, want) || len(step.Commands) != 1 || step.Commands[0].Error == "" {
			t.Fatalf("lost error: %+v %v", step, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.Plan(ctx, packages); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAPTRebootRequired(t *testing.T) {
	a := newTestPatch(t, &fakeExecutor{})
	if reboot, err := a.RebootRequired(context.Background()); err != nil || reboot {
		t.Fatalf("reboot=%t err=%v", reboot, err)
	}
	if err := os.WriteFile(a.RebootFile, []byte("reboot required\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if reboot, err := a.RebootRequired(context.Background()); err != nil || !reboot {
		t.Fatalf("reboot=%t err=%v", reboot, err)
	}
}

func TestAPTUnsupportedOSAndEmptyPlan(t *testing.T) {
	f := &fakeExecutor{}
	a := newTestPatch(t, f)
	if _, err := a.Plan(context.Background(), nil); err != nil || len(f.calls) != 0 {
		t.Fatalf("empty plan: %v", err)
	}
	if err := os.WriteFile(a.OSRelease, []byte("ID=fedora\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Discover(context.Background()); err == nil || len(f.calls) != 0 {
		t.Fatal("unsupported OS accepted")
	}
}
